package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/aptupstream"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/composerupstream"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/health"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rpmupstream"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstream"
	_ "github.com/kurra-dev/kurra/internal/usage" // for swag's @Success usage.Counters annotation only
)

// ValidateRoleName resolves a `role`/`default_role` request field
// against rbacStore, returning the equivalent tenancy.Role and true when
// it names either a system role or (Phase 4) one of tenantID's own
// custom roles — see rbac.Store.ResolveRoleForTenant's doc.
// createTokenHandler/putTenantUserRoleHandler (below) and
// enterprise/sso's createConnectionHandler all keep accepting a role
// *name* exactly as before, not a role_id; it's the Store call
// underneath, not this signature, that's tenant-aware (task list item 1
// in the RBAC model review's Phase 4 section) — a
// system-role-only lookup could never find a tenant's own custom role.
// Exported (not admin.go-local) so enterprise/sso can share the same
// resolution and error text rather than keeping its own hardcoded
// four-role list out of sync with whatever this catalog actually allows
// — see the RBAC model review's Phase 5 gap list.
//
// A nil rbacStore denies every role name rather than falling back to a
// hardcoded list or panicking — fail closed, consistent with
// HasPermission's own no-resolver posture. Since Phase 3's cutover, a
// real one is mandatory infrastructure in production (cmd/kurra/main.go
// always wires one), but any test exercising this must still wire a
// real (fake/in-memory) rbac.Store — see internal/rbac/rbactest.
//
// RoleValidationMessage/RoleValidationFieldMessage are this function's
// 422 response text — general enough to cover both a mistyped system
// role name and a mistyped or unlicensed-tenant's custom role name,
// rather than naming only the five fixed roles as if they were still the
// only valid values.
const (
	RoleValidationMessage      = "role must be a system role (admin, security_manager, member, read_only, auditor) or one of this tenant's own custom roles"
	RoleValidationFieldMessage = "must be admin, security_manager, member, read_only, auditor, or an existing custom role for this tenant"
)

func ValidateRoleName(ctx context.Context, rbacStore rbac.Store, tenantID, roleName string) (tenancy.Role, bool) {
	if rbacStore == nil {
		return "", false
	}
	if _, err := rbacStore.ResolveRoleForTenant(ctx, tenantID, roleName); err != nil {
		return "", false
	}
	return tenancy.Role(roleName), true
}

type createTenantRequest struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
} //@name CreateTenantRequest

type settingsRequest struct {
	Settings map[string]any `json:"settings"`
} //@name SettingsRequest

type createUpstreamRequest struct {
	Name         string `json:"name"`
	Hostname     string `json:"hostname"`
	UpstreamHost string `json:"upstream_host"`
	Ecosystem    string `json:"ecosystem"`
} //@name CreateUpstreamRequest

type createCredentialRequest struct {
	Ecosystem string `json:"ecosystem"`
	// UpstreamID scopes this credential to one tenant-configured
	// upstream: an upstream created via POST .../upstreams for
	// "docker"/"helm", or via POST .../apt-upstreams for "apt".
	// Required for those three ecosystems, and must be left empty for
	// every other ecosystem, which has a single fixed upstream per
	// tenant.
	UpstreamID string `json:"upstream_id"`
	Scheme     string `json:"scheme"` // "bearer" | "basic" | "raw"
	Username   string `json:"username"`
	Secret     string `json:"secret"`
} //@name CreateCredentialRequest

// credentialedEcosystems are the ecosystems whose registry.Adapter
// implements registry.CredentialedAdapter — see the architecture doc.
// Terraform is deliberately excluded (see internal/registry/terraform's
// package doc); Composer is credentialed only for its metadata fetch
// (registry.MetadataAdapter, not CredentialedAdapter — see
// internal/registry/composer's package doc) but is still listed here,
// since createCredentialHandler's check is about whether a tenant may
// configure a credential for the ecosystem at all, not which interface
// carries it.
var credentialedEcosystems = map[string]bool{
	"npm": true, "pypi": true, "nuget": true, "go": true,
	"cargo": true, "maven": true, "docker": true, "helm": true, "apt": true,
	"composer": true, "rpm": true, "rubygems": true,
}

// isMultiUpstreamEcosystem reports whether ecosystem is one where a
// tenant can configure more than one upstream (docker/helm via
// internal/upstream, apt via internal/aptupstream, composer via
// internal/composerupstream) — the ecosystems createCredentialHandler
// requires a non-empty upstream_id for, since Ecosystem alone doesn't
// uniquely identify which of a tenant's upstreams a credential belongs
// to. Every other credentialed ecosystem has exactly one fixed upstream
// per tenant, so upstream_id must be empty for those instead.
func isMultiUpstreamEcosystem(ecosystem string) bool {
	return ecosystem == "docker" || ecosystem == "helm" || ecosystem == "apt" || ecosystem == "composer" || ecosystem == "rpm"
}

// errUpstreamStoreUnavailable is createCredentialHandler's ownership-check
// fallback when the ecosystem-appropriate store (deps.Upstreams/
// deps.AptUpstreams/deps.ComposerUpstreams/deps.RPMUpstreams) is nil —
// real deployments always wire all four (see Deps.AptUpstreams's doc:
// "unconditionally wired... a base-tier capability"), so this only
// happens in a test/fixture that doesn't need the multi-upstream path.
// Failing closed here (reject) rather than panicking on a nil-pointer
// call keeps the ownership check's security
// property intact regardless of what's wired.
var errUpstreamStoreUnavailable = errors.New("upstream store not configured")

type createTokenRequest struct {
	Name string `json:"name"`
	Role string `json:"role"`
	// UserID optionally attributes the minted token to a specific user
	// created via POST .../users, instead of the caller (the default
	// when left empty). Must belong to `tenant_id`. Use this so a
	// multi-admin tenant can issue an accountable token to a named
	// person rather than a shared one.
	UserID string `json:"user_id,omitempty"`
} //@name CreateTokenRequest

type createTenantUserRequest struct {
	Email string `json:"email"`
} //@name CreateTenantUserRequest

// createTokenHandler mints a new API token for a tenant.
//
// @Summary		Create an API token
// @Description	Requires the `admin` role on `tenant_id`. The plaintext token is returned exactly
// @Description	once, in this response; it is never retrievable again afterward. Attributed
// @Description	to the caller by default, or to `user_id` (see POST .../users) when set.
// @Tags			tokens
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string				true	"Tenant ID"
// @Param			body		body	createTokenRequest	true	"Token name/role/`user_id`"
// @Success		201	{object}	auth.Token
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad role, or `user_id` not found / not in this tenant"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/tokens [post]
func createTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req createTokenRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		ctx := c.Request.Context()
		role, ok := ValidateRoleName(ctx, deps.RBAC, tenantID, req.Role)
		if !ok {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, RoleValidationMessage,
				FieldError{Field: "role", Message: RoleValidationFieldMessage})
			return
		}

		createdBy := PrincipalFrom(c).UserID
		if req.UserID != "" {
			user, err := deps.Tenancy.GetUser(ctx, req.UserID)
			if errors.Is(err, tenancy.ErrNotFound) {
				WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "user_id not found",
					FieldError{Field: "user_id", Message: "not found"})
				return
			}
			if err != nil {
				WriteInternalError(c, err, "user lookup")
				return
			}
			if _, err := deps.Tenancy.GetMembership(ctx, user.ID, tenantID); errors.Is(err, tenancy.ErrNotFound) {
				WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "user_id does not belong to this tenant",
					FieldError{Field: "user_id", Message: "does not belong to this tenant"})
				return
			} else if err != nil {
				WriteInternalError(c, err, "membership lookup")
				return
			}
			createdBy = user.ID
		}

		token, err := issueUserToken(ctx, deps, tenantID, req.Name, role, createdBy)
		if err != nil {
			WriteInternalError(c, err, "create token")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTokenCreate)
			event.Detail = fmt.Sprintf("name=%q role=%s target_user=%s", req.Name, role, createdBy)
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}

		// token.Plaintext is only ever returned here, once.
		c.JSON(http.StatusCreated, token)
	}
}

// createTenantUserHandler creates a tenancy.User scoped to the caller's
// organization (or reuses one that already exists there for this email —
// see tenancy.User's doc) and grants it a baseline RoleReadOnly
// membership under tenantID — the piece that was missing for
// admin-minted tokens to ever be attributed to a real person: without
// this, every token minted via createTokenHandler above (and,
// transitively, everyone bootstrapped from the original bootstrap-admin
// token) has always carried an empty UserID, since createTokenHandler's
// default is to attribute to the calling principal. Every user always
// has at least one membership the moment they're created this way —
// PUT .../users/{user_id}/role changes it, it never assigns a first one.
// Pair with POST .../tokens' user_id field to mint that person an actual
// token afterward.
//
// @Summary		Create a tenant user
// @Description	Requires the `admin` role on `tenant_id`. Grants a baseline read_only role under
// @Description	`tenant_id` immediately; use PUT .../role to change it. Does not itself
// @Description	create a token or send an invitation: pair with POST .../tokens' `user_id`
// @Description	to mint one for them.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string						true	"Tenant ID"
// @Param			body		body	createTenantUserRequest	true	"User email"
// @Success		201	{object}	tenancy.User
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: missing email"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/users [post]
func createTenantUserHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req createTenantUserRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.Email == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "email is required",
				FieldError{Field: "email", Message: "is required"})
			return
		}

		ctx := c.Request.Context()
		organizationID := PrincipalFrom(c).OrganizationID
		user, err := deps.Tenancy.GetUserByEmail(ctx, organizationID, req.Email)
		if errors.Is(err, tenancy.ErrNotFound) {
			user, err = deps.Tenancy.CreateUser(ctx, organizationID, req.Email)
		}
		if err != nil {
			WriteInternalError(c, err, "create user")
			return
		}
		if _, err := deps.Tenancy.GetMembership(ctx, user.ID, tenantID); errors.Is(err, tenancy.ErrNotFound) {
			if _, err := deps.Tenancy.AddMembership(ctx, user.ID, tenantID, tenancy.RoleReadOnly); err != nil {
				WriteInternalError(c, err, "grant baseline membership")
				return
			}
		} else if err != nil {
			WriteInternalError(c, err, "membership lookup")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantUserCreate)
			event.Detail = "email=" + req.Email
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusCreated, user)
	}
}

// listTenantUsersHandler lists a tenant's users, plus each one's current
// role (resolved per-user via GetMembership — an admin screen's N is
// small, this isn't a hot path). Every user returned here always has a
// live membership under tenantID (createTenantUserHandler grants a
// baseline role immediately), so Role is never empty in practice — the
// GetMembership error branch below stays defensive rather than assumed
// unreachable.
//
// LastActiveAt is the later of session.Store.LastSeenForUsers (browser
// activity) and auth.TokenStore.LastUsedForUsers (API-token activity),
// batched once per page rather than per row for the same "N is small"
// reason Role's per-user GetMembership already accepts. nil for a user
// who's never done either — deps.Sessions is itself optional (nil until
// cmd/kurra wires a session.Store up, see Deps.Sessions' doc), in which
// case this degrades to token activity alone rather than failing the
// whole list.
//
// @Summary		List tenant users
// @Description	Requires the `read_only` role on `tenant_id`. Every user has a role from the moment
// @Description	they're created; PUT .../users/{user_id}/role changes it.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]tenantUserResponse,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/users [get]
func listTenantUsersHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		ctx := c.Request.Context()
		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := tenancy.UserListFilter{Cursor: c.Query("cursor"), Limit: limit}
		page, err := deps.Tenancy.ListUsers(ctx, tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list users")
			return
		}

		userIDs := make([]string, len(page.Records))
		for i, u := range page.Records {
			userIDs[i] = u.ID
		}
		var lastSeen, lastUsed map[string]time.Time
		if deps.Sessions != nil {
			lastSeen, err = deps.Sessions.LastSeenForUsers(ctx, tenantID, userIDs)
			if err != nil {
				WriteInternalError(c, err, "last-seen lookup")
				return
			}
		}
		if deps.Tokens != nil {
			lastUsed, err = deps.Tokens.LastUsedForUsers(ctx, tenantID, userIDs)
			if err != nil {
				WriteInternalError(c, err, "last-used lookup")
				return
			}
		}

		out := make([]tenantUserResponse, len(page.Records))
		for i, u := range page.Records {
			resp := tenantUserResponse{User: u}
			membership, err := deps.Tenancy.GetMembership(ctx, u.ID, tenantID)
			if err == nil {
				resp.Role = string(membership.Role)
			} else if !errors.Is(err, tenancy.ErrNotFound) {
				WriteInternalError(c, err, "membership lookup")
				return
			}
			resp.LastActiveAt = laterOf(lastSeen[u.ID], lastUsed[u.ID])
			out[i] = resp
		}
		c.JSON(http.StatusOK, gin.H{
			"data": out,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// laterOf returns whichever of a/b is later, as a pointer — nil if both
// are the zero time.Time, i.e. neither map had an entry for this user
// (LastSeenForUsers/LastUsedForUsers's own "absent, not zero" contract).
func laterOf(a, b time.Time) *time.Time {
	switch {
	case a.IsZero() && b.IsZero():
		return nil
	case a.After(b):
		return &a
	default:
		return &b
	}
}

// tenantUserResponse is a tenant user along with their current role
// (empty if they have none) and their most recent activity, if any
// (omitted if they have never signed in or used a token).
type tenantUserResponse struct {
	tenancy.User
	Role         string     `json:"role"`
	LastActiveAt *time.Time `json:"last_active_at,omitempty"`
} //@name TenantUser

type putTenantUserRoleRequest struct {
	Role string `json:"role"`
} //@name SetTenantUserRoleRequest

// putTenantUserRoleHandler grants or changes a tenant user's role. This
// is the piece POST .../users doesn't do (it only creates the User row,
// no membership) — pair the two to take a user from "exists" to "can
// actually do something," and reuse this for a later role change. Backs
// the web console's RBAC screen.
//
// @Summary		Set a tenant user's role
// @Description	Requires the `admin` role on `tenant_id`. Upserts the membership: works whether
// @Description	`user_id` already has a role or not.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string						true	"Tenant ID"
// @Param			user_id		path	string						true	"User ID"
// @Param			body		body	putTenantUserRoleRequest	true	"Role"
// @Success		200	{object}	tenancy.Membership
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		404	{object}	ErrorEnvelope	"not_found: `user_id` not found, or not in this tenant"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad role"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/users/{user_id}/role [put]
func putTenantUserRoleHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req putTenantUserRoleRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		ctx := c.Request.Context()
		role, ok := ValidateRoleName(ctx, deps.RBAC, tenantID, req.Role)
		if !ok {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, RoleValidationMessage,
				FieldError{Field: "role", Message: RoleValidationFieldMessage})
			return
		}

		userID := c.Param("user_id")
		user, err := deps.Tenancy.GetUser(ctx, userID)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "user lookup")
			return
		}
		if _, err := deps.Tenancy.GetMembership(ctx, user.ID, tenantID); errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
			return
		} else if err != nil {
			WriteInternalError(c, err, "membership lookup")
			return
		}

		membership, err := deps.Tenancy.AddMembership(ctx, userID, tenantID, role)
		if err != nil {
			WriteInternalError(c, err, "set user role")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantUserRoleUpdate)
			event.Detail = fmt.Sprintf("target_user=%s role=%s", userID, role)
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusOK, membership)
	}
}

// removeTenantUserHandler removes a user from tenant_id — "Remove" on the
// web console's Users screen. Only succeeds when user_id actually has a
// live Membership under tenant_id (checked below); 404s the same as a
// nonexistent user otherwise. Scoped strictly to tenant_id:
// RemoveMembership only ever touches this one tenant's Membership row, so
// a tenant admin can never affect a sibling tenant of the same
// organization they hold no permission on — see tenancy.Store.
// RemoveMembership's doc. Once that was this user_id's last membership
// anywhere in the organization, the now-orphaned User row itself is
// cleaned up via DeleteUser — same end state as before for the common
// single-tenant-per-user case, without the cross-tenant side effect for
// anyone who belongs to more than one. Doesn't revoke their active
// sessions in this tenant; pair with DELETE .../users/{user_id}/sessions
// first for a leaked-credential concern.
//
// @Summary		Remove a tenant user
// @Description	Requires the `admin` role on `tenant_id`. Removes the user's membership in
// @Description	`tenant_id` only. If they also belong to another tenant of the same
// @Description	organization, that access is untouched. Only works for a `user_id` that
// @Description	has a membership under `tenant_id`. A caller can't remove their own
// @Description	account this way, to prevent accidentally locking themselves out.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			user_id		path	string	true	"User ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: can't remove your own account"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/users/{user_id} [delete]
func removeTenantUserHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		userID := c.Param("user_id")
		if userID == PrincipalFrom(c).UserID {
			WriteError(c, http.StatusForbidden, CodeForbidden, "can't remove your own account")
			return
		}

		ctx := c.Request.Context()
		user, err := deps.Tenancy.GetUser(ctx, userID)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
			return
		} else if err != nil {
			WriteInternalError(c, err, "user lookup")
			return
		}

		if err := deps.Tenancy.RemoveMembership(ctx, userID, tenantID); errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
			return
		} else if err != nil {
			WriteInternalError(c, err, "remove membership")
			return
		}

		// Clean up the now-orphaned User row only if that was its last
		// membership anywhere in the organization — never reaches into
		// any other tenant's data, just this user_id's own row.
		remaining, err := deps.Tenancy.ListTenantsForUserInOrg(ctx, userID, user.OrganizationID, tenancy.TenantListFilter{Limit: 1})
		if err != nil {
			WriteInternalError(c, err, "check remaining memberships")
			return
		}
		if len(remaining.Records) == 0 {
			if err := deps.Tenancy.DeleteUser(ctx, userID); err != nil && !errors.Is(err, tenancy.ErrNotFound) {
				WriteInternalError(c, err, "remove user")
				return
			}
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantUserRemove)
			event.Detail = "target_user=" + userID
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// revokeTokenHandler revokes an existing API token.
//
// @Summary		Revoke an API token
// @Description	Requires the `admin` role on `tenant_id`.
// @Tags			tokens
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			token_id	path	string	true	"Token ID"
// @Success		204	"no body"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/tokens/{token_id} [delete]
func revokeTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		ctx := c.Request.Context()
		tokenID := c.Param("token_id")
		if err := deps.Tokens.RevokeToken(ctx, tenantID, tokenID); err != nil {
			WriteInternalError(c, err, "revoke token")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTokenRevoke)
			event.Detail = "token_id=" + tokenID
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// listTokensHandler lists a tenant's live (non-revoked) API tokens.
// Plaintext is never included — see auth.Token's doc.
//
// @Summary		List API tokens
// @Description	Requires the `read_only` role on `tenant_id`. Plaintext is never included; only the
// @Description	hash is ever stored, and it isn't returned either.
// @Tags			tokens
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]auth.Token,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/tokens [get]
func listTokensHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := auth.TokenListFilter{Cursor: c.Query("cursor"), Limit: limit}
		page, err := deps.Tokens.ListTokens(c.Request.Context(), tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list tokens")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"data": page.Records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// revokeUserSessionsHandler force-revokes every live browser session
// belonging to a tenant user — the "log this person out everywhere"
// action the session auth design D8 calls for (role change,
// offboarding, suspected compromise). Independent of revokeTokenHandler
// above: sessions and API tokens are separate credential types (see
// internal/session's package doc) — this never touches a user's tokens.
// Only registered when deps.Sessions is configured — see Deps.Sessions's
// doc.
//
// @Summary		Revoke all of a user's sessions
// @Description	Requires the `admin` role on `tenant_id`. Force-logs-out every browser session
// @Description	currently signed in as `user_id`. Does not touch that user's API tokens;
// @Description	see DELETE .../tokens/{token_id} for those.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			user_id		path	string	true	"User ID"
// @Success		204	"no body"
// @Failure		404	{object}	ErrorEnvelope	"not_found: `user_id` not found, or not in this tenant"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/users/{user_id}/sessions [delete]
func revokeUserSessionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		ctx := c.Request.Context()
		userID := c.Param("user_id")
		if _, err := deps.Tenancy.GetUser(ctx, userID); errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
			return
		} else if err != nil {
			WriteInternalError(c, err, "user lookup")
			return
		}
		if _, err := deps.Tenancy.GetMembership(ctx, userID, tenantID); errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
			return
		} else if err != nil {
			WriteInternalError(c, err, "membership lookup")
			return
		}

		if err := deps.Sessions.RevokeAllForUserInTenant(ctx, userID, tenantID); err != nil {
			WriteInternalError(c, err, "revoke user sessions")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionSessionRevokeAll)
			event.Detail = "target_user=" + userID
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}

		c.AbortWithStatus(http.StatusNoContent)
	}
}

// tenantUsageHandler returns the tenant's usage counters.
//
// @Summary		Get tenant usage
// @Description	Requires the `read_only` role on `tenant_id`.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	object{data=[]usage.Counters}
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/usage [get]
func tenantUsageHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		counters, err := deps.Usage.TenantUsage(c.Request.Context(), tenantID)
		if err != nil {
			WriteInternalError(c, err, "usage lookup")
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": counters})
	}
}

// listOrgTenantsHandler returns every tenant in an organization — unlike
// listMyTenantsInOrgHandler's "tenants/mine" (email-matched, backs the
// switcher), this is the plain org-owner-facing list: every tenant
// regardless of the caller's own account, backing the web console's
// tenant management screen.
//
// @Summary		List an organization's tenants
// @Description	Requires the `read_only` role on `org_id`.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Param			cursor	query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit	query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]tenancy.Tenant,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants [get]
func listOrgTenantsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleViewer) {
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := tenancy.TenantListFilter{Cursor: c.Query("cursor"), Limit: limit}
		page, err := deps.Tenancy.ListTenantsForOrg(c.Request.Context(), orgID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list tenants")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"data": page.Records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// createOrgTenantHandler creates a tenant within an existing organization —
// self-serve, unlike creating an organization itself, which stays
// bootstrap-only (see cmd/kurra/main.go's bootstrap), same reasoning
// as tenant creation not being self-serve before organizations existed.
//
// @Summary		Create a tenant
// @Description	Requires the `admin` role on `org_id`. Creating an organization itself isn't
// @Description	self-serve.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string					true	"Organization ID"
// @Param			body	body	createTenantRequest	true	"Tenant name/slug"
// @Success		201	{object}	tenancy.Tenant
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"quota_exceeded: organization has reached its tenant limit"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants [post]
func createOrgTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleOwner) {
			return
		}

		var req createTenantRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}

		ctx := c.Request.Context()
		organization, err := deps.Org.GetOrganization(ctx, orgID)
		if err != nil {
			WriteInternalError(c, err, "organization lookup")
			return
		}
		limit := organization.MaxTenants
		if deps.Entitlement != nil {
			limits, err := deps.Entitlement.LimitsFor(ctx, orgID)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			if limits.MaxTenants > 0 {
				limit = limits.MaxTenants
			}
		}
		if limit > 0 {
			count, err := deps.Tenancy.CountTenantsForOrg(ctx, orgID)
			if err != nil {
				WriteInternalError(c, err, "tenant count")
				return
			}
			if count >= limit {
				WriteError(c, http.StatusForbidden, CodeQuotaExceeded, fmt.Sprintf("organization has reached its tenant limit (%d)", limit))
				return
			}
		}

		tenant, err := deps.Tenancy.CreateTenant(ctx, orgID, req.Name, req.Slug)
		if err != nil {
			WriteInternalError(c, err, "create tenant")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantCreate)
			event.Detail = fmt.Sprintf("name=%q slug=%s", tenant.Name, tenant.Slug)
			event.TenantID = tenant.ID
			event.OrganizationID = orgID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}

		seedDefaultUpstreams(ctx, deps, tenant.ID)
		seedDefaultRegistries(ctx, deps, tenant.ID)

		c.JSON(http.StatusCreated, tenant)
	}
}

// seedDefaultUpstreams gives a brand-new tenant one ready-to-use upstream
// per convenience, the same idea cmd/devseed applies to the bootstrap
// tenant — deliberately best-effort (logged, not surfaced to the caller
// or allowed to fail tenant creation): a missing convenience upstream is
// nowhere near as bad as an admin staring at a 500 after the tenant row
// itself was already committed.
//
// Only apt/composer/rpm are seeded here, not devseed's docker-hub/ghcr/
// quay/registry-k8s-io OCI upstreams — those are keyed by a literal,
// globally unique hostname (upstream.Store.CreateUpstream's
// ErrHostnameTaken; a real docker/helm client only ever addresses a
// registry by bare hostname, no tenant path segment to disambiguate).
// devseed gets away with hardcoded hostnames like
// "dockerhub.local.kurra.dev" because it only ever runs once, against an
// empty database. Auto-seeding those same fixed hostnames here would
// make every tenant after the first fail outright (ErrHostnameTaken) the
// moment this ran a second time — there's no per-tenant
// hostname-namespacing scheme in this codebase to generate a
// collision-free one instead. apt/composer/rpm have no such constraint:
// their Slug is unique only per-tenant (aptupstream.Store's/
// composerupstream.Store's/rpmupstream.Store's doc), so the same slug
// can be seeded for every tenant with no risk.
func seedDefaultUpstreams(ctx context.Context, deps Deps, tenantID string) {
	if deps.AptUpstreams != nil {
		if _, err := deps.AptUpstreams.CreateUpstream(ctx, tenantID, "Debian bookworm", "debian", "https://deb.debian.org/debian"); err != nil {
			slog.ErrorContext(ctx, "seed default apt upstream for new tenant", "tenant_id", tenantID, "error", err)
		}
	}
	if deps.ComposerUpstreams != nil {
		if _, err := deps.ComposerUpstreams.CreateUpstream(ctx, tenantID, "Packagist", "packagist", "https://repo.packagist.org", composerupstream.KindMirror); err != nil {
			slog.ErrorContext(ctx, "seed default composer upstream for new tenant", "tenant_id", tenantID, "error", err)
		}
	}
	if deps.RPMUpstreams != nil {
		if _, err := deps.RPMUpstreams.CreateUpstream(ctx, tenantID, "EPEL 9", "epel", "https://download.fedoraproject.org/pub/epel/9/Everything/x86_64", rpmupstream.KindMirror); err != nil {
			slog.ErrorContext(ctx, "seed default rpm upstream for new tenant", "tenant_id", tenantID, "error", err)
		}
	}
}

// seedDefaultRegistries gives a new tenant its default mirror registries.
// Best-effort like seedDefaultUpstreams: a failure is logged, and the
// startup backfill retries it.
func seedDefaultRegistries(ctx context.Context, deps Deps, tenantID string) {
	if deps.Registries == nil {
		return
	}
	if _, err := registries.EnsureSeedMirrors(ctx, deps.Registries, tenantID); err != nil {
		slog.ErrorContext(ctx, "seed default registries for new tenant", "tenant_id", tenantID, "error", err)
	}
}

// getOrgSettingsHandler returns the organization's own settings.
//
// @Summary		Get organization settings
// @Description	Requires the `read_only` role on `org_id`.
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Success		200	{object}	map[string]interface{}
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/settings [get]
func getOrgSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleViewer) {
			return
		}

		organization, err := deps.Org.GetOrganization(c.Request.Context(), orgID)
		if err != nil {
			WriteInternalError(c, err, "organization lookup")
			return
		}
		c.JSON(http.StatusOK, organization.Settings)
	}
}

// putOrgSettingsHandler sets the organization's own settings.
//
// @Summary		Set organization settings
// @Description	Requires the `admin` role on `org_id`.
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string				true	"Organization ID"
// @Param			body	body	settingsRequest	true	"Settings map"
// @Success		204	"no body"
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/settings [put]
func putOrgSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleOwner) {
			return
		}

		var req settingsRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if !validateUpstreamOverrideSettings(c, orgID, req.Settings) {
			return
		}
		if !validateTokenLifetimeSetting(c, deps, "", req.Settings) {
			return
		}
		ctx := c.Request.Context()
		if err := deps.Org.SetSettings(ctx, orgID, req.Settings); err != nil {
			WriteInternalError(c, err, "set organization settings")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionOrganizationSettingsUpdate)
			// Org-scoped, not tenant-scoped — clear the caller's current
			// tenant context newAuditEvent defaults in, same "empty means
			// N/A" convention as every other org-scoped event.
			event.TenantID = ""
			event.OrganizationID = orgID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// entitlementsResponse describes what an organization is currently
// licensed for. On a deployment with no licensing configured, the
// numeric limits are always zero (meaning no override — the
// organization's or tenant's own configured limit applies instead) and
// every feature flag is false.
type entitlementsResponse struct {
	MaxTenants              int  `json:"max_tenants"`
	MaxUpstreams            int  `json:"max_upstreams"`
	SSO                     bool `json:"sso"`
	AdvancedRBAC            bool `json:"advanced_rbac"`
	SBOM                    bool `json:"sbom"`
	ArtifactGovernance      bool `json:"artifact_governance"`
	CustomRoles             bool `json:"custom_roles"`
	TyposquatDetection      bool `json:"typosquat_detection"`
	AdvisoryQuarantine      bool `json:"advisory_quarantine"`
	OSVProactiveSync        bool `json:"osv_proactive_sync"`
	PrivateRegistry         bool `json:"private_registry"`
	DistributedRuntime      bool `json:"distributed_runtime"`
	SLSAProvenance          bool `json:"slsa_provenance"`
	PrivateNetworkAllowlist bool `json:"private_network_allowlist"`
	AuditExport             bool `json:"audit_export"`
	WorkloadIdentity        bool `json:"workload_identity"`
	HostedRegistry          bool `json:"hosted_registry"`
} //@name Entitlements

// getEntitlementsHandler returns what organizationID is currently
// licensed for — what drives the web console's locked/upsell rendering
// on the Org RBAC, SSO, and package-detail/Governance panels (see
// OrgAccessChecker's doc and the functional design §3.5's "licensed"
// toggle).
//
// @Summary		Get an organization's entitlements
// @Description	Requires the `read_only` role on `org_id`.
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Success		200	{object}	entitlementsResponse
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/entitlements [get]
func getEntitlementsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleViewer) {
			return
		}

		ctx := c.Request.Context()
		var resp entitlementsResponse
		if deps.Entitlement != nil {
			limits, err := deps.Entitlement.LimitsFor(ctx, orgID)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.MaxTenants = limits.MaxTenants
			resp.MaxUpstreams = limits.MaxUpstreams

			sso, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureSSO)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.SSO = sso

			advancedRBAC, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureAdvancedRBAC)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.AdvancedRBAC = advancedRBAC

			sbom, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureSBOM)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.SBOM = sbom

			artifactGovernance, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureArtifactGovernance)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.ArtifactGovernance = artifactGovernance

			customRoles, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureCustomRoles)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.CustomRoles = customRoles

			typosquatDetection, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureTyposquatDetection)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.TyposquatDetection = typosquatDetection

			advisoryQuarantine, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureAdvisoryQuarantine)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.AdvisoryQuarantine = advisoryQuarantine

			osvProactiveSync, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureOSVProactiveSync)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.OSVProactiveSync = osvProactiveSync

			privateRegistry, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeaturePrivateRegistry)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.PrivateRegistry = privateRegistry

			distributedRuntime, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureDistributedRuntime)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.DistributedRuntime = distributedRuntime

			slsaProvenance, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureSLSAProvenance)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.SLSAProvenance = slsaProvenance

			privateNetworkAllowlist, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeaturePrivateNetworkAllowlist)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.PrivateNetworkAllowlist = privateNetworkAllowlist

			auditExport, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureAuditExport)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.AuditExport = auditExport

			workloadIdentity, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureWorkloadIdentity)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.WorkloadIdentity = workloadIdentity

			hostedRegistry, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureHostedRegistry)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.HostedRegistry = hostedRegistry
		}
		c.JSON(http.StatusOK, resp)
	}
}

// tenantSettingsWithOwn is GET /tenants/{id}/settings?include=own.
type tenantSettingsWithOwn struct {
	Effective map[string]any `json:"effective"`
	Own       map[string]any `json:"own"`
} //@name TenantSettingsWithOwn

// getTenantSettingsHandler returns the tenant's effective settings.
//
// @Summary		Get tenant settings
// @Description	Requires the `read_only` role on `tenant_id`. Returns the *effective* settings:
// @Description	the tenant's own settings merged with the organization's, with the
// @Description	organization's value winning per key on conflict. With `include=own` the
// @Description	response is instead `{"effective": {...}, "own": {...}}`, where `own` is the
// @Description	tenant's own unmerged map (what PUT replaces); it never contains organization values.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			include		query	string	false	"Set to `own` to also return the tenant's own unmerged settings"
// @Success		200	{object}	map[string]interface{}
// @Failure		422	{object}	ErrorEnvelope	"validation_error: unknown include value"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/settings [get]
func getTenantSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		// The flat merged map stays the default shape (the old console
		// reads it as-is); the own map is opt-in so no key is added to it.
		include := c.Query("include")
		if include != "" && include != "own" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "invalid query parameter",
				FieldError{Field: "include", Message: "must be \"own\""})
			return
		}

		ctx := c.Request.Context()
		effective, err := tenancy.EffectiveSettings(ctx, deps.Tenancy, deps.Org, tenantID)
		if err != nil {
			WriteInternalError(c, err, "settings lookup")
			return
		}
		if include == "" {
			c.JSON(http.StatusOK, effective)
			return
		}

		tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
		if err != nil {
			WriteInternalError(c, err, "settings lookup")
			return
		}
		own := tenant.Settings
		if own == nil {
			own = map[string]any{}
		}
		c.JSON(http.StatusOK, tenantSettingsWithOwn{Effective: effective, Own: own})
	}
}

// putTenantSettingsHandler sets the tenant's own settings.
//
// @Summary		Set tenant settings
// @Description	Requires the `admin` role on `tenant_id`. Sets the tenant's own settings, not the
// @Description	organization-merged view GET returns.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string				true	"Tenant ID"
// @Param			body		body	settingsRequest	true	"Settings map"
// @Success		204	"no body"
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/settings [put]
func putTenantSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req settingsRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if !validateUpstreamOverrideSettings(c, PrincipalFrom(c).OrganizationID, req.Settings) {
			return
		}
		if !validateSeverityFloors(c, deps, tenantID, req.Settings) {
			return
		}
		if !validateTokenLifetimeSetting(c, deps, tenantID, req.Settings) {
			return
		}
		ctx := c.Request.Context()
		if err := deps.Tenancy.SetTenantSettings(ctx, tenantID, req.Settings); err != nil {
			WriteInternalError(c, err, "set tenant settings")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantSettingsUpdate)
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// createUpstreamHandler configures a tenant's Helm OCI mirror upstream.
//
// @Summary		Create an upstream mirror
// @Description	Requires the `admin` role on `tenant_id`. ecosystem must be "helm". Docker mirrors
// @Description	are registries: create one with `POST /api/v1/tenants/{tenant_id}/registries`.
// @Description	Counts against the tenant's shared upstream/helm-registry hostname quota.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	createUpstreamRequest	true	"Upstream config"
// @Success		201	{object}	upstream.Upstream
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad ecosystem or hostname"
// @Failure		403	{object}	ErrorEnvelope	"quota_exceeded: tenant has reached its upstream/helm-registry limit"
// @Failure		409	{object}	ErrorEnvelope	"conflict: hostname already in use"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstreams [post]
func createUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req createUpstreamRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.Ecosystem == registries.Docker {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "docker registries are created with the registries endpoint, not as upstream mirrors",
				FieldError{Field: "ecosystem", Message: "create a docker registry with POST /api/v1/tenants/{tenant_id}/registries"})
			return
		}
		if req.Ecosystem != "helm" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "ecosystem must be helm",
				FieldError{Field: "ecosystem", Message: "must be helm"})
			return
		}
		if !IsValidHostname(req.Hostname) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "hostname is required and must not contain whitespace or a scheme/path",
				FieldError{Field: "hostname", Message: "required, no whitespace or scheme/path"})
			return
		}
		// upstream_host is the real outbound fetch target — unlike
		// hostname above (just the inbound claim a client connects to),
		// letting this resolve to a loopback/link-local/private address
		// is a live SSRF: kurra's own process fetches it, and the
		// caller is a tenant admin, not an automatically-trusted
		// operator in a self-signup multi-tenant SaaS. See
		// IsSafeUpstreamHost's doc.
		if !IsSafeUpstreamHostPort(c.Request.Context(), PrincipalFrom(c).OrganizationID, req.UpstreamHost) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "upstream_host must be a public, resolvable host — not loopback, link-local, or a private address",
				FieldError{Field: "upstream_host", Message: "must not resolve to a loopback/link-local/private address"})
			return
		}
		if !HostnameQuotaOK(c, deps, tenantID) {
			return
		}

		up, err := deps.Upstreams.CreateUpstream(c.Request.Context(), tenantID, req.Name, req.Hostname, req.UpstreamHost, req.Ecosystem)
		if errors.Is(err, upstream.ErrHostnameTaken) {
			WriteError(c, http.StatusConflict, CodeConflict, "hostname already in use")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "create upstream")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionUpstreamCreate)
			event.Detail = fmt.Sprintf("ecosystem=%s hostname=%s", req.Ecosystem, req.Hostname)
			event.TenantID = tenantID
			if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusCreated, up)
	}
}

// listUpstreamsHandler lists a tenant's configured OCI mirror upstreams.
//
// @Summary		List upstream mirrors
// @Description	Requires the `read_only` role on `tenant_id`.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]upstreamResponse,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstreams [get]
func listUpstreamsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := upstream.ListFilter{Cursor: c.Query("cursor"), Limit: limit}
		page, err := deps.Upstreams.ListUpstreams(c.Request.Context(), tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list upstreams")
			return
		}

		principal := PrincipalFrom(c)
		tracker := deps.Gateway.SelectHealthTracker(c.Request.Context(), principal.OrganizationID)
		records := make([]upstreamResponse, len(page.Records))
		for i, up := range page.Records {
			records[i] = upstreamResponse{Upstream: up}
			if tracker != nil {
				if summary, err := tracker.Status(c.Request.Context(), healthKey(tenantID, up.ID)); err == nil {
					records[i].Health = &upstreamHealthResponse{
						Status:     health.Classify(summary.Successes, summary.Failures),
						Successes:  summary.Successes,
						Failures:   summary.Failures,
						WindowSecs: int(summary.Window.Seconds()),
					}
				}
			}
		}

		c.JSON(http.StatusOK, gin.H{
			"data": records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// upstreamResponse is a configured upstream mirror along with its
// current passive health, computed from recent request outcomes.
// health is omitted only in the rare case where health tracking isn't
// available at all; once it's available but there isn't yet enough
// traffic to judge, status reads "unknown" rather than being omitted.
type upstreamResponse struct {
	upstream.Upstream
	Health *upstreamHealthResponse `json:"health,omitempty"`
} //@name Upstream

// upstreamHealthResponse summarizes one upstream's health over a
// recent rolling window of requests.
type upstreamHealthResponse struct {
	Status     string `json:"status"` // "ok" | "degraded" | "down" | "unknown"
	Successes  int    `json:"successes"`
	Failures   int    `json:"failures"`
	WindowSecs int    `json:"window_secs"`
} //@name UpstreamHealth

// deleteOrphanedUpstreamCredential best-effort deletes the credential
// configured for (tenantID, ecosystem, upstreamID), if any, after the
// upstream row itself has already been deleted. upstream_credentials.
// upstream_id has no DB-level cascade onto oci_upstreams or
// apt_upstreams — it can't, since one column can't FK to two different
// tables (see the apt_upstreams migration's comment) — so a caller that
// deletes a docker/helm/apt upstream is responsible for this cleanup
// itself, or the credential becomes an orphaned row that still shows up
// in GET .../credentials, referencing an upstream_id nothing resolves to
// anymore.
//
// Deliberately never fails the caller's request: the upstream row is
// already gone by the time this runs (the primary, security-relevant
// operation), so a hiccup here — deps.Credentials being unwired, a
// transient store error — degrades to a harmless leftover row rather
// than leaving the upstream "stuck" undeletable over an unrelated
// failure. Logged, not silently dropped.
func deleteOrphanedUpstreamCredential(ctx context.Context, deps Deps, tenantID, ecosystem, upstreamID string) {
	if deps.Credentials == nil {
		return
	}
	resolved, err := deps.Credentials.GetCredential(ctx, tenantID, ecosystem, upstreamID)
	if errors.Is(err, credential.ErrNotFound) {
		return // nothing configured — the common case
	}
	if err != nil {
		slog.WarnContext(ctx, "orphaned-credential lookup failed after upstream delete", "ecosystem", ecosystem, "upstream_id", upstreamID, "err", err)
		return
	}
	if err := deps.Credentials.DeleteCredential(ctx, tenantID, resolved.ID); err != nil {
		slog.WarnContext(ctx, "orphaned-credential delete failed after upstream delete", "ecosystem", ecosystem, "upstream_id", upstreamID, "err", err)
	}
}

// deleteUpstreamHandler removes a tenant's configured OCI mirror
// upstream, and any credential configured for it (see
// deleteOrphanedUpstreamCredential).
//
// @Summary		Delete an upstream mirror
// @Description	Requires the `admin` role on `tenant_id`.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			upstream_id	path	string	true	"Upstream ID"
// @Success		204	"no body"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstreams/{upstream_id} [delete]
func deleteUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		// Read the row before deleting it — DeleteUpstream only reports
		// success/failure, and the ecosystem value (which of the two
		// credential "buckets", "docker" or "helm", this upstream's
		// credential would be filed under) is only on the row itself.
		upstreamID := c.Param("upstream_id")
		up, getErr := deps.Upstreams.GetUpstream(c.Request.Context(), tenantID, upstreamID)

		if err := deps.Upstreams.DeleteUpstream(c.Request.Context(), tenantID, upstreamID); err != nil {
			WriteInternalError(c, err, "delete upstream")
			return
		}
		if getErr == nil {
			deleteOrphanedUpstreamCredential(c.Request.Context(), deps, tenantID, up.Ecosystem, up.ID)
		}

		if deps.Audit != nil {
			detail := "upstream_id=" + upstreamID
			if getErr == nil {
				detail = fmt.Sprintf("upstream_id=%s ecosystem=%s hostname=%s", up.ID, up.Ecosystem, up.Hostname)
			}
			event := newAuditEvent(c, audit.ActionUpstreamDelete)
			event.Detail = detail
			event.TenantID = tenantID
			if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// IsValidHostname does a coarse "looks like a hostname" check — not full
// RFC 1035 validation, just enough to catch an obviously wrong value
// early (empty, a full URL, whitespace), same posture as bucket.go's
// isValidRoleARN.
func IsValidHostname(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	return !strings.ContainsAny(host, " \t\n/:@")
}

// HostnameQuotaOK reports whether tenantID may claim one more hostname —
// an oci_upstreams mirror or a helm_registries virtual registry — without
// exceeding tenant.MaxUpstreams. The two share one quota because they
// share one hostname-claim ledger (registry_hostname_claims): a tenant
// with a cap of 3 shouldn't be able to get 3 mirrors *and* 3 virtual
// registries by exploiting the fact that they're different tables.
// Writes a 403 quota_exceeded and returns false if the tenant is already
// at its limit. deps.Upstreams/deps.HelmRegistries being nil (a caller
// that hasn't wired one in) counts as zero rows from that store rather
// than erroring — see NewHostRouter's own "nil store means unused"
// convention.
func HostnameQuotaOK(c *gin.Context, deps Deps, tenantID string) bool {
	ctx := c.Request.Context()
	tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
	if err != nil {
		WriteInternalError(c, err, "tenant lookup")
		return false
	}
	// A zero MaxUpstreams reads as "no cap configured" rather than "may
	// create none" — every real tenant row has a real, positive default
	// (see the organizations migration), so 0 only ever comes from a
	// fake/test Tenant that doesn't care about quotas. A license's own
	// limit (see internal/entitlement), when offered, overrides the row's
	// configured value the same way — this is what makes MaxUpstreams
	// licensable rather than just a fixed per-tenant setting.
	limit := tenant.MaxUpstreams
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, tenant.OrganizationID)
		if err != nil {
			WriteInternalError(c, err, "entitlement lookup")
			return false
		}
		if limits.MaxUpstreams > 0 {
			limit = limits.MaxUpstreams
		}
	}
	if limit <= 0 {
		return true
	}

	count := 0
	if deps.Upstreams != nil {
		n, err := deps.Upstreams.CountUpstreams(ctx, tenantID)
		if err != nil {
			WriteInternalError(c, err, "upstream count")
			return false
		}
		count += n
	}
	if deps.HelmRegistries != nil {
		n, err := deps.HelmRegistries.CountRegistries(ctx, tenantID)
		if err != nil {
			WriteInternalError(c, err, "helm registry count")
			return false
		}
		count += n
	}

	if count >= limit {
		WriteError(c, http.StatusForbidden, CodeQuotaExceeded, fmt.Sprintf("tenant has reached its upstream/helm-registry limit (%d)", limit))
		return false
	}
	return true
}

type createAptUpstreamRequest struct {
	Name string `json:"name"`
	// Slug is the URL path segment identifying this upstream:
	// GET /apt/{slug}/... . Unique per tenant, not global.
	Slug         string `json:"slug"`
	UpstreamBase string `json:"upstream_base"`
} //@name CreateAptUpstreamRequest

// IsValidAptUpstreamSlug reports whether slug is safe to use as a single
// URL path segment: non-empty, bounded, and restricted to the same
// unreserved character set a real apt client's sources.list URI would
// carry without needing escaping (letters, digits, "-", "_", ".") — no
// "/", no whitespace, no "..".
func IsValidAptUpstreamSlug(slug string) bool {
	if slug == "" || len(slug) > 200 || slug == "." || slug == ".." {
		return false
	}
	for _, r := range slug {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// IsValidAptUpstreamBase reports whether raw looks like a safe apt
// repository base URL: an absolute http(s) URL with a host and no
// embedded userinfo (a tenant configures a separate credential via
// POST .../credentials instead — see internal/credential — so a
// user:pass@host value here would only ever be silently ignored,
// confusing rather than useful). Unlike IsValidHostname's coarse "not
// obviously wrong" check, UpstreamBase is interpolated directly into
// every outbound fetch URL (internal/registry/apt.Adapter), so a
// malformed value is worth rejecting at creation with a 422 rather than
// failing every subsequent fetch with an opaque 502. Also rejects a
// host that resolves to a loopback/link-local/private/unspecified
// address — see IsSafeUpstreamHost's doc for why a tenant-configured
// fetch target can't be trusted just because it parses cleanly.
func IsValidAptUpstreamBase(ctx context.Context, orgID, raw string) bool {
	if raw == "" || len(raw) > 2000 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.Host == "" || u.User != nil {
		return false
	}
	if !IsSafeUpstreamHost(ctx, orgID, u.Hostname()) {
		return false
	}
	return true
}

// AptUpstreamQuotaOK reports whether tenantID may configure one more apt
// upstream without exceeding tenant.MaxUpstreams — the same cap
// HostnameQuotaOK enforces for OCI mirrors/virtual Helm registries,
// reused here since it's the same underlying concept ("how many upstream
// connections may this tenant configure"), but counted independently:
// unlike docker/helm, apt upstreams don't share a hostname-claim ledger
// with anything (see registry_hostname_claims), so there's no reason a
// tenant's apt-upstream budget should compete with their OCI-mirror/
// virtual-Helm-registry budget the way those two share one count. Writes
// a 403 quota_exceeded and returns false if the tenant is already at its
// limit.
func AptUpstreamQuotaOK(c *gin.Context, deps Deps, tenantID string) bool {
	ctx := c.Request.Context()
	tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
	if err != nil {
		WriteInternalError(c, err, "tenant lookup")
		return false
	}
	limit := tenant.MaxUpstreams
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, tenant.OrganizationID)
		if err != nil {
			WriteInternalError(c, err, "entitlement lookup")
			return false
		}
		if limits.MaxUpstreams > 0 {
			limit = limits.MaxUpstreams
		}
	}
	if limit <= 0 {
		return true
	}

	count, err := deps.AptUpstreams.CountUpstreams(ctx, tenantID)
	if err != nil {
		WriteInternalError(c, err, "apt upstream count")
		return false
	}
	if count >= limit {
		WriteError(c, http.StatusForbidden, CodeQuotaExceeded, fmt.Sprintf("tenant has reached its apt-upstream limit (%d)", limit))
		return false
	}
	return true
}

// createAptUpstreamHandler creates a tenant-configured apt repository
// upstream — see internal/aptupstream and the apt ecosystem design.
//
// @Summary		Create an apt upstream
// @Description	Requires the `admin` role on `tenant_id`.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string						true	"Tenant ID"
// @Param			body		body	createAptUpstreamRequest	true	"Apt upstream"
// @Success		201	{object}	aptupstream.Upstream
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		409	{object}	ErrorEnvelope	"conflict: slug already in use for this tenant"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad name/slug/upstream_base"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/apt-upstreams [post]
func createAptUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req createAptUpstreamRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.Name == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is required",
				FieldError{Field: "name", Message: "required"})
			return
		}
		if !IsValidAptUpstreamSlug(req.Slug) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "slug is required and must be a single URL path segment (letters, digits, -, _, ., no whitespace or /)",
				FieldError{Field: "slug", Message: "required, single URL path segment"})
			return
		}
		if !IsValidAptUpstreamBase(c.Request.Context(), PrincipalFrom(c).OrganizationID, req.UpstreamBase) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "upstream_base must be an absolute http(s) URL with no embedded credentials",
				FieldError{Field: "upstream_base", Message: "must be an absolute http(s) URL, no embedded credentials"})
			return
		}
		if !AptUpstreamQuotaOK(c, deps, tenantID) {
			return
		}

		up, err := deps.AptUpstreams.CreateUpstream(c.Request.Context(), tenantID, req.Name, req.Slug, req.UpstreamBase)
		if errors.Is(err, aptupstream.ErrSlugTaken) {
			WriteError(c, http.StatusConflict, CodeConflict, "slug already in use")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "create apt upstream")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionAptUpstreamCreate)
			event.Detail = fmt.Sprintf("slug=%s upstream_base=%s", req.Slug, req.UpstreamBase)
			event.TenantID = tenantID
			if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusCreated, up)
	}
}

// listAptUpstreamsHandler lists a tenant's configured apt upstreams.
//
// @Summary		List apt upstreams
// @Description	Requires the `read_only` role on `tenant_id`.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]aptupstream.Upstream,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/apt-upstreams [get]
func listAptUpstreamsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := aptupstream.ListFilter{Cursor: c.Query("cursor"), Limit: limit}
		page, err := deps.AptUpstreams.ListUpstreams(c.Request.Context(), tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list apt upstreams")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"data": page.Records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// deleteAptUpstreamHandler removes a tenant's configured apt upstream,
// and any credential configured for it (see
// deleteOrphanedUpstreamCredential). Unlike deleteUpstreamHandler (OCI),
// there's no need to read the row back first to learn its ecosystem —
// every apt_upstreams row's ecosystem is "apt", never ambiguous the way
// docker/helm share one table.
//
// @Summary		Delete an apt upstream
// @Description	Requires the `admin` role on `tenant_id`.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			upstream_id	path	string	true	"Apt upstream ID"
// @Success		204	"no body"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/apt-upstreams/{upstream_id} [delete]
func deleteAptUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		upstreamID := c.Param("upstream_id")

		if err := deps.AptUpstreams.DeleteUpstream(c.Request.Context(), tenantID, upstreamID); err != nil {
			WriteInternalError(c, err, "delete apt upstream")
			return
		}
		deleteOrphanedUpstreamCredential(c.Request.Context(), deps, tenantID, "apt", upstreamID)

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionAptUpstreamDelete)
			event.Detail = "upstream_id=" + upstreamID
			event.TenantID = tenantID
			if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

type createComposerUpstreamRequest struct {
	Name string `json:"name"`
	// Slug is the URL path segment identifying this upstream:
	// GET /composer/{slug}/... . Unique per tenant, not global.
	Slug         string `json:"slug"`
	UpstreamBase string `json:"upstream_base"`
	// Kind is "mirror" (the default, when omitted). "published" is refused:
	// hosted packages belong to a hosted registry.
	Kind string `json:"kind"`
} //@name CreateComposerUpstreamRequest

// IsValidComposerUpstreamSlug reports whether slug is safe to use as a
// single URL path segment — same rule as IsValidAptUpstreamSlug
// (deliberately duplicated, not shared: see internal/composerupstream's
// package doc on why this is a sample-size-of-two, not yet the point to
// extract a shared helper).
func IsValidComposerUpstreamSlug(slug string) bool {
	if slug == "" || len(slug) > 200 || slug == "." || slug == ".." {
		return false
	}
	for _, r := range slug {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// IsValidComposerUpstreamBase reports whether raw looks like a safe
// Composer repository base URL — same rule, and the same rationale, as
// IsValidAptUpstreamBase.
func IsValidComposerUpstreamBase(ctx context.Context, orgID, raw string) bool {
	if raw == "" || len(raw) > 2000 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.Host == "" || u.User != nil {
		return false
	}
	if !IsSafeUpstreamHost(ctx, orgID, u.Hostname()) {
		return false
	}
	return true
}

// ComposerUpstreamQuotaOK reports whether tenantID may configure one
// more Composer upstream without exceeding tenant.MaxUpstreams — counted
// independently of apt's/OCI's own upstream budgets, same reasoning as
// AptUpstreamQuotaOK's doc. Writes a 403 quota_exceeded and returns false
// if the tenant is already at its limit.
func ComposerUpstreamQuotaOK(c *gin.Context, deps Deps, tenantID string) bool {
	ctx := c.Request.Context()
	tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
	if err != nil {
		WriteInternalError(c, err, "tenant lookup")
		return false
	}
	limit := tenant.MaxUpstreams
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, tenant.OrganizationID)
		if err != nil {
			WriteInternalError(c, err, "entitlement lookup")
			return false
		}
		if limits.MaxUpstreams > 0 {
			limit = limits.MaxUpstreams
		}
	}
	if limit <= 0 {
		return true
	}

	count, err := deps.ComposerUpstreams.CountUpstreams(ctx, tenantID)
	if err != nil {
		WriteInternalError(c, err, "composer upstream count")
		return false
	}
	if count >= limit {
		WriteError(c, http.StatusForbidden, CodeQuotaExceeded, fmt.Sprintf("tenant has reached its composer-upstream limit (%d)", limit))
		return false
	}
	return true
}

// createComposerUpstreamHandler creates a tenant-configured Composer
// repository upstream — see internal/composerupstream and
// docs/composer/README.md.
//
// @Summary		Create a composer upstream
// @Description	Requires the `admin` role on `tenant_id`.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string							true	"Tenant ID"
// @Param			body		body	createComposerUpstreamRequest	true	"Composer upstream"
// @Success		201	{object}	composerupstream.Upstream
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		409	{object}	ErrorEnvelope	"conflict: slug already in use for this tenant"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad name/slug/upstream_base"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/composer-upstreams [post]
func createComposerUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req createComposerUpstreamRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.Name == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is required",
				FieldError{Field: "name", Message: "required"})
			return
		}
		if !IsValidComposerUpstreamSlug(req.Slug) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "slug is required and must be a single URL path segment (letters, digits, -, _, ., no whitespace or /)",
				FieldError{Field: "slug", Message: "required, single URL path segment"})
			return
		}
		if !IsValidComposerUpstreamBase(c.Request.Context(), PrincipalFrom(c).OrganizationID, req.UpstreamBase) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "upstream_base must be an absolute http(s) URL with no embedded credentials",
				FieldError{Field: "upstream_base", Message: "must be an absolute http(s) URL, no embedded credentials"})
			return
		}
		kind := req.Kind
		if kind == "" {
			kind = composerupstream.KindMirror
		}
		if kind == composerupstream.KindPublished {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "packages are hosted in a hosted Composer registry, not in an upstream; create a registry of kind hosted instead",
				FieldError{Field: "kind", Message: "\"published\" is no longer accepted; use a hosted registry"})
			return
		}
		if kind != composerupstream.KindMirror {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "kind must be \"mirror\"",
				FieldError{Field: "kind", Message: "must be \"mirror\""})
			return
		}
		if !ComposerUpstreamQuotaOK(c, deps, tenantID) {
			return
		}

		up, err := deps.ComposerUpstreams.CreateUpstream(c.Request.Context(), tenantID, req.Name, req.Slug, req.UpstreamBase, kind)
		if errors.Is(err, composerupstream.ErrSlugTaken) {
			WriteError(c, http.StatusConflict, CodeConflict, "slug already in use")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "create composer upstream")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionComposerUpstreamCreate)
			event.Detail = fmt.Sprintf("slug=%s upstream_base=%s", req.Slug, req.UpstreamBase)
			event.TenantID = tenantID
			if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusCreated, up)
	}
}

// listComposerUpstreamsHandler lists a tenant's configured Composer
// upstreams.
//
// @Summary		List composer upstreams
// @Description	Requires the `read_only` role on `tenant_id`.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]composerupstream.Upstream,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/composer-upstreams [get]
func listComposerUpstreamsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := composerupstream.ListFilter{Cursor: c.Query("cursor"), Limit: limit}
		page, err := deps.ComposerUpstreams.ListUpstreams(c.Request.Context(), tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list composer upstreams")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"data": page.Records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// deleteComposerUpstreamHandler removes a tenant's configured Composer
// upstream, and any credential configured for it — same shape as
// deleteAptUpstreamHandler.
//
// @Summary		Delete a composer upstream
// @Description	Requires the `admin` role on `tenant_id`.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			upstream_id	path	string	true	"Composer upstream ID"
// @Success		204	"no body"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/composer-upstreams/{upstream_id} [delete]
func deleteComposerUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		upstreamID := c.Param("upstream_id")

		if err := deps.ComposerUpstreams.DeleteUpstream(c.Request.Context(), tenantID, upstreamID); err != nil {
			WriteInternalError(c, err, "delete composer upstream")
			return
		}
		deleteOrphanedUpstreamCredential(c.Request.Context(), deps, tenantID, "composer", upstreamID)

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionComposerUpstreamDelete)
			event.Detail = "upstream_id=" + upstreamID
			event.TenantID = tenantID
			if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

type createRPMUpstreamRequest struct {
	Name string `json:"name"`
	// Slug is the URL path segment identifying this upstream:
	// GET /rpm/{slug}/... . Unique per tenant, not global.
	Slug         string `json:"slug"`
	UpstreamBase string `json:"upstream_base"`
	// Kind is "mirror" (the default, when omitted) or "published" — see
	// rpmupstream.Upstream.Kind's doc.
	Kind string `json:"kind"`
} //@name CreateRPMUpstreamRequest

// IsValidRPMUpstreamSlug reports whether slug is safe to use as a
// single URL path segment — same rule as IsValidAptUpstreamSlug/
// IsValidComposerUpstreamSlug (deliberately duplicated a third time, not
// shared: see internal/rpmupstream's package doc on the "extract a
// shared package" follow-up this is now the named trigger for).
func IsValidRPMUpstreamSlug(slug string) bool {
	if slug == "" || len(slug) > 200 || slug == "." || slug == ".." {
		return false
	}
	for _, r := range slug {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// IsValidRPMUpstreamBase reports whether raw looks like a safe RPM
// repository base URL — same rule, and the same rationale, as
// IsValidAptUpstreamBase.
func IsValidRPMUpstreamBase(ctx context.Context, orgID, raw string) bool {
	if raw == "" || len(raw) > 2000 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.Host == "" || u.User != nil {
		return false
	}
	if !IsSafeUpstreamHost(ctx, orgID, u.Hostname()) {
		return false
	}
	return true
}

// RPMUpstreamQuotaOK reports whether tenantID may configure one more RPM
// upstream without exceeding tenant.MaxUpstreams — counted independently
// of apt's/composer's/OCI's own upstream budgets, same reasoning as
// AptUpstreamQuotaOK's doc. Writes a 403 quota_exceeded and returns false
// if the tenant is already at its limit.
func RPMUpstreamQuotaOK(c *gin.Context, deps Deps, tenantID string) bool {
	ctx := c.Request.Context()
	tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
	if err != nil {
		WriteInternalError(c, err, "tenant lookup")
		return false
	}
	limit := tenant.MaxUpstreams
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, tenant.OrganizationID)
		if err != nil {
			WriteInternalError(c, err, "entitlement lookup")
			return false
		}
		if limits.MaxUpstreams > 0 {
			limit = limits.MaxUpstreams
		}
	}
	if limit <= 0 {
		return true
	}

	count, err := deps.RPMUpstreams.CountUpstreams(ctx, tenantID)
	if err != nil {
		WriteInternalError(c, err, "rpm upstream count")
		return false
	}
	if count >= limit {
		WriteError(c, http.StatusForbidden, CodeQuotaExceeded, fmt.Sprintf("tenant has reached its rpm-upstream limit (%d)", limit))
		return false
	}
	return true
}

// createRPMUpstreamHandler creates a tenant-configured yum/dnf
// repository upstream — see internal/rpmupstream and
// docs/rpm/README.md.
//
// @Summary		Create an rpm upstream
// @Description	Requires the `admin` role on `tenant_id`.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	createRPMUpstreamRequest	true	"RPM upstream"
// @Success		201	{object}	rpmupstream.Upstream
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		409	{object}	ErrorEnvelope	"conflict: slug already in use for this tenant"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad name/slug/upstream_base"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/rpm-upstreams [post]
func createRPMUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req createRPMUpstreamRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.Name == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is required",
				FieldError{Field: "name", Message: "required"})
			return
		}
		if !IsValidRPMUpstreamSlug(req.Slug) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "slug is required and must be a single URL path segment (letters, digits, -, _, ., no whitespace or /)",
				FieldError{Field: "slug", Message: "required, single URL path segment"})
			return
		}
		if !IsValidRPMUpstreamBase(c.Request.Context(), PrincipalFrom(c).OrganizationID, req.UpstreamBase) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "upstream_base must be an absolute http(s) URL with no embedded credentials",
				FieldError{Field: "upstream_base", Message: "must be an absolute http(s) URL, no embedded credentials"})
			return
		}
		kind := req.Kind
		if kind == "" {
			kind = rpmupstream.KindMirror
		}
		if kind != rpmupstream.KindMirror && kind != rpmupstream.KindPublished {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "kind must be \"mirror\" or \"published\"",
				FieldError{Field: "kind", Message: "must be \"mirror\" or \"published\""})
			return
		}
		if !RPMUpstreamQuotaOK(c, deps, tenantID) {
			return
		}

		up, err := deps.RPMUpstreams.CreateUpstream(c.Request.Context(), tenantID, req.Name, req.Slug, req.UpstreamBase, kind)
		if errors.Is(err, rpmupstream.ErrSlugTaken) {
			WriteError(c, http.StatusConflict, CodeConflict, "slug already in use")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "create rpm upstream")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionRPMUpstreamCreate)
			event.Detail = fmt.Sprintf("slug=%s upstream_base=%s", req.Slug, req.UpstreamBase)
			event.TenantID = tenantID
			if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusCreated, up)
	}
}

// listRPMUpstreamsHandler lists a tenant's configured RPM upstreams.
//
// @Summary		List rpm upstreams
// @Description	Requires the `read_only` role on `tenant_id`.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]rpmupstream.Upstream,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/rpm-upstreams [get]
func listRPMUpstreamsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := rpmupstream.ListFilter{Cursor: c.Query("cursor"), Limit: limit}
		page, err := deps.RPMUpstreams.ListUpstreams(c.Request.Context(), tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list rpm upstreams")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"data": page.Records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// deleteRPMUpstreamHandler removes a tenant's configured RPM upstream,
// and any credential configured for it — same shape as
// deleteAptUpstreamHandler/deleteComposerUpstreamHandler.
//
// @Summary		Delete an rpm upstream
// @Description	Requires the `admin` role on `tenant_id`.
// @Tags			upstreams
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			upstream_id	path	string	true	"RPM upstream ID"
// @Success		204	"no body"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/rpm-upstreams/{upstream_id} [delete]
func deleteRPMUpstreamHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		upstreamID := c.Param("upstream_id")

		if err := deps.RPMUpstreams.DeleteUpstream(c.Request.Context(), tenantID, upstreamID); err != nil {
			WriteInternalError(c, err, "delete rpm upstream")
			return
		}
		deleteOrphanedUpstreamCredential(c.Request.Context(), deps, tenantID, "rpm", upstreamID)

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionRPMUpstreamDelete)
			event.Detail = "upstream_id=" + upstreamID
			event.TenantID = tenantID
			if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// createCredentialHandler upserts the tenant's credential for one
// ecosystem (or, for docker/helm/apt/composer/rpm, one specific
// tenant-configured upstream — see isMultiUpstreamEcosystem) — see
// internal/credential and the architecture doc.
//
// @Summary		Set an upstream credential
// @Description	Requires the `admin` role on `tenant_id`. The secret is write-only: never echoed
// @Description	back, here or by GET; the response is metadata only.
// @Tags			credentials
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string						true	"Tenant ID"
// @Param			body		body	createCredentialRequest	true	"Credential"
// @Success		201	{object}	credential.Credential
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad ecosystem/scheme, or missing secret/`upstream_id`"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/credentials [post]
func createCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req createCredentialRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if !credentialedEcosystems[req.Ecosystem] {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "ecosystem must be one of: npm, pypi, nuget, go, cargo, maven, docker, helm, apt, composer, rpm",
				FieldError{Field: "ecosystem", Message: "must be one of: npm, pypi, nuget, go, cargo, maven, docker, helm, apt, composer, rpm"})
			return
		}
		if isMultiUpstreamEcosystem(req.Ecosystem) == (req.UpstreamID == "") {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "upstream_id is required for docker/helm/apt/composer/rpm and must be empty for every other ecosystem",
				FieldError{Field: "upstream_id", Message: "required for docker/helm/apt/composer/rpm, must be empty otherwise"})
			return
		}
		if req.Scheme != "bearer" && req.Scheme != "basic" && req.Scheme != "raw" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "scheme must be bearer, basic, or raw",
				FieldError{Field: "scheme", Message: "must be bearer, basic, or raw"})
			return
		}
		if req.Secret == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "secret is required",
				FieldError{Field: "secret", Message: "is required"})
			return
		}
		// upstream_credentials' unique index is on upstream_id alone (no
		// tenant_id component — see the ON CONFLICT clause
		// SetCredential's postgres implementation builds), so without
		// this ownership check a tenant could upsert a credential keyed
		// to another tenant's upstream_id and silently overwrite theirs.
		// GetUpstream is already tenant-scoped and returns ErrNotFound
		// both when the id doesn't exist and when it belongs to a
		// different tenant — same "cross-tenant existence must not leak"
		// shape every other ownership check in this file follows.
		if isMultiUpstreamEcosystem(req.Ecosystem) {
			ownErr := errUpstreamStoreUnavailable
			switch req.Ecosystem {
			case "apt":
				if deps.AptUpstreams != nil {
					_, ownErr = deps.AptUpstreams.GetUpstream(c.Request.Context(), tenantID, req.UpstreamID)
				}
			case "composer":
				if deps.ComposerUpstreams != nil {
					_, ownErr = deps.ComposerUpstreams.GetUpstream(c.Request.Context(), tenantID, req.UpstreamID)
				}
			case "rpm":
				if deps.RPMUpstreams != nil {
					_, ownErr = deps.RPMUpstreams.GetUpstream(c.Request.Context(), tenantID, req.UpstreamID)
				}
			default:
				if deps.Upstreams != nil {
					_, ownErr = deps.Upstreams.GetUpstream(c.Request.Context(), tenantID, req.UpstreamID)
				}
			}
			if ownErr != nil {
				WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "upstream_id does not reference an existing upstream for this tenant",
					FieldError{Field: "upstream_id", Message: "must reference an existing upstream owned by this tenant"})
				return
			}
		}

		cred, err := deps.Credentials.SetCredential(c.Request.Context(), tenantID, req.Ecosystem, req.UpstreamID, req.Scheme, req.Username, req.Secret)
		if err != nil {
			WriteInternalError(c, err, "set credential")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionCredentialSet)
			event.Detail = fmt.Sprintf("ecosystem=%s upstream_id=%q scheme=%s", req.Ecosystem, req.UpstreamID, req.Scheme)
			event.TenantID = tenantID
			if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusCreated, cred)
	}
}

// listCredentialsHandler lists a tenant's configured upstream credentials.
//
// @Summary		List upstream credentials
// @Description	Requires the `read_only` role on `tenant_id`. Secrets are never included.
// @Tags			credentials
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]credential.Credential,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/credentials [get]
func listCredentialsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := credential.ListFilter{Cursor: c.Query("cursor"), Limit: limit}
		page, err := deps.Credentials.ListCredentials(c.Request.Context(), tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list credentials")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"data": page.Records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// deleteCredentialHandler removes a tenant's upstream credential.
//
// @Summary		Delete an upstream credential
// @Description	Requires the `admin` role on `tenant_id`.
// @Tags			credentials
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			credential_id	path	string	true	"Credential ID"
// @Success		204	"no body"
// @Failure		404	{object}	ErrorEnvelope	"not_found: credential not found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/credentials/{credential_id} [delete]
func deleteCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		credentialID := c.Param("credential_id")
		err := deps.Credentials.DeleteCredential(c.Request.Context(), tenantID, credentialID)
		if errors.Is(err, credential.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "credential not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "delete credential")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionCredentialDelete)
			event.Detail = "credential_id=" + credentialID
			event.TenantID = tenantID
			if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
				slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}
