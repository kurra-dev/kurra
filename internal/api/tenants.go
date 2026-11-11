package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/tenantpurge"
)

// getTenantHandler returns tenant_id's own record — distinct from
// getTenantSettingsHandler, which only ever serialized effective
// settings.
//
// @Summary		Get a tenant
// @Description	Requires the `tenants:read` permission on `tenant_id`.
// @Description	`settings` is included only for a caller holding `settings:read`.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	tenancy.Tenant
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id} [get]
func getTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		tenant, err := deps.Tenancy.GetTenant(c.Request.Context(), tenantID)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "tenant lookup")
			return
		}
		c.JSON(http.StatusOK, tenantFor(PrincipalFrom(c), tenant))
	}
}

type updateTenantRequest struct {
	Name string `json:"name"`
} //@name UpdateTenantRequest

// updateTenantHandler renames tenant_id. Slug is immutable — not
// settable through this endpoint.
//
// @Summary		Rename a tenant
// @Description	Requires the `admin` role.
// @Description	`settings` is included only for a caller holding `settings:read`.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	updateTenantRequest	true	"New name"
// @Success		200	{object}	tenancy.Tenant
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: name is required, or longer than 80 characters once trimmed"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id} [put]
func updateTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req updateTenantRequest
		if !BindJSON(c, &req) {
			return
		}
		name, ok := validateTenantName(c, req.Name)
		if !ok {
			return
		}

		ctx := c.Request.Context()
		previous, err := deps.Tenancy.GetTenant(ctx, tenantID)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "tenant lookup")
			return
		}
		tenant, err := deps.Tenancy.UpdateTenant(ctx, tenantID, name)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "update tenant")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantUpdate)
			recordTenantRename(&event, previous, tenant)
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusOK, tenantFor(PrincipalFrom(c), tenant))
	}
}

// updateOrgTenantHandler renames tenant_id, org-scoped rather than the
// self-service updateTenantHandler above (SameAdminTenant there requires
// the caller's own current tenant — an org owner managing tenants other
// than their own current one needs this instead). Same org-membership
// existence check as deleteOrgTenantHandler below: a tenant_id belonging
// to a different org_id 404s, never 403.
//
// @Summary		Rename a tenant within an organization
// @Description	Requires the `org_tenants:write` permission on `org_id`, held by the owner organization role.
// @Description	`settings` is included only for a caller holding `org_settings:read`.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			org_id		path	string					true	"Organization ID"
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	updateTenantRequest	true	"New name"
// @Success		200	{object}	tenancy.Tenant
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found: `tenant_id` not found, or belongs to a different organization"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: name is required, or longer than 80 characters once trimmed"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants/{tenant_id} [put]
func updateOrgTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgTenantsWrite) {
			return
		}

		var req updateTenantRequest
		if !BindJSON(c, &req) {
			return
		}
		name, ok := validateTenantName(c, req.Name)
		if !ok {
			return
		}

		ctx := c.Request.Context()
		tenantID := c.Param("tenant_id")
		tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "tenant lookup")
			return
		}
		if tenant.OrganizationID != orgID {
			// Cross-org existence must not leak — see contributing/api.md.
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}

		updated, err := deps.Tenancy.UpdateTenant(ctx, tenantID, name)
		if err != nil {
			WriteInternalError(c, err, "update tenant")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantUpdate)
			recordTenantRename(&event, tenant, updated)
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusOK, orgTenantFor(PrincipalFrom(c), updated))
	}
}

// listOrgMembersHandler returns every distinct person (by email) with a
// User row in any of org_id's live tenants, each carrying the (tenant,
// role) pairs they already hold — backs the web console's "add an
// existing org member to this tenant" picker on the tenant-creation
// flow (see tenancy.Store.ListOrgMembers's doc for why this can't just
// be the tenant-scoped Users list). Read-only: org_tenants:read, same as
// listOrgTenantsHandler.
//
// @Summary		List an organization's members
// @Description	Requires the `org_tenants:read` permission on `org_id`, held by the owner, auditor and viewer organization roles.
// @Description	One entry per distinct email across every tenant in the organization, each carrying the tenants/roles they already hold.
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Success		200	{object}	object{data=[]tenancy.OrgMember}
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/members [get]
func listOrgMembersHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgTenantsRead) {
			return
		}

		members, err := deps.Tenancy.ListOrgMembers(c.Request.Context(), orgID)
		if err != nil {
			WriteInternalError(c, err, "list org members")
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": members})
	}
}

type grantOrgTenantMemberRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
} //@name GrantTenantAccessRequest

// grantOrgTenantMemberHandler gives an existing org member (identified
// by email — the same key GetUserByEmail/ListSwitchableTenants already
// use to recognize "this is the same person" across a tenant boundary)
// access to tenant_id at role. Org-scoped rather than reusing the
// tenant-self-service POST/PUT .../users pair: SameAdminTenant on those
// requires the caller's OWN current session tenant to equal tenant_id,
// which nobody can satisfy for a brand-new tenant right after creating
// it (see createOrgTenantHandler's doc — "every new tenant starts
// empty," no admin token scoped to it exists yet). This is the
// org-level escape hatch, gated on org_tenants:write like
// create/update/deleteOrgTenantHandler.
//
// Upserts rather than requiring email be brand new to tenant_id — a
// role change for someone who already has access here is a legitimate,
// expected call, not an error, same posture Tenancy.AddMembership
// itself already takes.
//
// @Summary		Grant an org member access to a tenant
// @Description	Requires the `org_tenants:write` permission on `org_id`, held by the owner organization role.
// @Description	Creates an account for email within the organization if one doesn't already exist, then grants
// @Description	them role access to `tenant_id`, or updates their existing access, if they already have some.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			org_id		path	string							true	"Organization ID"
// @Param			tenant_id	path	string							true	"Tenant ID"
// @Param			body		body	grantOrgTenantMemberRequest	true	"Email + role"
// @Success		200	{object}	tenancy.Membership
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found: `tenant_id` not found, or belongs to a different organization"
// @Failure		409	{object}	ErrorEnvelope	"conflict: single sign-on's rules decide tenant access; add a sign-in rule instead"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: missing email, or bad role"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants/{tenant_id}/members [post]
func grantOrgTenantMemberHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgTenantsWrite) {
			return
		}

		ctx := c.Request.Context()
		tenantID := c.Param("tenant_id")
		tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "tenant lookup")
			return
		}
		if tenant.OrganizationID != orgID {
			// Cross-org existence must not leak — see contributing/api.md.
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if refuseGrantWhileSSODecides(c, deps, orgID) {
			return
		}

		var req grantOrgTenantMemberRequest
		if !BindJSON(c, &req) {
			return
		}
		if req.Email == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "email is required",
				FieldError{Field: "email", Message: "is required"})
			return
		}
		role, ok := ValidateRoleName(ctx, deps.RBAC, tenantID, req.Role)
		if !ok {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, RoleValidationMessage,
				FieldError{Field: "role", Message: RoleValidationFieldMessage})
			return
		}

		user, membership, ok := grantTenantAccess(c, deps, orgID, tenantID, req.Email, role)
		if !ok {
			return
		}
		auditTenantGrant(c, deps, req.Email, role, tenantID)
		c.JSON(http.StatusOK, gin.H{"user": user, "membership": membership})
	}
}

// grantTenantAccess gives email role access to tenantID through the
// MemberStore (seat limit, escalation rule). A store without one is a 500
// and nothing is written. It writes the error response and returns false on
// failure.
func grantTenantAccess(c *gin.Context, deps Deps, orgID, tenantID, email string, role tenancy.Role) (tenancy.User, tenancy.Membership, bool) {
	ms, ok := requireMemberStore(c, deps)
	if !ok {
		return tenancy.User{}, tenancy.Membership{}, false
	}
	return grantOrgTenantMemberWithMembers(c, deps, ms, orgID, tenantID, email, role)
}

// recordTenantRename puts a tenant rename's identity and name change in
// event's Metadata.
func recordTenantRename(event *audit.Event, before, after tenancy.Tenant) {
	event.Metadata["tenant_id"] = before.ID
	event.Metadata["slug"] = before.Slug
	ch := audit.Changes{}
	ch.Set("name", before.Name, after.Name)
	event.Metadata = ch.Apply(event.Metadata)
}

func auditTenantGrant(c *gin.Context, deps Deps, email string, role tenancy.Role, tenantID string) {
	if deps.Audit == nil {
		return
	}
	event := newAuditEvent(c, audit.ActionTenantMemberGrant)
	event.Metadata["email"] = email
	event.Metadata["role"] = string(role)
	event.Metadata["tenant_id"] = tenantID
	event.TenantID = tenantID
	if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
	}
}

// validateTenantName trims name and enforces the required/length rules,
// writing the 422 itself.
func validateTenantName(c *gin.Context, name string) (string, bool) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is required",
			FieldError{Field: "name", Message: "is required"})
		return "", false
	case utf8.RuneCountInString(name) > tenancy.MaxTenantNameLen:
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is too long",
			FieldError{Field: "name", Message: fmt.Sprintf("must be at most %d characters", tenancy.MaxTenantNameLen)})
		return "", false
	}
	return name, true
}

// writeSlugTaken answers a create whose slug is in use. A removed tenant of
// the organization that holds the slug is named, with its id, so the caller
// knows it can be restored or purged.
func writeSlugTaken(c *gin.Context, deps Deps, orgID, slug string) {
	message := "is already used by another tenant"
	if store := orgTenantStoreOf(deps); store != nil {
		if held, err := store.GetDeletedTenantBySlug(c.Request.Context(), orgID, slug); err == nil {
			message = fmt.Sprintf("is held by the deleted tenant %s (%s); restore that tenant, or purge it to free the slug", held.ID, held.Name)
		}
	}
	WriteError(c, http.StatusConflict, CodeConflict, "slug is already in use",
		FieldError{Field: "slug", Message: message})
}

// discardNewTenant deletes a tenant created a moment ago outright, so it does
// not stay behind removed and holding its slug. A store without the
// extension can only remove it.
func discardNewTenant(ctx context.Context, deps Deps, orgID, tenantID string) error {
	if store := orgTenantStoreOf(deps); store != nil {
		return store.DiscardTenant(ctx, orgID, tenantID)
	}
	return deps.Tenancy.DeleteTenant(ctx, tenantID)
}

// invalidateTenantRegistries drops the registry resolver's cached lookups of
// the tenant, so a removal, restore or purge applies at once.
func invalidateTenantRegistries(deps Deps, tenantID string) {
	if deps.RegistryResolver != nil {
		deps.RegistryResolver.InvalidateTenant(tenantID)
	}
}

func orgTenantStoreOf(deps Deps) tenancy.OrgTenantStore {
	s, _ := deps.Tenancy.(tenancy.OrgTenantStore)
	return s
}

// validateCreatorGrant checks a grant_creator role before anything is
// written: the caller must be a person and the role a system role (a new
// tenant has no custom roles yet). The caller holds org_tenants:write, the
// organization owner's authority over every tenant's access, so any system
// role may be granted. An empty role is valid and means no grant. With
// single sign-on deciding tenant access, any grant is refused (409). It writes
// the error response and returns false on failure.
func validateCreatorGrant(c *gin.Context, deps Deps, roleName string) (tenancy.Role, bool) {
	roleName = strings.TrimSpace(roleName)
	if roleName == "" {
		return "", true
	}
	if refuseGrantWhileSSODecides(c, deps, c.Param("org_id")) {
		return "", false
	}
	invalid := func(msg string) (tenancy.Role, bool) {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "grant_creator is invalid",
			FieldError{Field: "grant_creator", Message: msg})
		return "", false
	}
	if PrincipalFrom(c).UserID == "" {
		return invalid("the caller has no user account to add")
	}
	if deps.RBAC == nil {
		return invalid(RoleValidationFieldMessage)
	}
	_, err := deps.RBAC.GetSystemRoleByName(c.Request.Context(), roleName)
	if errors.Is(err, rbac.ErrNotFound) {
		return invalid(RoleValidationFieldMessage)
	}
	if err != nil {
		WriteInternalError(c, err, "resolve role")
		return "", false
	}
	return tenancy.Role(roleName), true
}

// grantCreatorAccess adds the calling person to tenantID with role. It
// writes the error response and returns false on failure.
func grantCreatorAccess(c *gin.Context, deps Deps, orgID, tenantID string, role tenancy.Role) bool {
	user, err := deps.Tenancy.GetUser(c.Request.Context(), PrincipalFrom(c).UserID)
	if err != nil {
		WriteInternalError(c, err, "creator lookup")
		return false
	}
	if _, _, ok := grantTenantAccess(c, deps, orgID, tenantID, user.Email, role); !ok {
		return false
	}
	auditTenantGrant(c, deps, user.Email, role, tenantID)
	return true
}

// deleteOrgTenantHandler soft-deletes tenant_id, org-scoped rather than
// tenant-self-service — deleting a tenant is an organization-level
// lifecycle/quota decision, the same reasoning that already puts tenant
// *creation* (createOrgTenantHandler) at this scope rather than letting
// a tenant delete itself out from under its organization's bookkeeping.
// A bearer token or session against tenant_id stops authenticating on
// its very next use — see internal/auth/postgres and
// internal/session/postgres's deleted_at-filtered tenant joins.
//
// @Summary		Delete a tenant
// @Description	Requires the `org_tenants:write` permission on `org_id`, held by the owner organization role.
// @Description	A soft delete: the tenant's rows are kept and it can be restored with `POST .../tenants/{tenant_id}/restore`, however long ago it was deleted. Tokens and sessions of the tenant stop authenticating at once, and its mirrors and hosted registries answer 404.
// @Description	The tenant keeps its slug while it is deleted: creating a tenant with that slug is a 409. `POST .../tenants/{tenant_id}/purge` removes a deleted tenant for good and frees the slug.
// @Description	A caller cannot delete the tenant it is currently working in: a session signed in to it, or a token minted in it, gets 409 conflict (details name `tenant_id`) and must switch to another tenant first. A principal without a tenant binding is not restricted.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			org_id		path	string	true	"Organization ID"
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found: `tenant_id` not found, or belongs to a different organization"
// @Failure		409	{object}	ErrorEnvelope	"conflict: `tenant_id` is the caller's current tenant"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants/{tenant_id} [delete]
func deleteOrgTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgTenantsWrite) {
			return
		}

		ctx := c.Request.Context()
		tenantID := c.Param("tenant_id")
		tenant, err := deps.Tenancy.GetTenant(ctx, tenantID)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "tenant lookup")
			return
		}
		if tenant.OrganizationID != orgID {
			// Cross-org existence must not leak — see contributing/api.md.
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}

		// A principal bound to this tenant (a session in it, or a token
		// minted in it) would lock itself out. An organization-level
		// principal with no tenant binding may delete any tenant.
		if current := PrincipalFrom(c).TenantID; current != "" && current == tenantID {
			WriteError(c, http.StatusConflict, CodeConflict,
				"you are working in this tenant; switch to another tenant before deleting it",
				FieldError{Field: "tenant_id", Message: "is your current tenant (" + tenant.Name + ")"})
			return
		}

		if err := deps.Tenancy.DeleteTenant(ctx, tenantID); err != nil {
			WriteInternalError(c, err, "delete tenant")
			return
		}
		invalidateTenantRegistries(deps, tenantID)

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantDelete)
			event.Metadata["tenant_id"] = tenantID
			event.Metadata["name"] = tenant.Name
			event.Metadata["slug"] = tenant.Slug
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

type restoreTenantRequest struct {
	// GrantCreator optionally adds the caller to the restored tenant with
	// this system role, under the same rules as on create.
	GrantCreator string `json:"grant_creator,omitempty"`
} //@name RestoreTenantRequest

// restoreOrgTenantHandler brings a soft-deleted tenant back. Deleting a
// tenant keeps every row; it only hides them behind the tenant boundary,
// so the tenant, its registries, artifacts and settings come back as they
// were. Access does not: tokens and sessions are revoked and memberships
// and pending invites are removed in the same transaction, because
// restoring them would revive credentials nobody has reviewed since the
// deletion.
//
// @Summary		Restore a deleted tenant
// @Description	Requires the `org_tenants:write` permission on `org_id`, held by the owner organization role.
// @Description	Brings a soft-deleted tenant back with its registries, artifacts and settings. Deleted tenants are kept until they are purged, however long that is, and a deleted tenant keeps its slug, so a restore never fails on it.
// @Description	Access is not restored: every token and session of the tenant is revoked and every membership and pending invite removed, so access must be granted again (optionally to the caller with `grant_creator`, which follows the create rules; on failure the tenant stays deleted).
// @Description	The tenant's `settings` are included only for a caller holding `org_settings:read`.
// @Description	Restoring counts against the organization's tenant limit (403 quota_exceeded). 404 for a tenant that does not exist, belongs to another organization or is not deleted; 409 conflict when a purge of the tenant has started: it can no longer be restored, repeat the purge to finish it.
// @Tags			tenants
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			org_id		path	string					false	"Organization ID"
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	restoreTenantRequest	false	"Optional grant_creator"
// @Success		200	{object}	createdTenantResponse
// @Failure		403	{object}	ErrorEnvelope	"forbidden, or quota_exceeded"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: a purge of the tenant has started, or grant_creator while single sign-on's rules decide tenant access"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: unknown grant_creator role"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		503	{object}	ErrorEnvelope	"internal_error: other tenant changes in the organization held it too long; retry after the Retry-After delay"
// @Router			/api/v1/organizations/{org_id}/tenants/{tenant_id}/restore [post]
func restoreOrgTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgTenantsWrite) {
			return
		}

		ctx := c.Request.Context()
		tenantID := c.Param("tenant_id")
		store := orgTenantStoreOf(deps)
		if store == nil {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if _, err := store.GetDeletedTenant(ctx, orgID, tenantID); errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		} else if err != nil {
			WriteInternalError(c, err, "deleted tenant lookup")
			return
		}

		var req restoreTenantRequest
		if c.Request.ContentLength != 0 {
			if err := BindJSONErr(c, &req); err != nil && !errors.Is(err, io.EOF) {
				if errors.Is(err, ErrBodyTooLarge) {
					WriteError(c, http.StatusRequestEntityTooLarge, CodeBadRequest, ErrBodyTooLarge.Error())
					return
				}
				WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
				return
			}
		}
		creatorRole, ok := validateCreatorGrant(c, deps, req.GrantCreator)
		if !ok {
			return
		}
		limits, err := effectiveTenantLimits(ctx, deps, orgID)
		if err != nil {
			WriteInternalError(c, err, "tenant limit")
			return
		}

		// RestoreTenant revokes the sessions in the database; ones held
		// elsewhere are ended by user once the tenant is back.
		var members []string
		if deps.Sessions != nil && !session.InTable(deps.Sessions) {
			var err error
			if members, err = store.DeletedTenantMemberIDs(ctx, orgID, tenantID); err != nil {
				WriteInternalError(c, err, "deleted tenant members")
				return
			}
		}
		tenant, err := store.RestoreTenantWithinLimit(ctx, orgID, tenantID, limits)
		switch {
		case WriteLimitError(c, err):
			return
		case errors.Is(err, tenancy.ErrNotFound):
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		case errors.Is(err, tenancy.ErrPurging):
			WriteError(c, http.StatusConflict, CodeConflict, "tenant is being purged and can no longer be restored; purge it again to finish")
			return
		case err != nil:
			WriteInternalError(c, err, "restore tenant")
			return
		}
		for _, userID := range members {
			if err := deps.Sessions.RevokeAllForUserInTenant(ctx, userID, tenantID); err != nil {
				WriteInternalError(c, err, "revoke restored tenant's sessions")
				return
			}
		}

		// Clean up grants an edition keeps outside core (enterprise trust
		// policies, SSO mappings). The in-transaction revokes above are the
		// control; this is cleanup, so a failure is logged, not fatal.
		for _, hook := range deps.TenantRestoreHooks {
			if err := hook(ctx, orgID, tenantID); err != nil {
				slog.ErrorContext(ctx, "tenant restore cleanup hook failed", "tenant_id", tenantID, "org_id", orgID, "error", err)
			}
		}

		if creatorRole != "" && !grantCreatorAccess(c, deps, orgID, tenantID, creatorRole) {
			if err := deps.Tenancy.DeleteTenant(ctx, tenantID); err != nil {
				slog.ErrorContext(ctx, "remove tenant after failed creator grant", "tenant_id", tenantID, "error", err)
			}
			return
		}
		invalidateTenantRegistries(deps, tenantID)

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantRestore)
			event.Metadata["tenant_id"] = tenantID
			event.Metadata["name"] = tenant.Name
			event.Metadata["slug"] = tenant.Slug
			if creatorRole != "" {
				event.Metadata["creator_role"] = string(creatorRole)
			}
			event.TenantID = tenantID
			event.OrganizationID = orgID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusOK, createdTenantResponse{Tenant: orgTenantFor(PrincipalFrom(c), tenant), CreatorRole: string(creatorRole)})
	}
}

type purgeTenantResponse struct {
	// PurgeStartedAt is when the purge was first requested.
	PurgeStartedAt time.Time `json:"purge_started_at"`
} //@name PurgeTenantResponse

// purgeOrgTenantHandler starts the permanent deletion of a soft-deleted
// tenant, which is the only way to free its slug. A soft delete is the
// safeguard against deleting by mistake and has no time limit, so a purge is
// always the second, deliberate step and never happens on its own. The
// request only marks the tenant; a background job deletes the stored objects
// and the tenant, because a large tenant takes longer than a connection stays
// open.
//
// @Summary		Purge a deleted tenant
// @Description	Requires the `org_tenants:write` permission on `org_id`, held by the owner organization role.
// @Description	Irreversible. Starts the permanent deletion of a soft-deleted tenant: every object its registries hold in storage, then the tenant and everything that belongs to it (registries, artifacts, credentials, tokens, members, settings). Frees the tenant's slug. Audit events are kept. The tenant's own storage bucket is not touched, only the objects kurra put there.
// @Description	The work happens in the background and answers 202 at once with `purge_started_at`. From that moment the tenant cannot be restored. Poll `GET .../tenants?include_deleted=true`: the tenant carries `purge_started_at` while the purge runs and is gone from the list when it has finished. A background job resumes a purge that failed or was interrupted; asking again is harmless and returns the first `purge_started_at`.
// @Description	The tenant must be deleted first: a live tenant is a 409. Fails with 501 when the tenant's storage backend cannot delete by prefix, before anything changes.
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			org_id		path	string	true	"Organization ID"
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		202	{object}	purgeTenantResponse
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found: `tenant_id` not found, or belongs to a different organization"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the tenant is not deleted"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		501	{object}	ErrorEnvelope	"not_implemented: storage cannot delete by prefix"
// @Router			/api/v1/organizations/{org_id}/tenants/{tenant_id}/purge [post]
func purgeOrgTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgTenantsWrite) {
			return
		}

		ctx := c.Request.Context()
		tenantID := c.Param("tenant_id")
		store := orgTenantStoreOf(deps)
		if store == nil {
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}

		tenant, err := store.GetDeletedTenant(ctx, orgID, tenantID)
		if errors.Is(err, tenancy.ErrNotFound) {
			if live, liveErr := deps.Tenancy.GetTenant(ctx, tenantID); liveErr == nil && live.OrganizationID == orgID {
				WriteError(c, http.StatusConflict, CodeConflict, "tenant is not deleted; delete it before purging it")
				return
			}
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "deleted tenant lookup")
			return
		}

		purger := tenantpurge.Purger{
			Store:      store,
			Content:    tenantpurge.ContentFrom(deps.RegistryContent, cache.ErrBucketNotConfigured),
			Invalidate: func(id string) { invalidateTenantRegistries(deps, id) },
		}
		started, err := purger.Begin(ctx, tenant)
		switch {
		case errors.Is(err, registries.ErrContentUnsupported):
			WriteError(c, http.StatusNotImplemented, CodeNotImplemented, "this deployment's storage cannot delete a tenant's content by prefix")
			return
		case errors.Is(err, tenancy.ErrNotFound):
			WriteError(c, http.StatusNotFound, CodeNotFound, "tenant not found")
			return
		case err != nil:
			WriteInternalError(c, err, "purge tenant")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantPurge)
			event.Metadata["tenant_id"] = tenantID
			event.Metadata["name"] = tenant.Name
			event.Metadata["slug"] = tenant.Slug
			event.TenantID = tenantID
			event.OrganizationID = orgID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		// Start the job now rather than at its next scheduled run. If this
		// fails the scheduled run still finishes the purge.
		if deps.TenantPurgeStart != nil {
			if err := deps.TenantPurgeStart(ctx); err != nil {
				slog.WarnContext(ctx, "tenant purge job not started; the scheduled run will pick it up", "tenant_id", tenantID, "err", err)
			}
		}
		c.JSON(http.StatusAccepted, purgeTenantResponse{PurgeStartedAt: started})
	}
}
