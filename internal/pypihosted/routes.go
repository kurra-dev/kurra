package pypihosted

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

// RegistryLookup finds a registry of a tenant by id (registries.Store). GetAny
// also finds a removed registry, for purging its content.
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
	GetAny(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// maxYankReasonLength bounds a yank reason, which clients print.
const maxYankReasonLength = 1024

// RegisterRoutes registers the admin-API endpoints that change a hosted PyPI
// registry's content: removal of a project, a release or one file, restore,
// purge, and PEP 592 yank and unyank. `twine upload`'s own wire protocol has
// none of them, and real PyPI only offers them in its web UI, so these are
// genuine /api/v1 admin routes, not ecosystem adapter routes, all under
// /api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name},
// name given as originally uploaded (PEP 503-normalized before the lookup,
// same as every read path here). None is license-gated, so a lapsed
// organization can still remove, yank, restore and purge what it uploaded.
// Removal and yank need pypi:publish, the permission that governs uploading;
// restore needs registries:admin and purge registries:hard_delete.
func (e *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	pkgs := admin.Group("/tenants/:tenant_id/registries/:registry_id/pypi-packages")
	perm := api.RequireAdminPermission(rbac.PermissionPyPIPublish)
	restore := api.RequireAdminPermission(rbac.PermissionRegistriesAdmin)
	purge := api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete)
	pkgs.DELETE("/:name", perm, e.deletePackageHandler(regs))
	pkgs.DELETE("/:name/files/:filename", perm, e.deleteFileHandler(regs))
	pkgs.DELETE("/:name/:version", perm, e.deleteReleaseHandler(regs))
	pkgs.POST("/:name/:version/yank", perm, e.yankHandler(regs))
	pkgs.POST("/:name/:version/unyank", perm, e.unyankHandler(regs))
	pkgs.POST("/:name/:version/restore", restore, e.restoreReleaseHandler(regs))
	pkgs.POST("/:name/files/:filename/restore", restore, e.restoreFileHandler(regs))
	pkgs.POST("/:name/:version/purge", purge, e.purgeReleaseHandler(regs))
	pkgs.POST("/:name/files/:filename/purge", purge, e.purgeFileHandler(regs))
	pkgs.POST("/:name/purge", purge, e.purgePackageHandler(regs))
}

// hostedPyPIRegistry loads the hosted PyPI registry of the request, writing
// the error and returning false when there is none. includeRemoved also finds
// a removed registry, for purging.
func hostedPyPIRegistry(c *gin.Context, regs RegistryLookup, what string, includeRemoved bool) (registries.Registry, bool) {
	tenantID := c.Param("tenant_id")
	if !api.SameAdminTenant(c, tenantID) {
		return registries.Registry{}, false
	}
	lookup := regs.Get
	if includeRemoved {
		lookup = regs.GetAny
	}
	reg, err := lookup(c.Request.Context(), tenantID, c.Param("registry_id"))
	if err != nil || reg.Ecosystem != registries.PyPI {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, what+" registry lookup")
			return reg, false
		}
		api.RegistryNotFound(c)
		return reg, false
	}
	if reg.Kind != registries.KindHosted {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; only hosted registries hold releases")
		return reg, false
	}
	return reg, true
}

// @Summary		Remove a release from a hosted PyPI registry
// @Description	Requires the `pypi:publish` permission on `tenant_id`. Soft-removes the release
// @Description	(any spelling of the version): its files leave the index at once, the file routes
// @Description	answer 404, and a permanent tombstone stops the same version being uploaded again.
// @Description	The content is kept in storage. twine upload's own protocol has no delete operation,
// @Description	so this is the only way to remove an uploaded release. To keep a release downloadable
// @Description	but steer resolvers away from it, yank it instead.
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
func (e *Handler) deleteReleaseHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedPyPIRegistry(c, regs, "pypi release delete", false)
		if !ok {
			return
		}
		normalizedName := pypipackage.NormalizeName(c.Param("name"))
		principal := api.PrincipalFrom(c)
		files, err := e.Store.RemoveRelease(c.Request.Context(), reg.TenantID, reg.ID, normalizedName, c.Param("version"), principalActor(principal), "removed by an administrator")
		if errors.Is(err, pypipackage.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such uploaded release")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "remove pypi release")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: normalizedName, Version: c.Param("version"), Outcome: hosted.OutcomeSuccess,
			Detail: "state=removed via=admin files=" + strconv.Itoa(files),
		})
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// YankRequest is the optional body of a yank.
type YankRequest struct {
	// Reason is shown to clients next to the yanked release (PEP 592).
	Reason string `json:"reason"`
} //@name PyPIYankRequest

// YankResponse is the release after a yank or unyank.
type YankResponse struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Yanked  bool   `json:"yanked"`
	Reason  string `json:"reason,omitempty"`
} //@name PyPIYankResponse

// yankHandler yanks a release. It is a flag on the release: the
// files stay listed and downloadable, nothing is tombstoned or purged, and
// the flag is reversible at any time.
//
// @Summary		Yank a release of a hosted PyPI registry
// @Description	Requires the `pypi:publish` permission on `tenant_id`, the permission that governs
// @Description	uploading and removing. Sets PEP 592's yank flag on the release (any spelling of
// @Description	the version): the index lists its files with `yanked` (the reason, or true), pip
// @Description	and uv skip it unless an exact `==` pin selects it, and the files stay downloadable.
// @Description	It is not a removal: nothing is tombstoned or purged and the flag is reversible.
// @Description	Yanking a yanked release with a new reason changes the reason; with the same
// @Description	reason it changes nothing. Not gated on the hosted-registry license.
// @Tags			publish
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string			true	"Tenant ID"
// @Param			registry_id	path	string			true	"Registry ID"
// @Param			name		path	string			true	"PyPI project name"
// @Param			version		path	string			true	"Version to yank"
// @Param			body		body	YankRequest		false	"Optional reason"
// @Success		200	{object}	YankResponse
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or active release"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: reason too long or not text"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/{version}/yank [post]
func (e *Handler) yankHandler(regs RegistryLookup) gin.HandlerFunc { return e.setYanked(regs, true) }

// unyankHandler clears the yank flag of a release.
//
// @Summary		Unyank a release of a hosted PyPI registry
// @Description	Requires the `pypi:publish` permission on `tenant_id`. Clears PEP 592's yank flag
// @Description	and its reason; unyanking a release that is not yanked changes nothing.
// @Description	Not gated on the hosted-registry license.
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"PyPI project name"
// @Param			version		path	string	true	"Version to unyank"
// @Success		200	{object}	YankResponse
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or active release"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/{version}/unyank [post]
func (e *Handler) unyankHandler(regs RegistryLookup) gin.HandlerFunc { return e.setYanked(regs, false) }

func (e *Handler) setYanked(regs RegistryLookup, yank bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedPyPIRegistry(c, regs, "pypi yank", false)
		if !ok {
			return
		}
		var req YankRequest
		if yank && c.Request.ContentLength != 0 {
			if err := c.ShouldBindJSON(&req); err != nil {
				api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid request body")
				return
			}
			if len(req.Reason) > maxYankReasonLength || !utf8.ValidString(req.Reason) {
				api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, "reason must be text of at most 1024 bytes",
					api.FieldError{Field: "reason", Message: "must be text of at most 1024 bytes"})
				return
			}
		}

		normalizedName := pypipackage.NormalizeName(c.Param("name"))
		principal := api.PrincipalFrom(c)
		rel, changed, err := e.Store.SetYanked(c.Request.Context(), reg.TenantID, reg.ID, normalizedName, c.Param("version"), yank, req.Reason, principal.UserID)
		if errors.Is(err, pypipackage.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such uploaded release")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "yank pypi release")
			return
		}
		if changed {
			action := audit.ActionHostedUnyank
			if yank {
				action = audit.ActionHostedYank
			}
			e.report(c.Request.Context(), reg, principal, hosted.Event{
				Kind: hosted.EventChange, Action: action, Name: normalizedName, Version: rel.Version, Outcome: hosted.OutcomeSuccess,
				Detail: "reason=" + strconv.Quote(rel.YankedReason),
			})
		}
		c.JSON(http.StatusOK, YankResponse{Name: normalizedName, Version: rel.Version, Yanked: rel.Yanked, Reason: rel.YankedReason})
	}
}
