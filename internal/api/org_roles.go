package api

import (
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// orgRoleDefinition is one built-in organization role and what it grants.
type orgRoleDefinition struct {
	Role        tenancy.OrgRole `json:"role"`
	Permissions []string        `json:"permissions"`
	// Licensed reports whether this organization may assign the role.
	Licensed bool `json:"licensed"`
} //@name OrgRoleDefinition

var orgRoleOrder = []tenancy.OrgRole{tenancy.OrgRoleOwner, tenancy.OrgRoleAuditor, tenancy.OrgRoleViewer}

// listOrgRolesHandler lists the built-in organization roles with their
// permissions and whether org_id may assign each.
//
// @Summary		List organization roles
// @Description	Requires the `organizations:read` permission on `org_id`, held by the owner, auditor and viewer organization roles.
// @Description	Organization roles are built in. `licensed` is false for a role that needs the advanced RBAC entitlement this organization lacks.
// @Tags			memberships
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Success		200	{object}	object{data=[]orgRoleDefinition}
// @Failure		403	{object}	ErrorEnvelope	"forbidden"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/roles [get]
func listOrgRolesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrganizationsRead) {
			return
		}
		advanced := false
		if deps.Entitlement != nil {
			var err error
			advanced, err = deps.Entitlement.HasFeature(c.Request.Context(), orgID, entitlement.FeatureAdvancedRBAC)
			if err != nil {
				WriteInternalError(c, err, "entitlement lookup")
				return
			}
		}
		out := make([]orgRoleDefinition, 0, len(orgRoleOrder))
		for _, role := range orgRoleOrder {
			perms := orgaccess.Permissions(role)
			keys := make([]string, 0, len(perms))
			for _, p := range perms {
				keys = append(keys, string(p))
			}
			slices.Sort(keys)
			out = append(out, orgRoleDefinition{
				Role:        role,
				Permissions: slices.Compact(keys),
				Licensed:    !orgaccess.Licensed(role) || advanced,
			})
		}
		c.JSON(http.StatusOK, gin.H{"data": out})
	}
}
