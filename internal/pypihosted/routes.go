package pypihosted

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// RegisterRoutes registers the admin-API delete endpoint for a tenant's
// own uploaded PyPI releases. `twine upload`'s own wire protocol has no
// delete — real PyPI/Warehouse only ever allows removal through its web
// UI, never through the upload API itself — so this is a genuine
// /api/v1 admin route, not an ecosystem adapter route:
// DELETE /api/v1/tenants/{tenant_id}/pypi-packages/{name}/{version},
// name given as originally uploaded (PEP 503-normalized before the
// lookup, same as every read path here). Removal is never license-gated,
// so a lapsed organization can still remove what it uploaded.
func RegisterRoutes(admin *gin.RouterGroup, store pypipackage.Store) {
	pkgs := admin.Group("/tenants/:tenant_id/pypi-packages")
	pkgs.DELETE("/:name/:version",
		api.RequireAdminPermission(rbac.PermissionPyPIPublish),
		deleteReleaseHandler(store))
}

// @Summary		Delete a tenant's own uploaded PyPI release
// @Description	Requires the `admin` role on `tenant_id`. twine upload's own protocol has no
// @Description	delete operation, so this is the only way to remove an uploaded release.
// @Description	Not gated on the hosted-registry license, so a lapsed organization can still remove its releases.
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			name		path	string	true	"PyPI project name"
// @Param			version		path	string	true	"Version to delete"
// @Success		204	"no body"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/pypi-packages/{name}/{version} [delete]
func deleteReleaseHandler(store pypipackage.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		normalizedName := pypipackage.NormalizeName(c.Param("name"))
		err := store.DeleteRelease(c.Request.Context(), tenantID, normalizedName, c.Param("version"))
		if errors.Is(err, pypipackage.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such uploaded release")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "delete pypi release")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}
