package cargohosted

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
	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// RegistryLookup finds a registry of a tenant by id (registries.Store). GetAny
// also finds a removed registry, for purging its content.
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
	GetAny(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// AdminResult is what an administrator's removal, restore or purge of hosted
// Cargo content did.
type AdminResult struct {
	Name string `json:"name"`
	// State is the state the listed versions are in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Versions are the versions the call acted on, as published.
	Versions []string `json:"versions"`
} //@name CargoAdminResult

// RegisterRoutes registers the admin-API endpoints that remove, restore and
// purge hosted Cargo content, all under
// /api/v1/tenants/{tenant_id}/registries/{registry_id}/cargo-crates/{name},
// the crate name in any spelling Cargo equates ('-' and '_', any case) and the
// version in any spelling of the release ("1.0.0+a" and "1.0.0+b" are one).
// Cargo's own protocol has no removal (cargo yank only flags a version), so
// these are genuine /api/v1 admin routes, not registry-protocol routes.
// None of them checks the license: a lapsed organization can still remove,
// restore and purge what it published. Removal needs cargo:delete, restore
// registries:admin, purge registries:hard_delete.
func (e *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	crates := admin.Group("/tenants/:tenant_id/registries/:registry_id/cargo-crates")
	remove := api.RequireAdminPermission(rbac.PermissionCargoDelete)
	restore := api.RequireAdminPermission(rbac.PermissionRegistriesAdmin)
	purge := api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete)
	crates.DELETE("/:name", remove, e.removeCrateHandler(regs))
	crates.DELETE("/:name/:version", remove, e.removeVersionHandler(regs))
	crates.POST("/:name/:version/restore", restore, e.restoreVersionHandler(regs))
	crates.POST("/:name/:version/purge", purge, e.purgeVersionHandler(regs))
	crates.POST("/:name/purge", purge, e.purgeCrateHandler(regs))
}

// hostedCargoRegistry loads the hosted Cargo registry of the request, writing
// the error and returning false when there is none. includeRemoved also finds
// a removed registry, for purging.
func hostedCargoRegistry(c *gin.Context, regs RegistryLookup, what string, includeRemoved bool) (registries.Registry, bool) {
	tenantID := c.Param("tenant_id")
	if !api.SameAdminTenant(c, tenantID) {
		return registries.Registry{}, false
	}
	lookup := regs.Get
	if includeRemoved {
		lookup = regs.GetAny
	}
	reg, err := lookup(c.Request.Context(), tenantID, c.Param("registry_id"))
	if err != nil || reg.Ecosystem != registries.Cargo {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, what+" registry lookup")
			return reg, false
		}
		api.RegistryNotFound(c)
		return reg, false
	}
	if reg.Kind != registries.KindHosted {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; only hosted registries hold removable crates")
		return reg, false
	}
	return reg, true
}

// writeAdminError maps the package store's errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, cargopackage.ErrNotFound):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such crate or version")
	case errors.Is(err, cargopackage.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the version is not removed; remove it first (restore and purge need removed content)")
	case errors.Is(err, cargopackage.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the version was purged; its content is gone and it cannot be restored")
	case errors.Is(err, cargopackage.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed version has ended; it can no longer be restored")
	default:
		api.WriteInternalError(c, err, what)
	}
}

func versionNames(versions []cargopackage.Version) []string {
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
			art := registry.Artifact{Ecosystem: cargoPublishedEcosystem, StorageKey: key}
			if err := e.Gateway.DeleteDirect(ctx, owner, art); err != nil {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
		return nil
	}
}

const removedByAdmin = "removed by an administrator"

// @Summary		Remove a version of a hosted Cargo crate
// @Description	Requires the `cargo:delete` permission on `tenant_id`. Soft-removes the version
// @Description	(any spelling of it): its download answers 404 at once and never reaches a mirror,
// @Description	and its line stays in the sparse index marked yanked, so resolvers stop selecting it.
// @Description	A permanent tombstone stops the same version being published again. The content is
// @Description	kept until it is purged, so the version can be restored within the registry's
// @Description	`retention_days`. Cargo's own protocol has no removal (`cargo yank` only flags a
// @Description	version and keeps it downloadable), so this is the only way to remove one. Builds
// @Description	that already have the crate in their cargo cache keep working.
// @Description	Not gated on the hosted-registry license.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"Crate name"
// @Param			version		path	string	true	"Version to remove"
// @Success		200	{object}	CargoAdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, crate or published version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/cargo-crates/{name}/{version} [delete]
func (e *Handler) removeVersionHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedCargoRegistry(c, regs, "cargo version remove", false)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		pkg, v, err := e.Store.RemoveVersion(c.Request.Context(), reg.TenantID, reg.ID, c.Param("name"), c.Param("version"), principalActor(principal), removedByAdmin)
		if err != nil {
			writeAdminError(c, err, "remove cargo version")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: pkg.Name, Version: v.Version, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=version state=removed via=admin",
		})
		c.JSON(http.StatusOK, AdminResult{Name: pkg.Name, State: cargopackage.StateRemoved, Versions: []string{v.Version}})
	}
}

// @Summary		Remove every version of a hosted Cargo crate
// @Description	Requires the `cargo:delete` permission on `tenant_id`. Soft-removes every published
// @Description	version of the crate as removing each one would. The crate keeps its name in the
// @Description	registry, so new versions can be published at once; the removed versions can never be
// @Description	published again. Not gated on the hosted-registry license.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"Crate name"
// @Success		200	{object}	CargoAdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, crate or published version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/cargo-crates/{name} [delete]
func (e *Handler) removeCrateHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedCargoRegistry(c, regs, "cargo crate remove", false)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		pkg, removed, err := e.Store.RemovePackage(c.Request.Context(), reg.TenantID, reg.ID, c.Param("name"), principalActor(principal), removedByAdmin)
		if err != nil {
			writeAdminError(c, err, "remove cargo crate")
			return
		}
		versions := versionNames(removed)
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: pkg.Name, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=package state=removed via=admin versions=" + quoteList(versions),
		})
		c.JSON(http.StatusOK, AdminResult{Name: pkg.Name, State: cargopackage.StateRemoved, Versions: versions})
	}
}

// @Summary		Restore a removed version of a hosted Cargo crate
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed version back
// @Description	within the registry's `retention_days` of its removal: it downloads again, its removal
// @Description	tombstone is cleared and its index line shows the author's own yank flag again. A
// @Description	version past its retention, or purged, is a 409. Allowed whatever the license state.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"Crate name"
// @Param			version		path	string	true	"Version to restore"
// @Success		200	{object}	CargoAdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, crate or version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, or the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/cargo-crates/{name}/{version}/restore [post]
func (e *Handler) restoreVersionHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedCargoRegistry(c, regs, "cargo version restore", false)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
		pkg, v, err := e.Store.RestoreVersion(c.Request.Context(), reg.TenantID, reg.ID, c.Param("name"), c.Param("version"), cutoff)
		if err != nil {
			writeAdminError(c, err, "restore cargo version")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: pkg.Name, Version: v.Version, Outcome: hosted.OutcomeSuccess,
			Detail: "via=admin",
		})
		c.JSON(http.StatusOK, AdminResult{Name: pkg.Name, State: cargopackage.StateReady, Versions: []string{v.Version}})
	}
}

// @Summary		Purge a removed version of a hosted Cargo crate
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: marks
// @Description	the removed version purged and deletes its `.crate` from storage, unless another
// @Description	version still references the same content. A permanent purged tombstone stays, so the
// @Description	version can never be published again, and its index line stays marked yanked. The
// @Description	version must be removed first (a published version is a 409). Purging a purged version
// @Description	repeats the delete, so a purge that failed part-way can be retried. Allowed whatever
// @Description	the license state.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"Crate name"
// @Param			version		path	string	true	"Version to purge"
// @Success		200	{object}	CargoAdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, crate or version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the version is not removed, or the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/cargo-crates/{name}/{version}/purge [post]
func (e *Handler) purgeVersionHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedCargoRegistry(c, regs, "cargo version purge", true)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		pkg, v, err := e.Store.PurgeVersion(c.Request.Context(), reg.TenantID, reg.ID, c.Param("name"), c.Param("version"), principalActor(principal), e.deleteBlobs(reg))
		if err != nil {
			writeAdminError(c, err, "purge cargo version")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: pkg.Name, Version: v.Version, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=version via=admin",
		})
		c.JSON(http.StatusOK, AdminResult{Name: pkg.Name, State: cargopackage.StatePurged, Versions: []string{v.Version}})
	}
}

// @Summary		Purge the removed versions of a hosted Cargo crate
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Purges every removed
// @Description	version of the crate as purging each one would. Every version must be removed first: a
// @Description	crate with a published version is a 409. Allowed whatever the license state.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"Crate name"
// @Success		200	{object}	CargoAdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or crate"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: a version is still published, or the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/cargo-crates/{name}/purge [post]
func (e *Handler) purgeCrateHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedCargoRegistry(c, regs, "cargo crate purge", true)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		pkg, purged, err := e.Store.PurgePackage(c.Request.Context(), reg.TenantID, reg.ID, c.Param("name"), principalActor(principal), e.deleteBlobs(reg))
		if err != nil {
			writeAdminError(c, err, "purge cargo crate")
			return
		}
		versions := versionNames(purged)
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: pkg.Name, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=package via=admin versions=" + quoteList(versions),
		})
		c.JSON(http.StatusOK, AdminResult{Name: pkg.Name, State: cargopackage.StatePurged, Versions: versions})
	}
}

// AllVersionsPurged implements reservations.PurgeChecker for Cargo: true when
// every version of the crate, in every hosted Cargo registry of the tenant, is
// purged.
func (e *Handler) AllVersionsPurged(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	if ecosystem != registries.Cargo {
		return false, nil
	}
	return e.Store.AllVersionsPurged(ctx, tenantID, name)
}
