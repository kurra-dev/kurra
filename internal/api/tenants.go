package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// getTenantHandler returns tenant_id's own record — distinct from
// getTenantSettingsHandler, which only ever serialized effective
// settings.
//
// @Summary		Get a tenant
// @Description	Requires the `tenants:read` permission on `tenant_id`.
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
		c.JSON(http.StatusOK, tenant)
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
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	updateTenantRequest	true	"New name"
// @Success		200	{object}	tenancy.Tenant
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: name is required"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id} [put]
func updateTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}

		var req updateTenantRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.Name == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is required",
				FieldError{Field: "name", Message: "is required"})
			return
		}

		ctx := c.Request.Context()
		tenant, err := deps.Tenancy.UpdateTenant(ctx, tenantID, req.Name)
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
			event.Detail = fmt.Sprintf("renamed to %q", req.Name)
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusOK, tenant)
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
// @Failure		422	{object}	ErrorEnvelope	"validation_error: name is required"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants/{tenant_id} [put]
func updateOrgTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgTenantsWrite) {
			return
		}

		var req updateTenantRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.Name == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is required",
				FieldError{Field: "name", Message: "is required"})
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

		updated, err := deps.Tenancy.UpdateTenant(ctx, tenantID, req.Name)
		if err != nil {
			WriteInternalError(c, err, "update tenant")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantUpdate)
			event.Detail = fmt.Sprintf("renamed to %q", req.Name)
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusOK, updated)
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

		var req grantOrgTenantMemberRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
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

		var (
			user       tenancy.User
			membership tenancy.Membership
		)
		if ms := memberStoreOf(deps); ms != nil {
			user, membership, ok = grantOrgTenantMemberWithMembers(c, deps, ms, orgID, tenantID, req.Email, role)
			if !ok {
				return
			}
		} else {
			user, err = deps.Tenancy.GetUserByEmail(ctx, orgID, req.Email)
			if errors.Is(err, tenancy.ErrNotFound) {
				user, err = deps.Tenancy.CreateUser(ctx, orgID, req.Email)
			}
			if err != nil {
				WriteInternalError(c, err, "create user")
				return
			}

			membership, err = deps.Tenancy.AddMembership(ctx, user.ID, tenantID, role)
			if err != nil {
				WriteInternalError(c, err, "grant membership")
				return
			}
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantMemberGrant)
			event.Detail = fmt.Sprintf("granted %s role %q on tenant %q", req.Email, role, tenantID)
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusOK, gin.H{"user": user, "membership": membership})
	}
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
// @Tags			tenants
// @Produce		json
// @Security		BearerAuth
// @Param			org_id		path	string	true	"Organization ID"
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found: `tenant_id` not found, or belongs to a different organization"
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

		if err := deps.Tenancy.DeleteTenant(ctx, tenantID); err != nil {
			WriteInternalError(c, err, "delete tenant")
			return
		}

		if deps.Audit != nil {
			event := newAuditEvent(c, audit.ActionTenantDelete)
			event.Detail = "tenant_id=" + tenantID
			event.TenantID = tenantID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}
