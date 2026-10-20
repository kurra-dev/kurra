package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// listMyOrganizationsHandler returns every organization the calling
// principal belongs to — member-scoped, not a platform-wide listing (no
// such "list every org in the deployment" capability exists). Backs the
// web console's org/tenant switcher.
//
// @Summary		List my organizations
// @Description	Returns every organization the caller belongs to, via any of their tenant
// @Description	memberships. Available to any authenticated caller, no specific permission
// @Description	required. An API token that isn't tied to a specific user account (for
// @Description	example, the initial bootstrap admin token) has no memberships to
// @Description	enumerate, so this returns just its own organization instead of an empty list.
// @Description	Organization `settings` are never included: read them with `org_settings:read`.
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			cursor	query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit	query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]org.Organization,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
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
			c.JSON(http.StatusOK, gin.H{"data": []org.Organization{organizationWithoutSettings(organization)}, "meta": paginationMeta{}})
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := tenancy.OrganizationListFilter{Cursor: c.Query("cursor"), Limit: limit}
		page, err := deps.Tenancy.ListOrganizationsForUser(ctx, principal.UserID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list organizations")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"data": organizationsWithoutSettings(page.Records),
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// getOrganizationHandler returns org_id's own record — distinct from
// getOrgSettingsHandler, which only ever serialized .Settings.
//
// @Summary		Get an organization
// @Description	Requires the `organizations:read` permission on `org_id`, held by the owner, auditor and viewer organization roles.
// @Description	`settings` is included only for a caller holding `org_settings:read`.
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Success		200	{object}	org.Organization
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id} [get]
func getOrganizationHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrganizationsRead) {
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
		c.JSON(http.StatusOK, organizationFor(PrincipalFrom(c), organization))
	}
}

// maxOrganizationNameLen is the longest organization name, in characters.
const maxOrganizationNameLen = 80

type updateOrganizationRequest struct {
	Name string `json:"name"`
} //@name UpdateOrganizationRequest

// updateOrganizationHandler renames org_id.
//
// @Summary		Rename an organization
// @Description	Requires the `organizations:write` permission on `org_id`, held by the owner organization role.
// @Description	The name is trimmed and must be 1 to 80 characters. The change is audited with the old and new name.
// @Description	`settings` is included only for a caller holding `org_settings:read`.
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string						true	"Organization ID"
// @Param			body	body	updateOrganizationRequest	true	"New name"
// @Success		200	{object}	org.Organization
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: name is required, or longer than 80 characters once trimmed"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id} [put]
func updateOrganizationHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrganizationsWrite) {
			return
		}

		var req updateOrganizationRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		req.Name = strings.TrimSpace(req.Name)
		switch {
		case req.Name == "":
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name is required",
				FieldError{Field: "name", Message: "is required"})
			return
		case utf8.RuneCountInString(req.Name) > maxOrganizationNameLen:
			message := fmt.Sprintf("must be at most %d characters", maxOrganizationNameLen)
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "name "+message,
				FieldError{Field: "name", Message: message})
			return
		}

		ctx := c.Request.Context()
		oldName := ""
		if before, err := deps.Org.GetOrganization(ctx, orgID); err == nil {
			oldName = before.Name
		}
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
			event := newAuditEvent(c, audit.ActionOrganizationUpdate)
			event.TenantID = "" // org-scoped, not tenant-scoped
			event.Detail = fmt.Sprintf("renamed from %q to %q", oldName, organization.Name)
			event.OrganizationID = orgID
			if err := deps.Audit.Record(ctx, event); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		c.JSON(http.StatusOK, organizationFor(PrincipalFrom(c), organization))
	}
}
