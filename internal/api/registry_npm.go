package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// NpmAdminResult is what an administrator's removal, restore or purge of
// hosted npm content did.
type NpmAdminResult struct {
	Name string `json:"name"`
	// State is the state the listed versions are in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Versions are the versions the call changed (or, for a repeated purge,
	// found already purged), as published.
	Versions []string `json:"versions"`
	// DistTags are the package's dist-tags after a removal or restore.
	DistTags map[string]string `json:"dist_tags,omitempty"`
} //@name NpmAdminResult

// npmAdminRequest is the body of the npm removal, restore and purge calls.
type npmAdminRequest struct {
	// Name is the package name, scoped names included ("@scope/name").
	Name string `json:"name"`
	// Version is one version in any spelling of the release ("1.0.0",
	// "v1.0.0" and "1.0.0+build" are one). Remove and purge act on the whole
	// package when it is empty; restore requires it.
	Version string `json:"version,omitempty"`
	// Reason is recorded on the removal's tombstone.
	Reason string `json:"reason,omitempty"`
} //@name NpmAdminRequest

// npmAdminTarget resolves the registry of an npm admin call and binds the
// body. It writes the error response and returns false when the call cannot
// go on.
func npmAdminTarget(c *gin.Context, deps Deps, includeRemoved bool, needVersion bool) (reg registries.Registry, req npmAdminRequest, ok bool) {
	tenantID := c.Param("tenant_id")
	if !SameAdminTenant(c, tenantID) {
		return reg, req, false
	}
	if deps.NpmHosted == nil {
		WriteError(c, http.StatusNotImplemented, CodeNotImplemented, "hosted npm is not available in this deployment")
		return reg, req, false
	}
	var err error
	if includeRemoved {
		reg, err = deps.Registries.GetAny(c.Request.Context(), tenantID, c.Param("registry_id"))
	} else {
		reg, err = deps.Registries.Get(c.Request.Context(), tenantID, c.Param("registry_id"))
	}
	if err != nil {
		writeRegistryError(c, err, "npm admin registry lookup")
		return reg, req, false
	}
	if reg.Ecosystem != registries.NPM {
		WriteError(c, http.StatusNotFound, CodeNotFound, "registry not found")
		return reg, req, false
	}
	if reg.Kind != registries.KindHosted {
		WriteError(c, http.StatusConflict, CodeConflict, "registry is a mirror; only hosted registries hold removable content")
		return reg, req, false
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
		return reg, req, false
	}
	if _, err := tombstones.CanonicalName(registries.NPM, req.Name); err != nil || req.Name == "" {
		validationFailure(c, "name", "must be a valid npm package name")
		return reg, req, false
	}
	if needVersion && req.Version == "" {
		validationFailure(c, "version", "is required")
		return reg, req, false
	}
	return reg, req, true
}

// writeNpmAdminError maps the package store's errors to the admin API's
// shapes.
func writeNpmAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, npmpackage.ErrNotFound):
		WriteError(c, http.StatusNotFound, CodeNotFound, "package or version not found")
	case errors.Is(err, npmpackage.ErrNotRemoved):
		WriteError(c, http.StatusConflict, CodeConflict, "the content is not removed; remove it first (restore needs a removed version)")
	case errors.Is(err, npmpackage.ErrPurged):
		WriteError(c, http.StatusConflict, CodeConflict, "the version was purged; its content is gone and it cannot be restored")
	case errors.Is(err, npmpackage.ErrRetentionEnded):
		WriteError(c, http.StatusConflict, CodeConflict, "the retention period of the removed version has ended; it can no longer be restored")
	default:
		WriteInternalError(c, err, what)
	}
}

// NpmAdmin is the removal side of the hosted npm registries, for the admin
// API. internal/npmhosted implements it through NpmHosted.
type NpmAdmin interface {
	// AdminRemove soft-removes one version, or every version when version is
	// empty. AdminRestore brings one removed version back within the
	// registry's retention. AdminPurge deletes the tarballs of removed
	// content for good. None of them checks the license: a lapsed
	// organization can still remove, restore and purge. actor is the
	// authenticated caller, for the audit trail.
	AdminRemove(ctx context.Context, reg registries.Registry, actor auth.Principal, name, version, reason string) (NpmAdminResult, error)
	AdminRestore(ctx context.Context, reg registries.Registry, actor auth.Principal, name, version string) (NpmAdminResult, error)
	AdminPurge(ctx context.Context, reg registries.Registry, actor auth.Principal, name, version string) (NpmAdminResult, error)
}

// removeNpmHandler soft-removes hosted npm content.
//
// @Summary		Remove npm content from a hosted registry
// @Description	Requires the `npm:delete` permission on `tenant_id`. Soft-removes one version (any
// @Description	spelling of the release) or, when `version` is empty, every version of the package.
// @Description	The version leaves the packument and its dist-tags at once, its tarball and
// @Description	`/{pkg}/{version}` answer 404, and a permanent tombstone stops the same name and
// @Description	version being published again. The content is kept until it is purged, so it can be
// @Description	restored within the registry's `retention_days`. Removing a package leaves its name
// @Description	with the registry, so new versions can be published at once. `latest` moves to the
// @Description	highest remaining stable version. Not a deprecation: deprecated versions stay
// @Description	installable. Allowed whatever the license state.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	npmAdminRequest	true	"Package, optional version, optional reason"
// @Success		200	{object}	NpmAdminResult
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found: registry, package or ready version"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: invalid name"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/npm/remove [post]
func removeNpmHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := npmAdminTarget(c, deps, false, false)
		if !ok {
			return
		}
		res, err := deps.NpmHosted.AdminRemove(c.Request.Context(), reg, PrincipalFrom(c), req.Name, req.Version, req.Reason)
		if err != nil {
			writeNpmAdminError(c, err, "remove npm content")
			return
		}
		c.JSON(http.StatusOK, res)
	}
}

// restoreNpmHandler restores a removed npm version.
//
// @Summary		Restore a removed npm version
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed version
// @Description	back within the registry's `retention_days` of its removal: it is served again, its
// @Description	removal tombstone is cleared, and `latest` points at it again when it is the highest
// @Description	stable version. A version past its retention, or purged, is a 409. Other dist-tags are
// @Description	not restored. Allowed whatever the license state.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	npmAdminRequest	true	"Package and version"
// @Success		200	{object}	NpmAdminResult
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found: registry, package or version"
// @Failure		409	{object}	ErrorEnvelope	"conflict: not removed, retention ended, or purged"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: invalid name or missing version"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/npm/restore [post]
func restoreNpmHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := npmAdminTarget(c, deps, false, true)
		if !ok {
			return
		}
		res, err := deps.NpmHosted.AdminRestore(c.Request.Context(), reg, PrincipalFrom(c), req.Name, req.Version)
		if err != nil {
			writeNpmAdminError(c, err, "restore npm version")
			return
		}
		c.JSON(http.StatusOK, res)
	}
}

// purgeNpmHandler permanently deletes removed npm content.
//
// @Summary		Purge removed npm content
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: deletes
// @Description	the tarball of one removed version (or of every removed version when `version` is
// @Description	empty) and marks it purged. A permanent purged tombstone stays, so the name and
// @Description	version can never be published again, and a purged version cannot be restored. The
// @Description	content must be removed first (a ready version is a 409). Purging purged content
// @Description	repeats the tarball delete, so a purge that failed part-way can be retried. Allowed
// @Description	whatever the license state.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	npmAdminRequest	true	"Package and optional version"
// @Success		200	{object}	NpmAdminResult
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found: registry, package or removed version"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the content is not removed"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: invalid name"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/npm/purge [post]
func purgeNpmHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := npmAdminTarget(c, deps, true, false)
		if !ok {
			return
		}
		res, err := deps.NpmHosted.AdminPurge(c.Request.Context(), reg, PrincipalFrom(c), req.Name, req.Version)
		if err != nil {
			writeNpmAdminError(c, err, "purge npm content")
			return
		}
		c.JSON(http.StatusOK, res)
	}
}
