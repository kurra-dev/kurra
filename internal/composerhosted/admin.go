package composerhosted

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// AdminResult is what an administrator's removal, restore or purge of hosted
// Composer content did.
type AdminResult struct {
	Package string `json:"package"`
	// State is the state the listed versions are in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Versions are the versions the call acted on, as they were published.
	Versions []string `json:"versions"`
} //@name ComposerAdminResult

// adminRequest is the body of the removal, restore and purge calls.
type adminRequest struct {
	// Package is the "vendor/name" of the package, lowercase.
	Package string `json:"package"`
	// Version is one version in any spelling of it ("1.0.0", "v1.0.0" and
	// "1.0.0.0" are one release). Remove and purge act on the whole package
	// when it is empty; restore requires it.
	Version string `json:"version,omitempty"`
	// Reason is recorded on a release's removal tombstone.
	Reason string `json:"reason,omitempty"`
} //@name ComposerAdminRequest

// registerAdminRoutes registers the admin-API endpoints that remove, restore
// and purge hosted Composer content, next to the upload route. None of them
// checks the license: a lapsed organization can still remove, restore and
// purge what it uploaded. Removal needs composer:delete, restore
// registries:admin, purge registries:hard_delete.
func (e *Handler) registerAdminRoutes(packages *gin.RouterGroup, regs RegistryLookup) {
	remove := api.RequireAdminPermission(rbac.PermissionComposerDelete)
	restore := api.RequireAdminPermission(rbac.PermissionRegistriesAdmin)
	purge := api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete)
	packages.POST("/remove", remove, e.removeHandler(regs))
	packages.POST("/restore", restore, e.restoreHandler(regs))
	packages.POST("/purge", purge, e.purgeHandler(regs))
}

// adminTarget loads the registry of an admin call and binds its body. It
// writes the error response and returns false when the call cannot go on.
func adminTarget(c *gin.Context, regs RegistryLookup, includeRemoved, needVersion bool) (reg registries.Registry, req adminRequest, vendor, name string, ok bool) {
	reg, ok = hostedComposerRegistry(c, regs, includeRemoved)
	if !ok {
		return reg, req, "", "", false
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid request body")
		return reg, req, "", "", false
	}
	invalid := func(field, message string) {
		api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, field+" "+message,
			api.FieldError{Field: field, Message: message})
	}
	vendor, name, err := composerpackage.ParseName(req.Package)
	if err != nil {
		invalid("package", "must be a lowercase vendor/name package name")
		return reg, req, "", "", false
	}
	if needVersion && req.Version == "" {
		invalid("version", "is required")
		return reg, req, "", "", false
	}
	if req.Version != "" {
		if _, _, err := composerpackage.ParseVersion(req.Version); err != nil {
			invalid("version", "must be a valid Composer version such as 1.2.3 or dev-main")
			return reg, req, "", "", false
		}
	}
	return reg, req, vendor, name, true
}

// writeAdminError maps the package store's errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, composerpackage.ErrNotFound):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such package or version")
	case errors.Is(err, composerpackage.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the content is not removed; remove it first (restore and purge need removed content)")
	case errors.Is(err, composerpackage.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the version was purged; its content is gone and it cannot be restored")
	case errors.Is(err, composerpackage.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed version has ended; it can no longer be restored")
	case errors.Is(err, composerpackage.ErrVersionExists), errors.Is(err, composerpackage.ErrVersionPending):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the version was uploaded again after it was removed; remove that upload before restoring the earlier one")
	default:
		api.WriteInternalError(c, err, what)
	}
}

func versionNames(versions []composerpackage.Version) []string {
	names := make([]string, 0, len(versions))
	for _, v := range versions {
		if !slices.Contains(names, v.Version) {
			names = append(names, v.Version)
		}
	}
	slices.Sort(names)
	return names
}

func quoteList(items []string) string { return strconv.Quote(strings.Join(items, ",")) }

// deleteBlobs deletes objects of the registry's tenant storage, for a purge.
func (e *Handler) deleteBlobs(reg registries.Registry) func(ctx context.Context, keys []string) error {
	owner := auth.Principal{TenantID: reg.TenantID}
	return func(ctx context.Context, keys []string) error {
		for _, key := range keys {
			art := registry.Artifact{Ecosystem: composerPublishedEcosystem, StorageKey: key}
			if err := e.Gateway.DeleteDirect(ctx, owner, art); err != nil {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
		return nil
	}
}

const removedByAdmin = "removed by an administrator"

// @Summary		Remove a Composer package version from a hosted registry
// @Description	Requires the `composer:delete` permission on `tenant_id`. Soft-removes one version
// @Description	(any spelling of it) or, when `version` is empty, every published version of the
// @Description	package. The version leaves the package's p2 documents and its zip answers 404 at
// @Description	once, and a removed version never reaches a mirror. Composer has no protocol
// @Description	delete, so this is the only way to take a version away. A removed release is
// @Description	tombstoned for good under its normalized version, so the same version cannot be
// @Description	uploaded again in any spelling. A dev version is a branch and is not tombstoned: it
// @Description	can be uploaded again, and removing it also removes the uploads it superseded. The
// @Description	zip is kept until it is purged, so the version can be restored within the
// @Description	registry's `retention_days`. Removing every version leaves the package with the
// @Description	registry: its p2 document is an empty list, not a 404, so Composer does not look
// @Description	for the name in another repository. Allowed whatever the license state. A client
// @Description	that already has the zip in its own Composer cache keeps installing it.
// @Tags			registries
// @Accept			json
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package, optional version, optional reason"
// @Success		200	{object}	ComposerAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, package or published version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package or version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/composer-packages/remove [post]
func (e *Handler) removeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, vendor, name, ok := adminTarget(c, regs, false, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		reason := req.Reason
		if reason == "" {
			reason = removedByAdmin
		}
		var removed []composerpackage.Version
		var err error
		scope := "version"
		if req.Version == "" {
			scope = "package"
			_, removed, err = e.Store.RemovePackage(ctx, reg.TenantID, reg.ID, vendor, name, principalActor(principal), reason)
		} else {
			var v composerpackage.Version
			_, v, err = e.Store.RemoveVersion(ctx, reg.TenantID, reg.ID, vendor, name, req.Version, principalActor(principal), reason)
			removed = []composerpackage.Version{v}
		}
		if err != nil {
			writeAdminError(c, err, "remove composer package")
			return
		}
		versions := versionNames(removed)
		e.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: req.Package, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=" + scope + " state=removed via=admin versions=" + quoteList(versions),
		})
		c.JSON(http.StatusOK, AdminResult{Package: req.Package, State: composerpackage.StateRemoved, Versions: versions})
	}
}

// @Summary		Restore a removed Composer package version
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed version
// @Description	back within the registry's `retention_days` of its removal: it is listed and served
// @Description	again and a release's removal tombstone is cleared. Restoring a dev version brings
// @Description	back its newest removed upload, and the uploads removed with it are superseded
// @Description	again, with a new retention window. A version past its retention, or purged, is a
// @Description	409, and so is a dev version that was uploaded again after its removal. Allowed
// @Description	whatever the license state.
// @Tags			registries
// @Accept			json
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package and version"
// @Success		200	{object}	ComposerAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, package or version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, uploaded again, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package or missing version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/composer-packages/restore [post]
func (e *Handler) restoreHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, vendor, name, ok := adminTarget(c, regs, false, true)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
		_, v, err := e.Store.RestoreVersion(c.Request.Context(), reg.TenantID, reg.ID, vendor, name, req.Version, cutoff)
		if err != nil {
			writeAdminError(c, err, "restore composer package version")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: req.Package, Version: v.Version, Outcome: hosted.OutcomeSuccess,
			Detail: "via=admin",
		})
		c.JSON(http.StatusOK, AdminResult{Package: req.Package, State: composerpackage.StateReady, Versions: []string{v.Version}})
	}
}

// @Summary		Purge removed Composer package content
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: marks
// @Description	one removed version (or every removed version of the package when `version` is
// @Description	empty) purged and deletes its zip from storage, unless another version still
// @Description	references the same content. A permanent purged tombstone stays for a release, so
// @Description	the package and version can never be uploaded again, and a purged version cannot be
// @Description	restored. The content must be removed first (a published version is a 409).
// @Description	Purging purged content repeats the delete, so a purge that failed part-way can be
// @Description	retried. Allowed whatever the license state, and on a removed registry.
// @Tags			registries
// @Accept			json
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package and optional version"
// @Success		200	{object}	ComposerAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, package or removed version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the content is not removed, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package or version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/composer-packages/purge [post]
func (e *Handler) purgeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, vendor, name, ok := adminTarget(c, regs, true, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		by := principalActor(principal)
		var purged []composerpackage.Version
		var err error
		scope := "version"
		if req.Version == "" {
			scope = "package"
			_, purged, err = e.Store.PurgePackage(ctx, reg.TenantID, reg.ID, vendor, name, by, e.deleteBlobs(reg))
		} else {
			var v composerpackage.Version
			_, v, err = e.Store.PurgeVersion(ctx, reg.TenantID, reg.ID, vendor, name, req.Version, by, e.deleteBlobs(reg))
			purged = []composerpackage.Version{v}
		}
		if err != nil {
			writeAdminError(c, err, "purge composer package")
			return
		}
		versions := versionNames(purged)
		e.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: req.Package, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=" + scope + " via=admin versions=" + quoteList(versions),
		})
		c.JSON(http.StatusOK, AdminResult{Package: req.Package, State: composerpackage.StatePurged, Versions: versions})
	}
}

// AllVersionsPurged implements reservations.PurgeChecker for Composer: true
// when every version of the package, in every hosted Composer registry of the
// tenant, is purged.
func (e *Handler) AllVersionsPurged(ctx context.Context, tenantID, ecosystem, name string) (bool, error) {
	if ecosystem != registries.Composer {
		return false, nil
	}
	return e.Store.AllVersionsPurged(ctx, tenantID, name)
}
