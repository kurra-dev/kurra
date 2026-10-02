package pypihosted

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

// RegistryLookup finds a registry of a tenant by id (registries.Store).
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// RegisterRoutes registers the admin-API delete endpoint for a hosted PyPI
// registry's releases. `twine upload`'s own wire protocol has no delete —
// real PyPI/Warehouse only ever allows removal through its web UI, never
// through the upload API itself — so this is a genuine /api/v1 admin route,
// not an ecosystem adapter route:
// DELETE /api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/{version},
// name given as originally uploaded (PEP 503-normalized before the
// lookup, same as every read path here). Removal is never license-gated,
// so a lapsed organization can still remove what it uploaded.
func RegisterRoutes(admin *gin.RouterGroup, store pypipackage.Store, regs RegistryLookup) {
	pkgs := admin.Group("/tenants/:tenant_id/registries/:registry_id/pypi-packages")
	pkgs.DELETE("/:name/:version",
		api.RequireAdminPermission(rbac.PermissionPyPIPublish),
		deleteReleaseHandler(store, regs))
}

// @Summary		Remove a release from a hosted PyPI registry
// @Description	Requires the `pypi:publish` permission on `tenant_id`. Soft-removes the release
// @Description	(any spelling of the version): its files leave the index at once, the file routes
// @Description	answer 404, and a permanent tombstone stops the same version being uploaded again.
// @Description	The content is kept in storage. twine upload's own protocol has no delete operation,
// @Description	so this is the only way to remove an uploaded release.
// @Description	Not gated on the hosted-registry license, so a lapsed organization can still remove its releases.
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"PyPI project name"
// @Param			version		path	string	true	"Version to remove"
// @Success		204	"no body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or active release"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/{version} [delete]
func deleteReleaseHandler(store pypipackage.Store, regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}
		reg, err := regs.Get(c.Request.Context(), tenantID, c.Param("registry_id"))
		if err != nil || reg.Ecosystem != registries.PyPI {
			if err != nil && !errors.Is(err, registries.ErrNotFound) {
				api.WriteInternalError(c, err, "pypi release delete registry lookup")
				return
			}
			api.RegistryNotFound(c)
			return
		}
		if reg.Kind != registries.KindHosted {
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; only hosted registries hold releases")
			return
		}

		normalizedName := pypipackage.NormalizeName(c.Param("name"))
		principal := api.PrincipalFrom(c)
		_, err = store.RemoveRelease(c.Request.Context(), reg.TenantID, reg.ID, normalizedName, c.Param("version"), principal.UserID, "")
		if errors.Is(err, pypipackage.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such uploaded release")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "remove pypi release")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}
