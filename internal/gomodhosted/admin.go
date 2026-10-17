package gomodhosted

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
	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// AdminResult is what an administrator's removal, restore or purge of hosted
// Go module content did.
type AdminResult struct {
	Module string `json:"module"`
	// State is the state the listed versions are in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Versions are the versions the call acted on, in canonical form.
	Versions []string `json:"versions"`
} //@name GoModuleAdminResult

// adminRequest is the body of the removal, restore and purge calls.
type adminRequest struct {
	// Module is the module path as the go command spells it, capitals
	// included ("example.com/Acme/Foo").
	Module string `json:"module"`
	// Version is one version in any spelling of the release ("v1.0.0" and
	// "v1.0.0+meta" are one). Remove and purge act on the whole module when it
	// is empty; restore requires it.
	Version string `json:"version,omitempty"`
	// Reason is recorded on the removal's tombstone.
	Reason string `json:"reason,omitempty"`
} //@name GoModuleAdminRequest

// registerAdminRoutes registers the admin-API endpoints that remove, restore
// and purge hosted Go content, next to the upload route. None of them checks
// the license: a lapsed organization can still remove, restore and purge what
// it uploaded. Removal needs go:delete, restore registries:admin, purge
// registries:hard_delete.
func (e *Handler) registerAdminRoutes(modules *gin.RouterGroup, regs RegistryLookup) {
	remove := api.RequireAdminPermission(rbac.PermissionGoDelete)
	restore := api.RequireAdminPermission(rbac.PermissionRegistriesAdmin)
	purge := api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete)
	modules.POST("/remove", remove, e.removeHandler(regs))
	modules.POST("/restore", restore, e.restoreHandler(regs))
	modules.POST("/purge", purge, e.purgeHandler(regs))
}

// adminTarget loads the registry of an admin call and binds its body. It
// writes the error response and returns false when the call cannot go on.
func adminTarget(c *gin.Context, regs RegistryLookup, includeRemoved, needVersion bool) (reg registries.Registry, req adminRequest, escaped string, ok bool) {
	reg, ok = hostedGoRegistry(c, regs, includeRemoved)
	if !ok {
		return reg, req, "", false
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid request body")
		return reg, req, "", false
	}
	invalid := func(field, message string) {
		api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, field+" "+message,
			api.FieldError{Field: field, Message: message})
	}
	escaped, err := module.EscapePath(req.Module)
	if req.Module == "" || err != nil || module.CheckImportPath(req.Module) != nil {
		invalid("module", "must be a valid module path")
		return reg, req, "", false
	}
	if needVersion && req.Version == "" {
		invalid("version", "is required")
		return reg, req, "", false
	}
	if req.Version != "" {
		if _, err := gomodpackage.VersionKey(req.Version); err != nil {
			invalid("version", "must be a valid module version such as v1.2.3")
			return reg, req, "", false
		}
	}
	return reg, req, escaped, true
}

// writeAdminError maps the package store's errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, gomodpackage.ErrNotFound):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such module or version")
	case errors.Is(err, gomodpackage.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the content is not removed; remove it first (restore and purge need removed content)")
	case errors.Is(err, gomodpackage.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the version was purged; its content is gone and it cannot be restored")
	case errors.Is(err, gomodpackage.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed version has ended; it can no longer be restored")
	default:
		api.WriteInternalError(c, err, what)
	}
}

func versionNames(versions []gomodpackage.Version) []string {
	names := make([]string, 0, len(versions))
	for _, v := range versions {
		names = append(names, v.Version)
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
			art := registry.Artifact{Ecosystem: goModulePublishedEcosystem, StorageKey: key}
			if err := e.Gateway.DeleteDirect(ctx, owner, art); err != nil {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
		return nil
	}
}

const removedByAdmin = "removed by an administrator"

// @Summary		Remove a Go module version from a hosted registry
// @Description	Requires the `go:delete` permission on `tenant_id`. Soft-removes one version
// @Description	(any spelling of the release) or, when `version` is empty, every published version
// @Description	of the module. The version leaves `@v/list`, `@latest` and the version files at
// @Description	once, answers 404 on every route and never reaches a mirror, and a permanent
// @Description	tombstone stops the same module path and version being uploaded again. Go
// @Description	has no unpublish in its protocol (the `retract` directive only advises
// @Description	clients), so this is the only way to take a version away. The zip is kept until it is
// @Description	purged, so the version can be restored within the registry's `retention_days`.
// @Description	Removing a module leaves its path with the registry, so new versions can be uploaded
// @Description	at once. Entries in the public checksum database are not affected. Allowed
// @Description	whatever the license state.
// @Tags			registries
// @Accept			json
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Module, optional version, optional reason"
// @Success		200	{object}	GoModuleAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, module or published version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid module or version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/go-modules/remove [post]
func (e *Handler) removeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, escaped, ok := adminTarget(c, regs, false, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		reason := req.Reason
		if reason == "" {
			reason = removedByAdmin
		}
		var removed []gomodpackage.Version
		var err error
		scope := "version"
		if req.Version == "" {
			scope = "module"
			_, removed, err = e.Store.RemovePackage(ctx, reg.TenantID, reg.ID, escaped, principalActor(principal), reason)
		} else {
			var v gomodpackage.Version
			_, v, err = e.Store.RemoveVersion(ctx, reg.TenantID, reg.ID, escaped, req.Version, principalActor(principal), reason)
			removed = []gomodpackage.Version{v}
		}
		if err != nil {
			writeAdminError(c, err, "remove go module")
			return
		}
		versions := versionNames(removed)
		e.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: req.Module, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=" + scope + " state=removed via=admin versions=" + quoteList(versions),
		})
		c.JSON(http.StatusOK, AdminResult{Module: req.Module, State: gomodpackage.StateRemoved, Versions: versions})
	}
}

// @Summary		Restore a removed Go module version
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed version
// @Description	back within the registry's `retention_days` of its removal: it is listed and served
// @Description	again and its removal tombstone is cleared. A version past its retention, or purged,
// @Description	is a 409. Allowed whatever the license state.
// @Tags			registries
// @Accept			json
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Module and version"
// @Success		200	{object}	GoModuleAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, module or version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid module or missing version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/go-modules/restore [post]
func (e *Handler) restoreHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, escaped, ok := adminTarget(c, regs, false, true)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
		_, v, err := e.Store.RestoreVersion(c.Request.Context(), reg.TenantID, reg.ID, escaped, req.Version, cutoff)
		if err != nil {
			writeAdminError(c, err, "restore go module version")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: req.Module, Version: v.Version, Outcome: hosted.OutcomeSuccess,
			Detail: "via=admin",
		})
		c.JSON(http.StatusOK, AdminResult{Module: req.Module, State: gomodpackage.StateReady, Versions: []string{v.Version}})
	}
}

// @Summary		Purge removed Go module content
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: marks
// @Description	one removed version (or every removed version of the module when `version` is
// @Description	empty) purged and deletes its zip from storage, unless another version still
// @Description	references the same content. A permanent purged tombstone stays, so the module
// @Description	path and version can never be uploaded again, and a purged version cannot be
// @Description	restored. The content must be removed first (a published version is a 409).
// @Description	Purging purged content repeats the delete, so a purge that failed part-way can
// @Description	be retried. Allowed whatever the license state, and on a removed registry.
// @Tags			registries
// @Accept			json
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Module and optional version"
// @Success		200	{object}	GoModuleAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, module or removed version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the content is not removed, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid module or version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/go-modules/purge [post]
func (e *Handler) purgeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, escaped, ok := adminTarget(c, regs, true, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		by := principalActor(principal)
		var purged []gomodpackage.Version
		var err error
		scope := "version"
		if req.Version == "" {
			scope = "module"
			_, purged, err = e.Store.PurgePackage(ctx, reg.TenantID, reg.ID, escaped, by, e.deleteBlobs(reg))
		} else {
			var v gomodpackage.Version
			_, v, err = e.Store.PurgeVersion(ctx, reg.TenantID, reg.ID, escaped, req.Version, by, e.deleteBlobs(reg))
			purged = []gomodpackage.Version{v}
		}
		if err != nil {
			writeAdminError(c, err, "purge go module")
			return
		}
		versions := versionNames(purged)
		e.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: req.Module, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=" + scope + " via=admin versions=" + quoteList(versions),
		})
		c.JSON(http.StatusOK, AdminResult{Module: req.Module, State: gomodpackage.StatePurged, Versions: versions})
	}
}

// AllVersionsPurged implements reservations.PurgeChecker for Go: true when
// every version of the module path, in every hosted Go registry of the tenant,
// is purged.
func (e *Handler) AllVersionsPurged(ctx context.Context, tenantID, ecosystem, name string) (bool, error) {
	if ecosystem != registries.Go {
		return false, nil
	}
	return e.Store.AllVersionsPurged(ctx, tenantID, name)
}
