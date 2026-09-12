package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// getTenantHandler returns tenant_id's own record — distinct from
// getTenantSettingsHandler, which only ever serialized effective
// settings.
//
// @Summary		Get a tenant
// @Description	Requires RoleReadOnly.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	tenancy.Tenant
// @Failure		404	{object}	APIError	"not_found"
// @Failure		500	{object}	APIError	"internal_error"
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
}

// updateTenantHandler renames tenant_id. Slug is immutable — not
// settable through this endpoint.
//
// @Summary		Rename a tenant
// @Description	Requires RoleAdmin.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	updateTenantRequest	true	"New name"
// @Success		200	{object}	tenancy.Tenant
// @Failure		400	{object}	APIError	"bad_request: malformed body"
// @Failure		404	{object}	APIError	"not_found"
// @Failure		422	{object}	APIError	"validation_error: name is required"
// @Failure		500	{object}	APIError	"internal_error"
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
			deps.Audit.Record(ctx, audit.Event{
				Actor:  PrincipalFrom(c).UserID,
				Action: "tenant.update",
				Detail: fmt.Sprintf("renamed to %q", req.Name),
			})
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
// @Description	Requires RoleAdmin on org_id.
// @Tags			admin
// @Security		BearerAuth
// @Param			org_id		path	string					true	"Organization ID"
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	updateTenantRequest	true	"New name"
// @Success		200	{object}	tenancy.Tenant
// @Failure		400	{object}	APIError	"bad_request: malformed body"
// @Failure		404	{object}	APIError	"not_found: tenant_id not found, or belongs to a different organization"
// @Failure		422	{object}	APIError	"validation_error: name is required"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants/{tenant_id} [put]
func updateOrgTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleOwner) {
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
			deps.Audit.Record(ctx, audit.Event{
				Actor:  PrincipalFrom(c).UserID,
				Action: "tenant.update",
				Detail: fmt.Sprintf("renamed to %q", req.Name),
			})
		}
		c.JSON(http.StatusOK, updated)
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
// @Description	Requires RoleAdmin on org_id.
// @Tags			admin
// @Security		BearerAuth
// @Param			org_id		path	string	true	"Organization ID"
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		204	"no body"
// @Failure		404	{object}	APIError	"not_found: tenant_id not found, or belongs to a different organization"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/organizations/{org_id}/tenants/{tenant_id} [delete]
func deleteOrgTenantHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleOwner) {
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
			deps.Audit.Record(ctx, audit.Event{
				Actor:  PrincipalFrom(c).UserID,
				Action: "tenant.delete",
				Detail: "tenant_id=" + tenantID,
			})
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}
