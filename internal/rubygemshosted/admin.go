package rubygemshosted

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
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

// RegistryLookup finds a registry of a tenant by id (registries.Store). GetAny
// also finds a removed registry, for purging its content.
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
	GetAny(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// AdminResult is what an administrator's removal, restore or purge of hosted
// RubyGems content did.
type AdminResult struct {
	Name string `json:"name"`
	// State is the state the listed versions are in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Versions are the versions the call acted on as the index spells them:
	// "1.0.0", or "1.0.0-java" for another platform.
	Versions []string `json:"versions"`
} //@name RubyGemsAdminResult

// RegisterRoutes registers the admin-API endpoints that remove, restore and
// purge hosted RubyGems content, all under
// /api/v1/tenants/{tenant_id}/registries/{registry_id}/rubygems-gems/{name},
// the gem name in any letter case and the version in any spelling of the
// release ("1.0" and "1.0.0" are one). A platform-specific gem is addressed
// with the platform query parameter; without it the call means the pure-ruby
// gem. `gem yank` removes a version as these routes do, but only these routes
// can restore or purge it, and remove a whole gem at once. None of them checks
// the license: a lapsed organization can still remove, restore and purge what
// it pushed. Removal needs rubygems:delete, restore registries:admin, purge
// registries:hard_delete.
func (e *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	gems := admin.Group("/tenants/:tenant_id/registries/:registry_id/rubygems-gems")
	remove := api.RequireAdminPermission(rbac.PermissionRubyGemsDelete)
	restore := api.RequireAdminPermission(rbac.PermissionRegistriesAdmin)
	purge := api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete)
	gems.DELETE("/:name", remove, e.removeGemHandler(regs))
	gems.DELETE("/:name/:version", remove, e.removeVersionHandler(regs))
	gems.POST("/:name/:version/restore", restore, e.restoreVersionHandler(regs))
	gems.POST("/:name/:version/purge", purge, e.purgeVersionHandler(regs))
	gems.POST("/:name/purge", purge, e.purgeGemHandler(regs))
}

// hostedRubyGemsRegistry loads the hosted RubyGems registry of the request,
// writing the error and returning false when there is none. includeRemoved
// also finds a removed registry, for purging.
func hostedRubyGemsRegistry(c *gin.Context, regs RegistryLookup, what string, includeRemoved bool) (registries.Registry, bool) {
	tenantID := c.Param("tenant_id")
	if !api.SameAdminTenant(c, tenantID) {
		return registries.Registry{}, false
	}
	lookup := regs.Get
	if includeRemoved {
		lookup = regs.GetAny
	}
	reg, err := lookup(c.Request.Context(), tenantID, c.Param("registry_id"))
	if err != nil || reg.Ecosystem != registries.RubyGems {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, what+" registry lookup")
			return reg, false
		}
		api.RegistryNotFound(c)
		return reg, false
	}
	if reg.Kind != registries.KindHosted {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; only hosted registries hold removable gems")
		return reg, false
	}
	return reg, true
}

// writeAdminError maps the package store's errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, rubygemspackage.ErrNotFound), errors.Is(err, rubygemspackage.ErrRemoved):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such gem or version")
	case errors.Is(err, rubygemspackage.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the version is not removed; remove it first (restore and purge need removed content)")
	case errors.Is(err, rubygemspackage.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the version was purged; its content is gone and it cannot be restored")
	case errors.Is(err, rubygemspackage.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed version has ended; it can no longer be restored")
	default:
		api.WriteInternalError(c, err, what)
	}
}

func versionNames(versions []rubygemspackage.Version) []string {
	names := make([]string, 0, len(versions))
	for _, v := range versions {
		names = append(names, versionToken(v))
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
			art := registry.Artifact{Ecosystem: rubygemsPublishedEcosystem, StorageKey: key}
			if err := e.Gateway.DeleteDirect(ctx, owner, art); err != nil {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
		return nil
	}
}

const removedByAdmin = "removed by an administrator"

// @Summary		Remove a version of a hosted RubyGems gem
// @Description	Requires the `rubygems:delete` permission on `tenant_id`. Soft-removes the version
// @Description	(any spelling of it) as `gem yank` does: it leaves the info document, is marked
// @Description	with a "-" in `versions`, and its `.gem` answers 404 at once and never reaches a
// @Description	mirror. A permanent tombstone stops the same name, version and platform being
// @Description	pushed again. The content is kept until it is purged, so the version can be restored
// @Description	within the registry's `retention_days`, which `gem yank` cannot do. A
// @Description	platform-specific gem is removed with the `platform` query parameter and leaves the
// @Description	other platforms of the version alone. Not gated on the hosted-registry license.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"Gem name"
// @Param			version		path	string	true	"Version to remove"
// @Param			platform	query	string	false	"Platform of the gem, ruby when omitted"
// @Success		200	{object}	RubyGemsAdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, gem or published version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/rubygems-gems/{name}/{version} [delete]
func (e *Handler) removeVersionHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedRubyGemsRegistry(c, regs, "rubygems version remove", false)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		pkg, v, err := e.Store.RemoveVersion(c.Request.Context(), reg.TenantID, reg.ID, c.Param("name"), c.Param("version"), c.Query("platform"), principalActor(principal), removedByAdmin)
		if err != nil {
			writeAdminError(c, err, "remove rubygems version")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: pkg.Name, Version: versionToken(v), Outcome: hosted.OutcomeSuccess,
			Detail: "scope=version state=removed via=admin",
		})
		c.JSON(http.StatusOK, AdminResult{Name: pkg.Name, State: rubygemspackage.StateRemoved, Versions: []string{versionToken(v)}})
	}
}

// @Summary		Remove every version of a hosted RubyGems gem
// @Description	Requires the `rubygems:delete` permission on `tenant_id`. Soft-removes every
// @Description	published version of the gem, on every platform, as removing each one would. The gem
// @Description	keeps its name in the registry, so new versions can be pushed at once; the removed
// @Description	versions can never be pushed again. Not gated on the hosted-registry license.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"Gem name"
// @Success		200	{object}	RubyGemsAdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, gem or published version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/rubygems-gems/{name} [delete]
func (e *Handler) removeGemHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedRubyGemsRegistry(c, regs, "rubygems gem remove", false)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		pkg, removed, err := e.Store.RemovePackage(c.Request.Context(), reg.TenantID, reg.ID, c.Param("name"), principalActor(principal), removedByAdmin)
		if err != nil {
			writeAdminError(c, err, "remove rubygems gem")
			return
		}
		versions := versionNames(removed)
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: pkg.Name, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=package state=removed via=admin versions=" + quoteList(versions),
		})
		c.JSON(http.StatusOK, AdminResult{Name: pkg.Name, State: rubygemspackage.StateRemoved, Versions: versions})
	}
}

// @Summary		Restore a removed version of a hosted RubyGems gem
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed version
// @Description	back within the registry's `retention_days` of its removal, whether `gem yank` or an
// @Description	administrator removed it: it downloads again, appears in the info document and
// @Description	loses its "-" in `versions`, and its removal tombstone is cleared. A version past its
// @Description	retention, or purged, is a 409. Allowed whatever the license state.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"Gem name"
// @Param			version		path	string	true	"Version to restore"
// @Param			platform	query	string	false	"Platform of the gem, ruby when omitted"
// @Success		200	{object}	RubyGemsAdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, gem or version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, or the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/rubygems-gems/{name}/{version}/restore [post]
func (e *Handler) restoreVersionHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedRubyGemsRegistry(c, regs, "rubygems version restore", false)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
		pkg, v, err := e.Store.RestoreVersion(c.Request.Context(), reg.TenantID, reg.ID, c.Param("name"), c.Param("version"), c.Query("platform"), cutoff)
		if err != nil {
			writeAdminError(c, err, "restore rubygems version")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: pkg.Name, Version: versionToken(v), Outcome: hosted.OutcomeSuccess,
			Detail: "via=admin",
		})
		c.JSON(http.StatusOK, AdminResult{Name: pkg.Name, State: rubygemspackage.StateReady, Versions: []string{versionToken(v)}})
	}
}

// @Summary		Purge a removed version of a hosted RubyGems gem
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: marks
// @Description	the removed version purged and deletes its `.gem` from storage, unless another
// @Description	version still references the same content. A permanent purged tombstone stays, so the
// @Description	version can never be pushed again, and the version stays marked "-" in `versions`.
// @Description	The version must be removed first (a published version is a 409). Purging a purged
// @Description	version repeats the delete, so a purge that failed part-way can be retried. Allowed
// @Description	whatever the license state.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"Gem name"
// @Param			version		path	string	true	"Version to purge"
// @Param			platform	query	string	false	"Platform of the gem, ruby when omitted"
// @Success		200	{object}	RubyGemsAdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, gem or version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the version is not removed, or the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/rubygems-gems/{name}/{version}/purge [post]
func (e *Handler) purgeVersionHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedRubyGemsRegistry(c, regs, "rubygems version purge", true)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		pkg, v, err := e.Store.PurgeVersion(c.Request.Context(), reg.TenantID, reg.ID, c.Param("name"), c.Param("version"), c.Query("platform"), principalActor(principal), e.deleteBlobs(reg))
		if err != nil {
			writeAdminError(c, err, "purge rubygems version")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: pkg.Name, Version: versionToken(v), Outcome: hosted.OutcomeSuccess,
			Detail: "scope=version via=admin",
		})
		c.JSON(http.StatusOK, AdminResult{Name: pkg.Name, State: rubygemspackage.StatePurged, Versions: []string{versionToken(v)}})
	}
}

// @Summary		Purge the removed versions of a hosted RubyGems gem
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Purges every removed
// @Description	version of the gem, on every platform, as purging each one would. Every version must
// @Description	be removed first: a gem with a published version is a 409. Allowed whatever the
// @Description	license state.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"Gem name"
// @Success		200	{object}	RubyGemsAdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or gem"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: a version is still published, or the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/rubygems-gems/{name}/purge [post]
func (e *Handler) purgeGemHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedRubyGemsRegistry(c, regs, "rubygems gem purge", true)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		pkg, purged, err := e.Store.PurgePackage(c.Request.Context(), reg.TenantID, reg.ID, c.Param("name"), principalActor(principal), e.deleteBlobs(reg))
		if err != nil {
			writeAdminError(c, err, "purge rubygems gem")
			return
		}
		versions := versionNames(purged)
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: pkg.Name, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=package via=admin versions=" + quoteList(versions),
		})
		c.JSON(http.StatusOK, AdminResult{Name: pkg.Name, State: rubygemspackage.StatePurged, Versions: versions})
	}
}

// AllVersionsPurged implements reservations.PurgeChecker for RubyGems: true
// when every version of the gem, in every hosted RubyGems registry of the
// tenant, is purged.
func (e *Handler) AllVersionsPurged(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	if ecosystem != registries.RubyGems {
		return false, nil
	}
	return e.Store.AllVersionsPurged(ctx, tenantID, name)
}
