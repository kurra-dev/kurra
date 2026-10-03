package mavenhosted

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// RegisterRoutes registers the admin-API delete endpoint for a tenant's
// own deployed Maven artifacts. `mvn deploy`'s own wire protocol has no
// delete — real Maven repository managers only ever remove artifacts
// through their own admin UI/API — so this is a genuine /api/v1 admin
// route, not an ecosystem adapter route like HandlePut:
// DELETE /api/v1/tenants/{tenant_id}/maven-packages/{group_id}/{artifact_id}/{version}.
// It is not license-gated, so a lapsed organization can still remove what
// it deployed.
func RegisterRoutes(admin *gin.RouterGroup, store mavenpackage.Store) {
	pkgs := admin.Group("/tenants/:tenant_id/maven-packages")
	pkgs.DELETE("/:group_id/:artifact_id/:version",
		api.RequireAdminPermission(rbac.PermissionMavenPublish),
		deleteVersionHandler(store))
}

// @Summary		Delete a tenant's own deployed Maven artifact version
// @Description	Requires the `admin` role on `tenant_id`. mvn deploy's own protocol has no
// @Description	delete operation, so this is the only way to remove a published version.
// @Description	Not license-gated, so a lapsed organization can still remove what it deployed.
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			group_id	path	string	true	"Maven groupId"
// @Param			artifact_id	path	string	true	"Maven artifactId"
// @Param			version		path	string	true	"Version to delete"
// @Success		204	"no body"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/maven-packages/{group_id}/{artifact_id}/{version} [delete]
func deleteVersionHandler(store mavenpackage.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		err := store.DeleteVersion(c.Request.Context(), tenantID, c.Param("group_id"), c.Param("artifact_id"), c.Param("version"))
		if errors.Is(err, mavenpackage.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such deployed version")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "delete maven version")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}
