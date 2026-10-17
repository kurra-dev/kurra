package nugethosted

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
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// AdminResult is what an administrator's removal, restore or purge of hosted
// NuGet content did.
type AdminResult struct {
	// Package is the package id as the request named it.
	Package string `json:"package"`
	// State is the state the listed versions are in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Versions are the versions the call acted on, as their .nuspec spells them.
	Versions []string `json:"versions"`
} //@name NuGetAdminResult

// adminRequest is the body of the removal, restore and purge calls.
type adminRequest struct {
	// Package is the package id, in any case.
	Package string `json:"package"`
	// Version is one version in any spelling of it ("1.0", "1.0.0" and
	// "1.0.0+build" are one version). Remove and purge act on the whole
	// package when it is empty; restore requires it.
	Version string `json:"version,omitempty"`
	// Reason is recorded on the removal tombstone.
	Reason string `json:"reason,omitempty"`
} //@name NuGetAdminRequest

// registerRemovalRoutes registers the admin-API endpoints that remove, restore
// and purge hosted NuGet content, next to the deprecation routes. None of them
// checks the license: a lapsed organization can still remove, restore and
// purge what it pushed. Removal needs nuget:delete, restore registries:admin,
// purge registries:hard_delete. The protocol's delete is an unlist and is not
// a removal.
func (e *Handler) registerRemovalRoutes(packages *gin.RouterGroup, regs RegistryLookup) {
	remove := api.RequireAdminPermission(rbac.PermissionNuGetDelete)
	restore := api.RequireAdminPermission(rbac.PermissionRegistriesAdmin)
	purge := api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete)
	packages.POST("/remove", remove, e.removeHandler(regs))
	packages.POST("/restore", restore, e.restoreHandler(regs))
	packages.POST("/purge", purge, e.purgeHandler(regs))
}

// adminTarget loads the registry of an admin call and binds its body. It
// writes the error response and returns false when the call cannot go on.
func adminTarget(c *gin.Context, regs RegistryLookup, includeRemoved, needVersion bool) (reg registries.Registry, req adminRequest, ok bool) {
	reg, ok = hostedNuGetRegistry(c, regs, includeRemoved)
	if !ok {
		return reg, req, false
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid request body")
		return reg, req, false
	}
	invalid := func(field, message string) {
		api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, field+" "+message,
			api.FieldError{Field: field, Message: message})
	}
	if err := nugetpackage.ValidateID(req.Package); err != nil {
		invalid("package", "must be a NuGet package id")
		return reg, req, false
	}
	if needVersion && req.Version == "" {
		invalid("version", "is required")
		return reg, req, false
	}
	if req.Version != "" {
		if _, err := nugetpackage.ParseVersion(req.Version); err != nil {
			invalid("version", "must be a valid NuGet version such as 1.2.3 or 1.0.0-beta.1")
			return reg, req, false
		}
	}
	return reg, req, true
}

// writeAdminError maps the package store's errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, nugetpackage.ErrNotFound):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such package or version")
	case errors.Is(err, nugetpackage.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the content is not removed; remove it first (restore and purge need removed content)")
	case errors.Is(err, nugetpackage.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the version was purged; its content is gone and it cannot be restored")
	case errors.Is(err, nugetpackage.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed version has ended; it can no longer be restored")
	default:
		api.WriteInternalError(c, err, what)
	}
}

func versionNames(versions []nugetpackage.Version) []string {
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
			art := registry.Artifact{Ecosystem: nugetPublishedEcosystem, StorageKey: key}
			if err := e.Gateway.DeleteDirect(ctx, owner, art); err != nil {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
		return nil
	}
}

const removedByAdmin = "removed by an administrator"

// @Summary		Remove a NuGet package version from a hosted registry
// @Description	Requires the `nuget:delete` permission on `tenant_id`. Soft-removes one version
// @Description	(any spelling of it, listed or unlisted) or, when `version` is empty, every
// @Description	published version of the package. The version leaves the flat container, registration
// @Description	and search, and its .nupkg and .nuspec answer 404 at once; a removed version never
// @Description	reaches a mirror. Unlike `nuget delete`, which only unlists a version, this is a
// @Description	removal: the id and version are tombstoned for good under their canonical form, so
// @Description	the same version cannot be pushed again in any spelling. The .nupkg is kept until it
// @Description	is purged, so the version can be restored within the registry's `retention_days`.
// @Description	Removing every version keeps the package with the registry. Allowed whatever the
// @Description	license state. A client that already holds the package in its global packages
// @Description	folder keeps using it, and one that cached the version list may see the version for
// @Description	up to the client's own HTTP cache lifetime.
// @Tags			registries
// @Accept			json
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package, optional version, optional reason"
// @Success		200	{object}	NuGetAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, package or published version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package or version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/nuget-packages/remove [post]
func (e *Handler) removeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := adminTarget(c, regs, false, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		reason := req.Reason
		if reason == "" {
			reason = removedByAdmin
		}
		var removed []nugetpackage.Version
		var err error
		scope := "version"
		if req.Version == "" {
			scope = "package"
			_, removed, err = e.Store.RemovePackage(ctx, reg.TenantID, reg.ID, req.Package, principalActor(principal), reason)
		} else {
			var v nugetpackage.Version
			_, v, err = e.Store.RemoveVersion(ctx, reg.TenantID, reg.ID, req.Package, req.Version, principalActor(principal), reason)
			removed = []nugetpackage.Version{v}
		}
		if err != nil {
			writeAdminError(c, err, "remove nuget package")
			return
		}
		versions := versionNames(removed)
		e.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: req.Package, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=" + scope + " state=removed via=admin versions=" + quoteList(versions),
		})
		c.JSON(http.StatusOK, AdminResult{Package: req.Package, State: nugetpackage.StateRemoved, Versions: versions})
	}
}

// @Summary		Restore a removed NuGet package version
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
// @Param			body		body	adminRequest	true	"Package and version"
// @Success		200	{object}	NuGetAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, package or version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package or missing version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/nuget-packages/restore [post]
func (e *Handler) restoreHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := adminTarget(c, regs, false, true)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
		_, v, err := e.Store.RestoreVersion(c.Request.Context(), reg.TenantID, reg.ID, req.Package, req.Version, cutoff)
		if err != nil {
			writeAdminError(c, err, "restore nuget package version")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: req.Package, Version: v.Version, Outcome: hosted.OutcomeSuccess,
			Detail: "via=admin",
		})
		c.JSON(http.StatusOK, AdminResult{Package: req.Package, State: nugetpackage.StateReady, Versions: []string{v.Version}})
	}
}

// @Summary		Purge removed NuGet package content
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: marks
// @Description	one removed version (or every removed version of the package when `version` is
// @Description	empty) purged and deletes its .nupkg from storage, unless another version still
// @Description	references the same content. A permanent purged tombstone stays, so the package id
// @Description	and version can never be pushed again, and a purged version cannot be restored. The
// @Description	content must be removed first (a published version is a 409). Purging purged
// @Description	content repeats the delete, so a purge that failed part-way can be retried. Allowed
// @Description	whatever the license state, and on a removed registry.
// @Tags			registries
// @Accept			json
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package and optional version"
// @Success		200	{object}	NuGetAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, package or removed version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the content is not removed, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package or version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/nuget-packages/purge [post]
func (e *Handler) purgeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := adminTarget(c, regs, true, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		by := principalActor(principal)
		var purged []nugetpackage.Version
		var err error
		scope := "version"
		if req.Version == "" {
			scope = "package"
			_, purged, err = e.Store.PurgePackage(ctx, reg.TenantID, reg.ID, req.Package, by, e.deleteBlobs(reg))
		} else {
			var v nugetpackage.Version
			_, v, err = e.Store.PurgeVersion(ctx, reg.TenantID, reg.ID, req.Package, req.Version, by, e.deleteBlobs(reg))
			purged = []nugetpackage.Version{v}
		}
		if err != nil {
			writeAdminError(c, err, "purge nuget package")
			return
		}
		versions := versionNames(purged)
		e.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: req.Package, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=" + scope + " via=admin versions=" + quoteList(versions),
		})
		c.JSON(http.StatusOK, AdminResult{Package: req.Package, State: nugetpackage.StatePurged, Versions: versions})
	}
}

// AllVersionsPurged implements reservations.PurgeChecker for NuGet: true when
// every version of the package, in every hosted NuGet registry of the tenant,
// is purged.
func (e *Handler) AllVersionsPurged(ctx context.Context, tenantID, ecosystem, name string) (bool, error) {
	if ecosystem != registries.NuGet {
		return false, nil
	}
	return e.Store.AllVersionsPurged(ctx, tenantID, name)
}
