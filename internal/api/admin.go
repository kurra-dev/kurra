package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
	_ "github.com/kurra-dev/kurra/internal/usage" // for swag's @Success usage.Counters annotation only
)

// ValidateRoleName resolves a `role`/`default_role` request field
// against rbacStore, returning the equivalent tenancy.Role and true when
// it names either a system role or one of tenantID's own custom roles —
// see rbac.Store.ResolveRoleForTenant's doc.
// createTokenHandler/putTenantUserRoleHandler (below) and
// enterprise/sso's createConnectionHandler all accept a role *name*, not
// a role_id; it's the Store call underneath, not this signature, that's
// tenant-aware — a system-role-only lookup could never find a tenant's
// own custom role. Exported (not admin.go-local) so enterprise/sso can
// share the same resolution and error text rather than keeping its own
// hardcoded role list out of sync with whatever this catalog actually
// allows.
//
// A nil rbacStore denies every role name rather than falling back to a
// hardcoded list or panicking — fail closed, consistent with
// HasPermission's own no-resolver posture. A real one is mandatory
// infrastructure in production (cmd/kurra/main.go
// always wires one), but any test exercising this must still wire a
// real (fake/in-memory) rbac.Store — see internal/rbac/rbactest.
//
// RoleValidationMessage/RoleValidationFieldMessage are this function's
// 422 response text — general enough to cover both a mistyped system
// role name and a mistyped or unlicensed-tenant's custom role name,
// rather than naming only the five fixed roles as if they were still the
// only valid values.
const (
	RoleValidationMessage      = "role must be a system role (admin, security_manager, publisher, reader, auditor) or one of this tenant's own custom roles"
	RoleValidationFieldMessage = "must be admin, security_manager, publisher, reader, auditor, or an existing custom role for this tenant"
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
	// Slug is optional: omitted, the server derives it from the name.
	Slug string `json:"slug"`
	// GrantCreator optionally adds the caller to the new tenant with this
	// system role. The caller may only grant a role whose permissions they
	// hold, and the grant counts against the organization's seat limit.
	GrantCreator string `json:"grant_creator,omitempty"`
} //@name CreateTenantRequest

// createdTenantResponse is the create response: the tenant, plus the role
// the creator was given when grant_creator was honoured.
type createdTenantResponse struct {
	tenancy.Tenant
	CreatorRole string `json:"creator_role,omitempty"`
} //@name CreatedTenant

// orgTenantsMeta is the organization tenant list's pagination metadata.
// Total is present when the store can count; it is the number of tenants
// the request lists across all pages.
type orgTenantsMeta struct {
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
	Total      *int   `json:"total,omitempty"`
} //@name OrgTenantsMeta

type settingsRequest struct {
	Settings map[string]any `json:"settings"`
} //@name SettingsRequest

type createTokenRequest struct {
	Name string `json:"name"`
	Role string `json:"role"`
	// UserID optionally attributes the minted token to a specific user
	// created via POST .../users, instead of the caller (the default
	// when left empty). Must belong to `tenant_id`. Use this so a
	// multi-admin tenant can issue an accountable token to a named
	// person rather than a shared one.
	UserID string `json:"user_id,omitempty"`
	// Permissions narrows the token to these permission keys, none of which
	// the caller may lack itself. Omitted, the token holds the permissions of
	// `role`. Effective access is the token's permissions intersected with
	// its owner's live permissions.
	Permissions []string `json:"permissions,omitempty"`
	// RegistryIDs limits the token to these registries of the tenant, which
	// then may only be given registry permissions. Empty means every
	// registry of the tenant, including ones created later.
	RegistryIDs []string `json:"registry_ids,omitempty"`
	// ExpiresInDays and NeverExpires work as on POST /me/tokens: omitted
	// means 90 days, or the maximum token lifetime when that is shorter.
	ExpiresInDays *float64 `json:"expires_in_days,omitempty"`
	NeverExpires  bool     `json:"never_expires,omitempty"`
} //@name CreateTokenRequest

type createTenantUserRequest struct {
	Email string `json:"email"`
	// Role is the role to grant in the tenant: a system role or one of the
	// tenant's own custom roles. Defaults to reader.
	Role string `json:"role,omitempty"`
} //@name CreateTenantUserRequest

// createTokenHandler mints a new API token for a tenant.
//
// @Summary		Create an API token
// @Description	Requires the `admin` role on `tenant_id`. The plaintext token is returned exactly
// @Description	once, in this response; it is never retrievable again afterward. Attributed
// @Description	to the caller by default, or to `user_id` (see POST .../users) when set.
// @Description	The token holds the permissions of `role`, or only the `permissions` requested
// @Description	when given, each of which the caller must hold itself (403 permission_escalation
// @Description	otherwise); its owner's own
// @Description	permissions still bound it at every request. A role never carries an org-scoped
// @Description	permission; one listed in `permissions` must be held through the caller's
// @Description	organization role, and is kept only while the owner's organization role grants it.
// @Description	`registry_ids` limits it to
// @Description	those registries (registry permissions only); empty means every registry
// @Description	of the tenant. Lifetime works as on POST /api/v1/me/tokens.
// @Tags			tokens
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string				true	"Tenant ID"
// @Param			body		body	createTokenRequest	true	"Token name, role, permissions, `user_id`, optional registries and lifetime"
// @Success		201	{object}	auth.Token
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"permission_escalation: a permission, role or registry the caller does not hold"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad role (or one with no permissions), unknown registry, or invalid lifetime; or `user_id` not found / not in this tenant"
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
		// The bootstrap token is recognised by its name; nothing else may
		// carry it.
		if req.Name == auth.BootstrapTokenName {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is reserved",
				FieldError{Field: "name", Message: "is reserved"})
			return
		}
		ctx := c.Request.Context()
		role, ok := ValidateRoleName(ctx, deps.RBAC, tenantID, req.Role)
		if !ok {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, RoleValidationMessage,
				FieldError{Field: "role", Message: RoleValidationFieldMessage})
			return
		}

		roleRec, ok := resolveRoleForWrite(c, deps, tenantID, string(role))
		if !ok || refuseEscalation(c, deps, roleRec.ID, escalationGrantMessage) {
			return
		}
		// A caller that names only a role gets that role's permissions, as it always has;
		// naming permissions narrows the token below it.
		permissions := req.Permissions
		if len(permissions) == 0 {
			granted, err := deps.RBAC.PermissionsForRole(ctx, roleRec.ID)
			if err != nil {
				WriteInternalError(c, err, "role permissions")
				return
			}
			for key := range granted {
				permissions = append(permissions, key)
			}
		}
		scope, ok := tokenScopeFromRequest(c, deps, tenantID, permissions, req.RegistryIDs)
		if !ok {
			return
		}
		life, ok := lifetimeFromRequest(c, req.ExpiresInDays, req.NeverExpires)
		if !ok {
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
			target, err := deps.Tenancy.GetMembership(ctx, user.ID, tenantID)
			if errors.Is(err, tenancy.ErrNotFound) {
				WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "user_id does not belong to this tenant",
					FieldError{Field: "user_id", Message: "does not belong to this tenant"})
				return
			} else if err != nil {
				WriteInternalError(c, err, "membership lookup")
				return
			}
			if user.ID != createdBy && refuseEscalation(c, deps, target.RoleID, escalationModifyMessage) {
				return
			}
			createdBy = user.ID
		}

		token, err := issueUserTokenWithLifetime(ctx, deps, tenantID, req.Name, role, createdBy, life, &scope)
		if writeLifetimeError(c, err) {
			return
		}
		if err != nil {
			WriteInternalError(c, err, "create token")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTokenCreate)
			event.Detail = fmt.Sprintf("name=%q role=%s target_user=%s permissions=%s registries=%s", req.Name, role, createdBy, strings.Join(scope.Permissions, ","), registriesForAudit(scope))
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
// see tenancy.User's doc) and grants it a baseline RoleReader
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
// @Description	Requires the `users:write` permission on `tenant_id`. Grants `role` (default
// @Description	`reader`) under `tenant_id` immediately; PUT .../role changes it later. Does
// @Description	not itself create a token or send an invitation: pair with POST .../tokens'
// @Description	`user_id` to mint one for them.
// @Description	Behaviour change: an email that is already a member of the tenant is now a 409
// @Description	conflict (it used to answer 201 and keep the existing role). The role may not
// @Description	include permissions the caller does not hold (403 `permission_escalation`; holders
// @Description	of the system admin role may grant any role). A person who is not yet a member of
// @Description	any tenant of the organization takes a seat: 403 `quota_exceeded` once the
// @Description	organization's member limit (`max_members`, unlimited when unset) is reached.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string						true	"Tenant ID"
// @Param			body		body	createTenantUserRequest	true	"User email and optional role"
// @Success		201	{object}	tenantUserResponse
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"permission_escalation: the role holds permissions the caller does not (keys in details); quota_exceeded: member limit reached"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the email is already a member of this tenant"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: missing email, or bad role"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/users [post]
func createTenantUserHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		if ms := memberStoreOf(deps); ms != nil {
			createTenantUserWithMembers(c, deps, ms, tenantID)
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
			if _, err := deps.Tenancy.AddMembership(ctx, user.ID, tenantID, tenancy.RoleReader); err != nil {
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
// @Description	Requires the `users:read` permission on `tenant_id`. Every user has a role from the
// @Description	moment they're created; PUT .../users/{user_id}/role changes it. Filter with `q`
// @Description	(literal, case-insensitive substring of the email), `role` and `activity`
// @Description	(repeatable or comma list; `active_30d` = active within 30 days, `inactive` = active
// @Description	earlier, `never` = no session or token activity), and order with `sort` (`email`, `role`,
// @Description	`created_at`, `last_active_at`) and `dir` (`asc`, `desc`). Default order is
// @Description	`created_at` ascending; `last_active_at` defaults to descending, never-active members
// @Description	last. Keyset paging: with neither `limit` nor `cursor` the whole list is returned
// @Description	(capped at 1000); once either is sent the page size is `limit` (default 50, max 200). A
// @Description	cursor is only valid with the `sort` and `dir` it was issued for. `meta.total` is the
// @Description	filtered count. Each member carries `status` (`active`: signed in or used a credential;
// @Description	`pending`: neither yet), `auth_providers` (`github`, `sso`), `display_name`/`login` from a
// @Description	linked identity, `last_login_at`, `session_count` (live sessions in this tenant, only when
// @Description	sessions are kept in Postgres) and `token_count` (live API tokens in this tenant).
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			q			query	string	false	"Case-insensitive substring of the email"
// @Param			role		query	string	false	"Role name; repeatable or comma list"
// @Param			activity	query	string	false	"active_30d, inactive or never; repeatable or comma list"
// @Param			sort		query	string	false	"email, role, created_at or last_active_at (default created_at)"
// @Param			dir			query	string	false	"asc or desc (default asc; desc for last_active_at)"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200); with neither limit nor cursor the whole list (max 1000)"
// @Success		200	{object}	object{data=[]tenantUserResponse,meta=userListMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: unknown role, activity, sort or dir"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/users [get]
func listTenantUsersHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		if ms := memberStoreOf(deps); ms != nil {
			listTenantUsersWithMembers(c, deps, ms, tenantID)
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
	// The fields below are filled by the list on stores that support
	// member management; clients detect them by their presence.

	// Status is active (the member has signed in or used a credential) or
	// pending (neither yet). There is no disabled state.
	Status string `json:"status,omitempty"`
	// LastLoginAt is when the member's latest session in this tenant began.
	LastLoginAt *time.Time `json:"last_login_at,omitempty"`
	// SessionCount is the member's live sessions in this tenant; absent
	// when sessions are not kept in Postgres.
	SessionCount *int `json:"session_count,omitempty"`
	// TokenCount is the member's live API tokens in this tenant.
	TokenCount *int `json:"token_count,omitempty"`
	// AuthProviders names the linked sign-in providers (github, sso).
	AuthProviders []string `json:"auth_providers,omitempty"`
	// DisplayName and Login come from a linked sign-in identity.
	DisplayName string `json:"display_name,omitempty"`
	Login       string `json:"login,omitempty"`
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
// @Description	Requires the `users:write` permission on `tenant_id`. Changes the role of an
// @Description	existing member.
// @Description	Behaviour changes: a change that would leave the tenant with no admin (demoting the
// @Description	only admin, including the caller) is a 409 conflict. The new role may not include
// @Description	permissions the caller does not hold, and a member whose current role has
// @Description	permissions the caller lacks cannot be changed: 403 `permission_escalation`, offending
// @Description	keys in details (holders of the system admin role are exempt). A role change takes
// @Description	effect immediately: sessions resolve the role from the membership on every request,
// @Description	and the member's API tokens in this tenant that carry permissions the new role does
// @Description	not grant are revoked in the same transaction (the count is in the audit event).
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string						true	"Tenant ID"
// @Param			user_id		path	string						true	"User ID"
// @Param			body		body	putTenantUserRoleRequest	true	"Role"
// @Success		200	{object}	tenancy.Membership
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"permission_escalation: grants or modifies beyond the caller's own permissions (keys in details)"
// @Failure		404	{object}	ErrorEnvelope	"not_found: `user_id` not found, or not in this tenant"
// @Failure		409	{object}	ErrorEnvelope	"conflict: would leave the tenant without an admin"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad role"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/users/{user_id}/role [put]
func putTenantUserRoleHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		if ms := memberStoreOf(deps); ms != nil {
			putTenantUserRoleWithMembers(c, deps, ms, tenantID)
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
// anyone who belongs to more than one. On a MemberStore the removal also
// revokes the member's sessions and tokens in this tenant — see
// removeTenantUserWithMembers; the plain path below does not.
//
// @Summary		Remove a tenant user
// @Description	Requires the `users:write` permission on `tenant_id`. Removes the user's
// @Description	membership in `tenant_id` only. If they also belong to another tenant of the same
// @Description	organization, that access is untouched. Only works for a `user_id` that
// @Description	has a membership under `tenant_id`. A caller can't remove their own
// @Description	account this way, to prevent accidentally locking themselves out.
// @Description	Behaviour changes: removing the tenant's only admin is a 409 conflict; a member whose
// @Description	role has permissions the caller lacks cannot be removed (403 `permission_escalation`,
// @Description	system admin exempt). The removal now also revokes, in the same transaction, the
// @Description	member's browser sessions and API tokens in this tenant (never another tenant's);
// @Description	the audit event records how many of each.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			user_id		path	string	true	"User ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: can't remove your own account; permission_escalation: the member's role has permissions the caller lacks"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: would leave the tenant without an admin"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/users/{user_id} [delete]
func removeTenantUserHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		if ms := memberStoreOf(deps); ms != nil {
			removeTenantUserWithMembers(c, deps, ms, tenantID)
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
// @Failure		404	{object}	ErrorEnvelope	"not_found: no such token"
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
		if err := deps.Tokens.RevokeToken(ctx, tenantID, tokenID); errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "token not found")
			return
		} else if err != nil {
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
// @Description	Requires the `tokens:read` permission on `tenant_id`. Plaintext is never included; only the
// @Description	hash is ever stored, and it isn't returned either.
// @Tags			tokens
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			created_by	query	string	false	"Only tokens attributed to this user id"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]auth.Token,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: created_by is not a user id"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/tokens [get]
func listTokensHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := auth.TokenListFilter{Cursor: c.Query("cursor"), Limit: limit, CreatedBy: c.Query("created_by")}
		if filter.CreatedBy != "" && !validUUID(filter.CreatedBy) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "created_by must be a user id",
				FieldError{Field: "created_by", Message: "must be a user id"})
			return
		}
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
// action for a role change, offboarding or suspected compromise. Independent of revokeTokenHandler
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
// @Description	Requires the `usage:read` permission on `tenant_id`.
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
// @Description	Requires the `org_tenants:read` permission on `org_id`, held by the owner, auditor and viewer organization roles.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Param			cursor	query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit	query	int		false	"Page size (default 50, max 200)"
// @Param			include_deleted	query	bool	false	"Also list removed tenants, each carrying `deleted_at` (default false)"
// @Description	Each tenant carries `member_count` (distinct people with an account in it), `registry_count` (registries that are not removed) and `token_count` (tokens that are neither revoked nor expired), computed in one grouped query. `meta.total` is the number of tenants the request lists across all pages. Older servers omit the counts and `meta.total`.
// @Success		200	{object}	object{data=[]tenancy.OrgTenant,meta=orgTenantsMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants [get]
func listOrgTenantsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgTenantsRead) {
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		if store := orgTenantStoreOf(deps); store != nil {
			includeDeleted, _ := strconv.ParseBool(c.Query("include_deleted"))
			page, err := store.ListOrgTenants(c.Request.Context(), orgID, tenancy.OrgTenantListFilter{
				Cursor: c.Query("cursor"), Limit: limit, IncludeDeleted: includeDeleted,
			})
			if errors.Is(err, pagination.ErrInvalidCursor) {
				WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
				return
			}
			if err != nil {
				WriteInternalError(c, err, "list tenants")
				return
			}
			total := page.Total
			c.JSON(http.StatusOK, gin.H{
				"data": page.Records,
				"meta": orgTenantsMeta{NextCursor: page.NextCursor, HasMore: page.HasMore, Total: &total},
			})
			return
		}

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
// @Description	Requires the `org_tenants:write` permission on `org_id`, held by the owner organization role.
// @Description	Creating an organization itself isn't self-serve.
// @Description	`name` is required, trimmed, at most 80 characters. `slug` is optional: omitted, the server derives it from the name with a random suffix; given, it must be lowercase letters, digits and inner hyphens, at most 63 characters. A slug that a live tenant already uses is a 409 conflict with a details entry on `slug`.
// @Description	`grant_creator` optionally names a system role to add the caller with, in the same request. The caller may only grant a role whose permissions they hold (403 permission_escalation) and the grant counts against the seat limit (403 quota_exceeded); on any such failure no tenant is created. The response then carries `creator_role`; a server that does not know the field ignores it and omits `creator_role`.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string					true	"Organization ID"
// @Param			body	body	createTenantRequest	true	"Tenant name, optional slug, optional grant_creator"
// @Success		201	{object}	createdTenantResponse
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden, quota_exceeded (tenant or seat limit), or permission_escalation"
// @Failure		409	{object}	ErrorEnvelope	"conflict: slug already in use"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: name missing or too long, bad slug, or unknown grant_creator role"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants [post]
func createOrgTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgTenantsWrite) {
			return
		}

		var req createTenantRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		name, ok := validateTenantName(c, req.Name)
		if !ok {
			return
		}
		slug := strings.TrimSpace(req.Slug)
		switch {
		case slug == "":
			slug = tenancy.DeriveSlug(name)
		case !tenancy.ValidSlug(slug):
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "slug is invalid",
				FieldError{Field: "slug", Message: fmt.Sprintf("must be lowercase letters, digits and hyphens, start and end with a letter or digit, and be at most %d characters", tenancy.MaxSlugLen)})
			return
		}
		creatorRole, ok := validateCreatorGrant(c, deps, req.GrantCreator)
		if !ok {
			return
		}

		ctx := c.Request.Context()
		if !tenantLimitAllows(c, deps, orgID) {
			return
		}

		tenant, err := deps.Tenancy.CreateTenant(ctx, orgID, name, slug)
		if errors.Is(err, tenancy.ErrSlugTaken) {
			writeSlugTaken(c)
			return
		}
		if err != nil {
			WriteInternalError(c, err, "create tenant")
			return
		}

		if creatorRole != "" && !grantCreatorAccess(c, deps, orgID, tenant.ID, creatorRole) {
			// All or nothing: the tenant does not stay behind without its creator.
			if err := deps.Tenancy.DeleteTenant(ctx, tenant.ID); err != nil {
				slog.ErrorContext(ctx, "remove tenant after failed creator grant", "tenant_id", tenant.ID, "error", err)
			}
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

		seedDefaultRegistries(ctx, deps, tenant.ID)

		c.JSON(http.StatusCreated, createdTenantResponse{Tenant: tenant, CreatorRole: string(creatorRole)})
	}
}

// tenantLimitAllows reports whether orgID may have one more live tenant,
// writing the 403 quota_exceeded (or the 500) itself when not.
func tenantLimitAllows(c *gin.Context, deps Deps, orgID string) bool {
	ctx := c.Request.Context()
	organization, err := deps.Org.GetOrganization(ctx, orgID)
	if err != nil {
		WriteInternalError(c, err, "organization lookup")
		return false
	}
	limit := organization.MaxTenants
	if deps.Entitlement != nil {
		limits, err := deps.Entitlement.LimitsFor(ctx, orgID)
		if err != nil {
			WriteInternalError(c, err, "entitlement lookup")
			return false
		}
		if limits.MaxTenants > 0 {
			limit = limits.MaxTenants
		}
	}
	if limit > 0 {
		count, err := deps.Tenancy.CountTenantsForOrg(ctx, orgID)
		if err != nil {
			WriteInternalError(c, err, "tenant count")
			return false
		}
		if count >= limit {
			WriteError(c, http.StatusForbidden, CodeQuotaExceeded, fmt.Sprintf("organization has reached its tenant limit (%d)", limit))
			return false
		}
	}
	return true
}

// seedDefaultRegistries gives a new tenant its default mirror registries.
// Best-effort: a failure is logged rather than failing the tenant's creation,
// and the startup backfill retries it.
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
// @Description	Requires the `org_settings:read` permission on `org_id`, held by the owner, auditor and viewer organization roles.
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Success		200	{object}	map[string]interface{}
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/settings [get]
func getOrgSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgSettingsRead) {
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
// @Description	Requires the `org_settings:write` permission on `org_id`, held by the owner organization role.
// @Description	"delivery_mode" ("proxy" or "redirect") applies to every tenant's registries that set none of their
// @Description	own, over the tenant's value. Changes are audited with the keys set. This replaces the whole map:
// @Description	use PATCH to change some keys without touching the others.
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string				true	"Organization ID"
// @Param			body	body	settingsRequest	true	"Settings map"
// @Success		204	"no body"
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: an invalid setting value"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/settings [put]
func putOrgSettingsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgSettingsWrite) {
			return
		}

		var req settingsRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if !validateTokenLifetimeSetting(c, deps, "", req.Settings) || !validateDeliveryModeSetting(c, req.Settings) ||
			!validateAdvisorySeveritySetting(c, req.Settings) {
			return
		}
		if !validateMinAgeSettings(c, deps, "", req.Settings) || !validateSignatureSettings(c, deps, "", req.Settings) ||
			!validateWorkloadIdentityTTLSetting(c, req.Settings) ||
			!validateSessionLifetimeSettings(c, deps, req.Settings) ||
			!validateSettingsSchema(c, req.Settings) {
			return
		}
		ctx := c.Request.Context()
		if err := deps.Org.SetSettings(ctx, orgID, req.Settings); err != nil {
			WriteInternalError(c, err, "set organization settings")
			return
		}
		if deps.SettingsInvalidator != nil {
			deps.SettingsInvalidator.InvalidateAll()
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionOrganizationSettingsUpdate)
			event.Detail = settingsAuditDetail(req.Settings)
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
	// Edition is the build serving the API: "oss", "enterprise" (self-hosted
	// with the enterprise code) or "saas" (kurra's hosted service). It tells
	// a feature that is not licensed from one this edition cannot offer.
	Edition      string `json:"edition" enums:"oss,enterprise,saas"`
	MaxTenants   int    `json:"max_tenants"`
	MaxUpstreams int    `json:"max_upstreams"`
	// MaxMembers is the organization's effective seat limit: a license
	// limit when one is offered, else the organization's own setting. Unlike
	// the two limits above, 0 means unlimited. MemberCount is the seats in
	// use (distinct members across the organization's tenants plus live
	// invites). Both are absent on a server without member limits.
	MaxMembers  *int `json:"max_members,omitempty"`
	MemberCount *int `json:"member_count,omitempty"`
	planFeatures
} //@name Entitlements

// planFeatures are the feature flags of an organization's plan, all false
// on a deployment with no licensing configured.
type planFeatures struct {
	SSO                     bool `json:"sso"`
	AdvancedRBAC            bool `json:"advanced_rbac"`
	SBOM                    bool `json:"sbom"`
	ArtifactGovernance      bool `json:"artifact_governance"`
	CustomRoles             bool `json:"custom_roles"`
	TyposquatDetection      bool `json:"typosquat_detection"`
	AdvisoryBlock           bool `json:"advisory_block"`
	OSVProactiveSync        bool `json:"osv_proactive_sync"`
	PrivateRegistry         bool `json:"private_registry"`
	DistributedRuntime      bool `json:"distributed_runtime"`
	SLSAProvenance          bool `json:"slsa_provenance"`
	PrivateNetworkAllowlist bool `json:"private_network_allowlist"`
	AuditExport             bool `json:"audit_export"`
	WorkloadIdentity        bool `json:"workload_identity"`
	HostedRegistry          bool `json:"hosted_registry"`
	MinimumAge              bool `json:"minimum_age"`
	RegistrySignatures      bool `json:"registry_signatures"`
}

// loadPlanFeatures reads organizationID's feature flags; all false without
// an entitlement checker.
func loadPlanFeatures(ctx context.Context, checker entitlement.Checker, organizationID string) (planFeatures, error) {
	var f planFeatures
	if checker == nil {
		return f, nil
	}
	for _, flag := range []struct {
		feature entitlement.Feature
		dst     *bool
	}{
		{entitlement.FeatureSSO, &f.SSO},
		{entitlement.FeatureAdvancedRBAC, &f.AdvancedRBAC},
		{entitlement.FeatureSBOM, &f.SBOM},
		{entitlement.FeatureArtifactGovernance, &f.ArtifactGovernance},
		{entitlement.FeatureCustomRoles, &f.CustomRoles},
		{entitlement.FeatureTyposquatDetection, &f.TyposquatDetection},
		{entitlement.FeatureAdvisoryBlock, &f.AdvisoryBlock},
		{entitlement.FeatureOSVProactiveSync, &f.OSVProactiveSync},
		{entitlement.FeaturePrivateRegistry, &f.PrivateRegistry},
		{entitlement.FeatureDistributedRuntime, &f.DistributedRuntime},
		{entitlement.FeatureSLSAProvenance, &f.SLSAProvenance},
		{entitlement.FeaturePrivateNetworkAllowlist, &f.PrivateNetworkAllowlist},
		{entitlement.FeatureAuditExport, &f.AuditExport},
		{entitlement.FeatureWorkloadIdentity, &f.WorkloadIdentity},
		{entitlement.FeatureHostedRegistry, &f.HostedRegistry},
		{entitlement.FeatureMinimumAge, &f.MinimumAge},
		{entitlement.FeatureRegistrySignatures, &f.RegistrySignatures},
	} {
		on, err := checker.HasFeature(ctx, organizationID, flag.feature)
		if err != nil {
			return planFeatures{}, err
		}
		*flag.dst = on
	}
	return f, nil
}

// getEntitlementsHandler returns what organizationID is currently
// licensed for — what drives the web console's locked/upsell rendering
// on the Org RBAC, SSO, and package-detail/Governance panels.
//
// @Summary		Get an organization's entitlements
// @Description	Requires the `entitlements:read` permission on `org_id`, held by the owner, auditor and viewer organization roles.
// @Description	`max_members` is the effective member (seat) limit, 0 meaning unlimited, and `member_count` the seats in use
// @Description	(members plus live invites).
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Success		200	{object}	entitlementsResponse
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/entitlements [get]
func getEntitlementsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionEntitlementsRead) {
			return
		}

		ctx := c.Request.Context()
		resp := entitlementsResponse{Edition: deps.editionName()}
		if ms := memberStoreOf(deps); ms != nil {
			maxMembers, err := effectiveMaxMembers(ctx, deps, orgID)
			if err != nil {
				WriteInternalError(c, err, "member limit lookup")
				return
			}
			members, invites, err := ms.CountSeats(ctx, orgID)
			if err != nil {
				WriteInternalError(c, err, "seat count")
				return
			}
			used := members + invites
			resp.MaxMembers, resp.MemberCount = &maxMembers, &used
		}
		if deps.Entitlement != nil {
			limits, err := deps.Entitlement.LimitsFor(ctx, orgID)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.MaxTenants = limits.MaxTenants
			resp.MaxUpstreams = limits.MaxUpstreams
		}
		features, err := loadPlanFeatures(ctx, deps.Entitlement, orgID)
		if err != nil {
			WriteInternalError(c, err, "entitlement lookup")
			return
		}
		resp.planFeatures = features
		c.JSON(http.StatusOK, resp)
	}
}

// tenantEntitlementsResponse is the part of the organization's plan a
// tenant screen needs, without organization-wide limits or usage.
type tenantEntitlementsResponse struct {
	// MaxUpstreams is the plan's mirror limit per tenant, 0 meaning no
	// override (the tenant's own limit applies).
	MaxUpstreams int `json:"max_upstreams"`
	planFeatures
} //@name TenantEntitlements

// getTenantEntitlementsHandler returns the plan of tenant_id's organization
// as a tenant member sees it.
//
// @Summary		Get a tenant's view of its organization's plan
// @Description	Requires the `tenants:read` permission on `tenant_id`, held by every system role, so a tenant
// @Description	member without an organization role can still see what the plan locks. Returns the plan's
// @Description	feature flags (the same as GET /organizations/{org_id}/entitlements) and `max_upstreams` only.
// @Description	Seats (`max_members`, `member_count`) and `max_tenants` are organization concerns, returned
// @Description	only by the organization route to holders of an organization role.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	tenantEntitlementsResponse
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch, or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/entitlements [get]
func getTenantEntitlementsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ctx := c.Request.Context()
		tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "tenant lookup")
			return
		}
		orgID := tenant.OrganizationID

		var resp tenantEntitlementsResponse
		if deps.Entitlement != nil {
			limits, err := deps.Entitlement.LimitsFor(ctx, orgID)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
			resp.MaxUpstreams = limits.MaxUpstreams
		}
		features, err := loadPlanFeatures(ctx, deps.Entitlement, orgID)
		if err != nil {
			WriteInternalError(c, err, "entitlement lookup")
			return
		}
		resp.planFeatures = features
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
// @Description	Requires the `settings:read` permission on `tenant_id`. Returns the *effective* settings:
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
// @Description	Requires the `settings:write` permission on `tenant_id`. Sets the tenant's own settings, not the
// @Description	organization-merged view GET returns. "delivery_mode" ("proxy" or "redirect") is the delivery mode
// @Description	registries without one of their own inherit; an organization's value wins over the tenant's.
// @Description	Changes are audited with the keys set.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string				true	"Tenant ID"
// @Param			body		body	settingsRequest	true	"Settings map"
// @Success		204	"no body"
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: an invalid setting value"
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
		if !validateAdvisorySeveritySetting(c, req.Settings) || !validateSeverityFloors(c, deps, tenantID, req.Settings) {
			return
		}
		if !validateTokenLifetimeSetting(c, deps, tenantID, req.Settings) || !validateDeliveryModeSetting(c, req.Settings) {
			return
		}
		if !validateMinAgeSettings(c, deps, tenantID, req.Settings) || !validateSignatureSettings(c, deps, tenantID, req.Settings) ||
			!validateSessionLifetimeSettings(c, deps, req.Settings) ||
			!validateSettingsSchema(c, req.Settings) {
			return
		}
		ctx := c.Request.Context()
		if err := deps.Tenancy.SetTenantSettings(ctx, tenantID, req.Settings); err != nil {
			WriteInternalError(c, err, "set tenant settings")
			return
		}
		if deps.SettingsInvalidator != nil {
			deps.SettingsInvalidator.InvalidateTenant(tenantID)
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantSettingsUpdate)
			event.TenantID = tenantID
			event.Detail = settingsAuditDetail(req.Settings)
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}
