package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// listMyOrganizationsHandler returns every organization the calling
// principal belongs to — member-scoped, not a platform-wide listing (no
// such "list every org in the deployment" capability exists). Backs the
// web console's org/tenant switcher.
//
// @Summary		List my organizations
// @Description	Returns organizations the caller has a membership in, via any of their
// @Description	tenant memberships. No permission gate — available to any authenticated
// @Description	principal. An unattributed bearer token (e.g. the bootstrap admin token,
// @Description	which has no UserID) has no membership set to enumerate — it gets back
// @Description	just its own organization instead of an empty list.
// @Tags			admin
// @Security		BearerAuth
// @Success		200	{object}	map[string][]org.Organization
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/organizations [get]
func listMyOrganizationsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		principal := PrincipalFrom(c)

		if principal.UserID == "" {
			organization, err := deps.Org.GetOrganization(ctx, principal.OrganizationID)
			if err != nil {
				WriteInternalError(c, err, "organization lookup")
				return
			}
			c.JSON(http.StatusOK, gin.H{"data": []org.Organization{organization}})
			return
		}

		organizations, err := deps.Tenancy.ListOrganizationsForUser(ctx, principal.UserID)
		if err != nil {
			WriteInternalError(c, err, "list organizations")
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": organizations})
	}
}

// getOrganizationHandler returns org_id's own record — distinct from
// getOrgSettingsHandler, which only ever serialized .Settings.
//
// @Summary		Get an organization
// @Description	Requires RoleReadOnly on org_id.
// @Tags			admin
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Success		200	{object}	org.Organization
// @Failure		404	{object}	APIError	"not_found"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/organizations/{org_id} [get]
func getOrganizationHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleViewer) {
			return
		}

		organization, err := deps.Org.GetOrganization(c.Request.Context(), orgID)
		if errors.Is(err, org.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "organization not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "organization lookup")
			return
		}
		c.JSON(http.StatusOK, organization)
	}
}

type updateOrganizationRequest struct {
	Name string `json:"name"`
}

// updateOrganizationHandler renames org_id. Slug is immutable — not
// settable through this endpoint.
//
// @Summary		Rename an organization
// @Description	Requires RoleAdmin on org_id.
// @Tags			admin
// @Security		BearerAuth
// @Param			org_id	path	string						true	"Organization ID"
// @Param			body	body	updateOrganizationRequest	true	"New name"
// @Success		200	{object}	org.Organization
// @Failure		400	{object}	APIError	"bad_request: malformed body"
// @Failure		404	{object}	APIError	"not_found"
// @Failure		422	{object}	APIError	"validation_error: name is required"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/organizations/{org_id} [put]
func updateOrganizationHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleOwner) {
			return
		}

		var req updateOrganizationRequest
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
		organization, err := deps.Org.UpdateOrganization(ctx, orgID, req.Name)
		if errors.Is(err, org.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "organization not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "update organization")
			return
		}

		if deps.Audit != nil {
			deps.Audit.Record(ctx, audit.Event{
				Actor:  PrincipalFrom(c).UserID,
				Action: "organization.update",
				Detail: fmt.Sprintf("renamed to %q", req.Name),
			})
		}
		c.JSON(http.StatusOK, organization)
	}
}

// deleteOrganizationHandler soft-deletes org_id and, in the same
// transaction (see org.Store.DeleteOrganization), every tenant under
// it — non-destructive, reversible at the data layer even though no
// restore endpoint exists yet. A bearer token or session against the
// deleted organization's tenants stops authenticating on its very next
// use — see internal/auth/postgres and internal/session/postgres's
// deleted_at-filtered tenant joins.
//
// @Summary		Delete an organization
// @Description	Requires RoleAdmin on org_id. Soft-deletes org_id and every tenant under it.
// @Tags			admin
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Success		204	"no body"
// @Failure		404	{object}	APIError	"not_found"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/organizations/{org_id} [delete]
func deleteOrganizationHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleOwner) {
			return
		}

		ctx := c.Request.Context()
		err := deps.Org.DeleteOrganization(ctx, orgID)
		if errors.Is(err, org.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "organization not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "delete organization")
			return
		}

		if deps.Audit != nil {
			deps.Audit.Record(ctx, audit.Event{
				Actor:  PrincipalFrom(c).UserID,
				Action: "organization.delete",
			})
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}
