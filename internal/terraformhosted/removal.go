package terraformhosted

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
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// AdminResult is what an administrator's removal, restore or purge of hosted
// Terraform content did.
type AdminResult struct {
	// Name is the module (namespace/name/system) or provider (namespace/type)
	// the call acted on.
	Name string `json:"name"`
	// State is the state the listed versions are in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Versions are the versions the call acted on, as they were first uploaded.
	Versions []string `json:"versions"`
} //@name TerraformAdminResult

// ModuleAdminRequest is the body of the module removal, restore and purge
// calls.
type ModuleAdminRequest struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	// System is the module's target provider, such as "aws".
	System string `json:"system"`
	// Version is one version in any spelling of it (a leading "v" and build
	// metadata are ignored). Remove and purge act on the whole module when it
	// is empty; restore requires it.
	Version string `json:"version,omitempty"`
	// Reason is recorded on the removal tombstone.
	Reason string `json:"reason,omitempty"`
} //@name TerraformModuleAdminRequest

// ProviderAdminRequest is the body of the provider removal, restore and purge
// calls.
type ProviderAdminRequest struct {
	Namespace string `json:"namespace"`
	// Type is the provider's type, such as "aws".
	Type string `json:"type"`
	// Version is one version in any spelling of it. A version is removed with
	// every platform it holds. Remove and purge act on the whole provider when
	// it is empty; restore requires it.
	Version string `json:"version,omitempty"`
	// Reason is recorded on the removal tombstone.
	Reason string `json:"reason,omitempty"`
} //@name TerraformProviderAdminRequest

// registerRemovalRoutes registers the admin-API endpoints that remove, restore
// and purge hosted Terraform content. Removal needs terraform:delete, restore registries:admin, purge
// registries:hard_delete. The registry protocols have no removal, so this is
// the only way to take a release away.
func (e *Handler) registerRemovalRoutes(group *gin.RouterGroup, regs RegistryLookup) {
	remove := api.RequireAdminPermission(rbac.PermissionTerraformDelete)
	restore := api.RequireAdminPermission(rbac.PermissionRegistriesAdmin)
	purge := api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete)
	group.POST("/terraform-modules/remove", remove, e.removeModuleHandler(regs))
	group.POST("/terraform-modules/restore", restore, e.restoreModuleHandler(regs))
	group.POST("/terraform-modules/purge", purge, e.purgeModuleHandler(regs))
	group.POST("/terraform-providers/remove", remove, e.removeProviderHandler(regs))
	group.POST("/terraform-providers/restore", restore, e.restoreProviderHandler(regs))
	group.POST("/terraform-providers/purge", purge, e.purgeProviderHandler(regs))
}

// bindAdmin loads the registry of an admin call and binds its JSON body into
// req. It writes the error response and returns false when the call cannot go
// on.
func bindAdmin(c *gin.Context, regs RegistryLookup, includeRemoved bool, req any) (registries.Registry, bool) {
	reg, ok := hostedTerraformRegistry(c, regs, "modules and providers", includeRemoved)
	if !ok {
		return reg, false
	}
	if !api.BindJSON(c, req) {
		return reg, false
	}
	return reg, true
}

// invalid answers a 422 for a field of an admin body.
func invalid(c *gin.Context, field, message string) {
	api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, field+" "+message,
		api.FieldError{Field: field, Message: message})
}

// validAddress checks the address fields of an admin body, lowercasing them
// as uploads do.
func validAddress(c *gin.Context, fields map[string]*string) bool {
	for _, field := range []string{"namespace", "name", "system", "type"} {
		value, ok := fields[field]
		if !ok {
			continue
		}
		*value = strings.ToLower(strings.TrimSpace(*value))
		if !addressPattern.MatchString(*value) {
			invalid(c, field, "must be letters and digits with - and _ inside, at most 64 characters")
			return false
		}
	}
	return true
}

// validVersion checks the version of an admin body.
func validVersion(c *gin.Context, version string, required bool) bool {
	if version == "" {
		if required {
			invalid(c, "version", "is required")
			return false
		}
		return true
	}
	if _, err := terraformpackage.VersionKey(version); err != nil {
		invalid(c, "version", "must be a semantic version such as 1.2.3")
		return false
	}
	return true
}

// writeAdminError maps the package stores' errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, terraformpackage.ErrNotFound):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such module, provider or version")
	case errors.Is(err, terraformpackage.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the content is not removed; remove it first (restore and purge need removed content)")
	case errors.Is(err, terraformpackage.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the version was purged; its content is gone and it cannot be restored")
	case errors.Is(err, terraformpackage.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed version has ended; it can no longer be restored")
	default:
		api.WriteInternalError(c, err, what)
	}
}

func quoteList(items []string) string { return strconv.Quote(strings.Join(items, ",")) }

func moduleVersionNames(versions []terraformpackage.Version) []string {
	names := make([]string, 0, len(versions))
	for _, v := range versions {
		if !slices.Contains(names, v.Version) {
			names = append(names, v.Version)
		}
	}
	slices.Sort(names)
	return names
}

func providerVersionNames(versions []terraformpackage.ProviderVersion) []string {
	names := make([]string, 0, len(versions))
	for _, v := range versions {
		if !slices.Contains(names, v.Version) {
			names = append(names, v.Version)
		}
	}
	slices.Sort(names)
	return names
}

// deleteBlobs deletes objects of the registry's tenant storage, for a purge.
func (e *Handler) deleteBlobs(reg registries.Registry, ecosystem string) func(ctx context.Context, keys []string) error {
	owner := auth.Principal{TenantID: reg.TenantID}
	return func(ctx context.Context, keys []string) error {
		for _, key := range keys {
			art := registry.Artifact{Ecosystem: ecosystem, StorageKey: key}
			if err := e.Gateway.DeleteDirect(ctx, owner, art); err != nil {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
		return nil
	}
}

const removedByAdmin = "removed by an administrator"

func scopeOf(version string) string {
	if version == "" {
		return "package"
	}
	return "version"
}

// reportRemoved, reportRestored and reportPurged audit an administrator's
// change through the governance seam.
func (e *Handler) reportRemoved(c *gin.Context, reg registries.Registry, name, version string, versions []string) {
	e.report(c.Request.Context(), reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventDelete, Name: name, Outcome: hosted.OutcomeSuccess,
		Detail: "scope=" + scopeOf(version) + " state=removed via=admin versions=" + quoteList(versions),
	})
}

func (e *Handler) reportRestored(c *gin.Context, reg registries.Registry, name, version string) {
	e.report(c.Request.Context(), reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: name, Version: version, Outcome: hosted.OutcomeSuccess,
		Detail: "via=admin",
	})
}

func (e *Handler) reportPurged(c *gin.Context, reg registries.Registry, name, version string, versions []string) {
	e.report(c.Request.Context(), reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: name, Outcome: hosted.OutcomeSuccess,
		Detail: "scope=" + scopeOf(version) + " via=admin versions=" + quoteList(versions),
	})
}

// moduleTarget binds and validates the body of a module admin call.
func moduleTarget(c *gin.Context, regs RegistryLookup, includeRemoved, needVersion bool) (reg registries.Registry, req ModuleAdminRequest, ok bool) {
	reg, ok = bindAdmin(c, regs, includeRemoved, &req)
	if !ok {
		return reg, req, false
	}
	if !validAddress(c, map[string]*string{"namespace": &req.Namespace, "name": &req.Name, "system": &req.System}) ||
		!validVersion(c, req.Version, needVersion) {
		return reg, req, false
	}
	return reg, req, true
}

// providerTarget binds and validates the body of a provider admin call.
func providerTarget(c *gin.Context, regs RegistryLookup, includeRemoved, needVersion bool) (reg registries.Registry, req ProviderAdminRequest, ok bool) {
	reg, ok = bindAdmin(c, regs, includeRemoved, &req)
	if !ok {
		return reg, req, false
	}
	if !validAddress(c, map[string]*string{"namespace": &req.Namespace, "type": &req.Type}) ||
		!validVersion(c, req.Version, needVersion) {
		return reg, req, false
	}
	return reg, req, true
}

// @Summary		Remove a Terraform module version from a hosted registry
// @Description	Requires the `terraform:delete` permission on `tenant_id`. Soft-removes one version
// @Description	(any spelling of it) or, when `version` is empty, every published version of the
// @Description	module. The version leaves the version list and its download and archive answer 404
// @Description	at once, including links already issued; a removed version never reaches a mirror.
// @Description	The module address and canonical version are tombstoned for good, so the same
// @Description	version cannot be uploaded again, with or without build metadata. The archive is
// @Description	kept until it is purged, so the version can be restored within the registry's
// @Description	`retention_days`. Removing every version keeps the module with the registry.
// @Description	A configuration that already installed the
// @Description	module keeps its `.terraform` copy and a lock file pins no module, so the next
// @Description	`terraform init` fails for a pinned version.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Terraform registry ID"
// @Param			body		body	ModuleAdminRequest	true	"Module, optional version, optional reason"
// @Success		200	{object}	TerraformAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, module or published version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid address or version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-modules/remove [post]
func (e *Handler) removeModuleHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := moduleTarget(c, regs, false, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		by := principalActor(api.PrincipalFrom(c))
		reason := req.Reason
		if reason == "" {
			reason = removedByAdmin
		}
		var removed []terraformpackage.Version
		var err error
		if req.Version == "" {
			_, removed, err = e.Store.RemovePackage(ctx, reg.TenantID, reg.ID, req.Namespace, req.Name, req.System, by, reason)
		} else {
			var v terraformpackage.Version
			_, v, err = e.Store.RemoveVersion(ctx, reg.TenantID, reg.ID, req.Namespace, req.Name, req.System, req.Version, by, reason)
			removed = []terraformpackage.Version{v}
		}
		if err != nil {
			writeAdminError(c, err, "remove terraform module")
			return
		}
		e.uncatalogModules(ctx, reg, req.Namespace, req.Name, req.System, removed)
		name := terraformpackage.ModuleName(req.Namespace, req.Name, req.System)
		versions := moduleVersionNames(removed)
		e.reportRemoved(c, reg, name, req.Version, versions)
		c.JSON(http.StatusOK, AdminResult{Name: name, State: terraformpackage.StateRemoved, Versions: versions})
	}
}

// @Summary		Restore a removed Terraform module version
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed version
// @Description	back within the registry's `retention_days` of its removal: it is listed and served
// @Description	again and its removal tombstone is cleared. A version past its retention, or purged,
// @Description	is a 409.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Terraform registry ID"
// @Param			body		body	ModuleAdminRequest	true	"Module and version"
// @Success		200	{object}	TerraformAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, module or version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid address or missing version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-modules/restore [post]
func (e *Handler) restoreModuleHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := moduleTarget(c, regs, false, true)
		if !ok {
			return
		}
		cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
		ctx := c.Request.Context()
		_, v, err := e.Store.RestoreVersion(ctx, reg.TenantID, reg.ID, req.Namespace, req.Name, req.System, req.Version, cutoff)
		if err != nil {
			writeAdminError(c, err, "restore terraform module version")
			return
		}
		e.catalog(ctx, reg, moduleFiles(reg, req.Namespace, req.Name, req.System, v))
		name := terraformpackage.ModuleName(req.Namespace, req.Name, req.System)
		e.reportRestored(c, reg, name, v.Version)
		c.JSON(http.StatusOK, AdminResult{Name: name, State: terraformpackage.StateReady, Versions: []string{v.Version}})
	}
}

// @Summary		Purge removed Terraform module content
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: marks
// @Description	one removed version (or every removed version of the module when `version` is
// @Description	empty) purged and deletes its archive from storage, unless another version still
// @Description	references the same content. A permanent purged tombstone stays, so the version can
// @Description	never be uploaded again, and a purged version cannot be restored. The content must
// @Description	be removed first (a published version is a 409). Purging purged content repeats the
// @Description	delete, so a purge that failed part-way can be retried. Allowed
// @Description	on a removed registry.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Terraform registry ID"
// @Param			body		body	ModuleAdminRequest	true	"Module and optional version"
// @Success		200	{object}	TerraformAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, module or removed version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the content is not removed, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid address or version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-modules/purge [post]
func (e *Handler) purgeModuleHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := moduleTarget(c, regs, true, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		by := principalActor(api.PrincipalFrom(c))
		del := e.deleteBlobs(reg, catalogEcosystem)
		var purged []terraformpackage.Version
		var err error
		if req.Version == "" {
			_, purged, err = e.Store.PurgePackage(ctx, reg.TenantID, reg.ID, req.Namespace, req.Name, req.System, by, del)
		} else {
			var v terraformpackage.Version
			_, v, err = e.Store.PurgeVersion(ctx, reg.TenantID, reg.ID, req.Namespace, req.Name, req.System, req.Version, by, del)
			purged = []terraformpackage.Version{v}
		}
		if err != nil {
			writeAdminError(c, err, "purge terraform module")
			return
		}
		e.uncatalogModules(ctx, reg, req.Namespace, req.Name, req.System, purged)
		name := terraformpackage.ModuleName(req.Namespace, req.Name, req.System)
		versions := moduleVersionNames(purged)
		e.reportPurged(c, reg, name, req.Version, versions)
		c.JSON(http.StatusOK, AdminResult{Name: name, State: terraformpackage.StatePurged, Versions: versions})
	}
}

// @Summary		Remove a Terraform provider version from a hosted registry
// @Description	Requires the `terraform:delete` permission on `tenant_id`. Soft-removes one version
// @Description	with every platform it holds (any spelling of the version) or, when `version` is
// @Description	empty, every published version of the provider. The version leaves the version
// @Description	list and its download metadata, zips, SHA256SUMS and signature answer 404 at once,
// @Description	including links already issued; a removed version never reaches a mirror. The
// @Description	provider and canonical version are tombstoned for good, so the same version cannot
// @Description	be uploaded again. The content is kept until it is purged, so the version can be
// @Description	restored within the registry's `retention_days`. A lock file that pins the version fails its next `terraform init` unless the
// @Description	provider is already in the plugin cache.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Terraform registry ID"
// @Param			body		body	ProviderAdminRequest	true	"Provider, optional version, optional reason"
// @Success		200	{object}	TerraformAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, provider or published version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid address or version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-providers/remove [post]
func (e *Handler) removeProviderHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := providerTarget(c, regs, false, false)
		if !ok {
			return
		}
		if e.Providers == nil {
			writeAdminError(c, terraformpackage.ErrNotFound, "remove terraform provider")
			return
		}
		ctx := c.Request.Context()
		by := principalActor(api.PrincipalFrom(c))
		reason := req.Reason
		if reason == "" {
			reason = removedByAdmin
		}
		var removed []terraformpackage.ProviderVersion
		var err error
		if req.Version == "" {
			_, removed, err = e.Providers.RemoveProvider(ctx, reg.TenantID, reg.ID, req.Namespace, req.Type, by, reason)
		} else {
			var v terraformpackage.ProviderVersion
			_, v, err = e.Providers.RemoveProviderVersion(ctx, reg.TenantID, reg.ID, req.Namespace, req.Type, req.Version, by, reason)
			removed = []terraformpackage.ProviderVersion{v}
		}
		if err != nil {
			writeAdminError(c, err, "remove terraform provider")
			return
		}
		e.uncatalogProviders(ctx, reg, req.Namespace, req.Type, removed)
		name := terraformpackage.ProviderName(req.Namespace, req.Type)
		versions := providerVersionNames(removed)
		e.reportRemoved(c, reg, name, req.Version, versions)
		c.JSON(http.StatusOK, AdminResult{Name: name, State: terraformpackage.StateRemoved, Versions: versions})
	}
}

// @Summary		Restore a removed Terraform provider version
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed version
// @Description	back within the registry's `retention_days` of its removal: it is listed and served
// @Description	again with every platform and its removal tombstone is cleared. A version past its
// @Description	retention, or purged, is a 409.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Terraform registry ID"
// @Param			body		body	ProviderAdminRequest	true	"Provider and version"
// @Success		200	{object}	TerraformAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, provider or version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid address or missing version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-providers/restore [post]
func (e *Handler) restoreProviderHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := providerTarget(c, regs, false, true)
		if !ok {
			return
		}
		if e.Providers == nil {
			writeAdminError(c, terraformpackage.ErrNotFound, "restore terraform provider version")
			return
		}
		cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
		ctx := c.Request.Context()
		_, v, err := e.Providers.RestoreProviderVersion(ctx, reg.TenantID, reg.ID, req.Namespace, req.Type, req.Version, cutoff)
		if err != nil {
			writeAdminError(c, err, "restore terraform provider version")
			return
		}
		e.catalog(ctx, reg, providerFiles(reg, req.Namespace, req.Type, v))
		name := terraformpackage.ProviderName(req.Namespace, req.Type)
		e.reportRestored(c, reg, name, v.Version)
		c.JSON(http.StatusOK, AdminResult{Name: name, State: terraformpackage.StateReady, Versions: []string{v.Version}})
	}
}

// @Summary		Purge removed Terraform provider content
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: marks
// @Description	one removed version (or every removed version of the provider when `version` is
// @Description	empty) purged and deletes its zips, SHA256SUMS and signature from storage, unless
// @Description	another version still references the same content. A permanent purged tombstone
// @Description	stays, so the version can never be uploaded again, and a purged version cannot be
// @Description	restored. The content must be removed first (a published version is a 409).
// @Description	Purging purged content repeats the delete, so a purge that failed part-way can be
// @Description	retried. Allowed on a removed registry.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Terraform registry ID"
// @Param			body		body	ProviderAdminRequest	true	"Provider and optional version"
// @Success		200	{object}	TerraformAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, provider or removed version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the content is not removed, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid address or version"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-providers/purge [post]
func (e *Handler) purgeProviderHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := providerTarget(c, regs, true, false)
		if !ok {
			return
		}
		if e.Providers == nil {
			writeAdminError(c, terraformpackage.ErrNotFound, "purge terraform provider")
			return
		}
		ctx := c.Request.Context()
		by := principalActor(api.PrincipalFrom(c))
		del := e.deleteBlobs(reg, catalogEcosystem)
		var purged []terraformpackage.ProviderVersion
		var err error
		if req.Version == "" {
			_, purged, err = e.Providers.PurgeProvider(ctx, reg.TenantID, reg.ID, req.Namespace, req.Type, by, del)
		} else {
			var v terraformpackage.ProviderVersion
			_, v, err = e.Providers.PurgeProviderVersion(ctx, reg.TenantID, reg.ID, req.Namespace, req.Type, req.Version, by, del)
			purged = []terraformpackage.ProviderVersion{v}
		}
		if err != nil {
			writeAdminError(c, err, "purge terraform provider")
			return
		}
		e.uncatalogProviders(ctx, reg, req.Namespace, req.Type, purged)
		name := terraformpackage.ProviderName(req.Namespace, req.Type)
		versions := providerVersionNames(purged)
		e.reportPurged(c, reg, name, req.Version, versions)
		c.JSON(http.StatusOK, AdminResult{Name: name, State: terraformpackage.StatePurged, Versions: versions})
	}
}

// AllVersionsPurged implements reservations.PurgeChecker for Terraform: true
// when every version of the module (namespace/name/system) or provider
// (namespace/type) named, in every hosted Terraform registry of the tenant,
// is purged.
func (e *Handler) AllVersionsPurged(ctx context.Context, tenantID string, eco ecosystem.Ecosystem, name string) (bool, error) {
	if eco != ecosystem.Terraform {
		return false, nil
	}
	parts := strings.Split(strings.ToLower(name), "/")
	switch len(parts) {
	case 3:
		return e.Store.AllVersionsPurged(ctx, tenantID, parts[0], parts[1], parts[2])
	case 2:
		if e.Providers == nil {
			return true, nil
		}
		return e.Providers.AllVersionsPurged(ctx, tenantID, parts[0], parts[1])
	}
	return false, nil
}
