package apthosted

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+$`)
	archPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

// AdminResult is what an administrator's removal, restore or purge of a
// hosted apt package did.
type AdminResult struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Arch    string `json:"arch"`
	// Filename is the name the package is served under.
	Filename string `json:"filename"`
	// State is the state the package is in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Warnings say what the call did not change yet. A registry with tenant
	// signing keeps serving its signed Release files until the tenant signs
	// the new snapshot.
	Warnings []string `json:"warnings,omitempty"`
} //@name AptAdminResult

// adminRequest is the body of the removal, restore and purge calls.
type adminRequest struct {
	// Name is the package name.
	Name string `json:"name"`
	// Version is the Version field of the package as written, with its epoch
	// if it has one; spelling variants of one version name the same package.
	Version string `json:"version"`
	Arch    string `json:"arch"`
	// Reason is recorded on the removal tombstone.
	Reason string `json:"reason,omitempty"`
} //@name AptAdminRequest

// registerRemovalRoutes registers the admin-API endpoints that remove,
// restore and purge a hosted apt package. None of them checks the license: a
// lapsed organization can still remove, restore and purge what it uploaded.
// Removal needs apt:delete, restore registries:admin, purge
// registries:hard_delete.
func (h *Handler) registerRemovalRoutes(packages *gin.RouterGroup, regs RegistryLookup) {
	remove := api.RequireAdminPermission(rbac.PermissionAptDelete)
	restore := api.RequireAdminPermission(rbac.PermissionRegistriesAdmin)
	purge := api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete)
	packages.POST("/remove", remove, h.removeHandler(regs))
	packages.POST("/restore", restore, h.restoreHandler(regs))
	packages.POST("/purge", purge, h.purgeHandler(regs))
}

// adminTarget loads the registry of an admin call and binds its body. It
// writes the error response and returns false when the call cannot go on.
func adminTarget(c *gin.Context, regs RegistryLookup, includeRemoved bool) (reg registries.Registry, req adminRequest, ok bool) {
	reg, ok = hostedAptRegistry(c, regs, includeRemoved)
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
	switch {
	case !namePattern.MatchString(req.Name):
		invalid("name", "must be a Debian package name")
	case req.Version == "":
		invalid("version", "is required")
	case !archPattern.MatchString(req.Arch):
		invalid("arch", "must be an architecture such as amd64 or all")
	default:
		if _, err := aptpackage.VersionKey(req.Version, req.Arch); err != nil {
			invalid("version", "must be a valid Debian version")
			return reg, req, false
		}
		return reg, req, true
	}
	return reg, req, false
}

func (r adminRequest) ref() aptpackage.Ref {
	return aptpackage.Ref{Name: r.Name, Version: r.Version, Arch: r.Arch}
}

// writeAdminError maps the package store's errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, aptpackage.ErrNotFound):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such package")
	case errors.Is(err, aptpackage.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the package is not removed; remove it first (restore and purge need a removed package)")
	case errors.Is(err, aptpackage.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the package was purged; its file is gone and it cannot be restored")
	case errors.Is(err, aptpackage.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed package has ended; it can no longer be restored")
	default:
		api.WriteInternalError(c, err, what)
	}
}

// deleteBlobs deletes objects of the registry's tenant storage, for a purge.
func (h *Handler) deleteBlobs(reg registries.Registry) func(ctx context.Context, keys []string) error {
	owner := auth.Principal{TenantID: reg.TenantID}
	return func(ctx context.Context, keys []string) error {
		for _, key := range keys {
			art := registry.Artifact{Ecosystem: aptPublishedEcosystem, StorageKey: key}
			if err := h.Gateway.DeleteDirect(ctx, owner, art); err != nil {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
		return nil
	}
}

// versionLabel is version/arch, how the audit line spells a package's version.
func versionLabel(p aptpackage.Package) string { return p.Version + "/" + p.Arch }

func adminResult(p aptpackage.Package) AdminResult {
	return AdminResult{Name: p.Name, Version: p.Version, Arch: p.Arch, Filename: p.FileName(), State: p.State()}
}

// regenerateAfterChange brings the registry's suites up to a removal or
// restore. A failure is not the caller's: the change is stored, and the next
// read of a suite, or the next fetch of its pending Release file,
// regenerates. It returns the warnings the response carries.
func (h *Handler) regenerateAfterChange(ctx context.Context, reg registries.Registry, signedNote string) []string {
	var warnings []string
	suites, err := h.Store.ListSuites(ctx, reg.TenantID, reg.ID)
	for _, s := range suites {
		if rerr := h.regenerate(ctx, reg, s.Name); rerr != nil && err == nil {
			err = rerr
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "apt index regeneration failed", "registry_id", reg.ID, "err", err)
		warnings = append(warnings, "the indexes could not be regenerated now; they are regenerated on the next read or change")
	}
	if registries.AptSigning(reg.Settings) == registries.SigningTenant {
		warnings = append(warnings, signedNote)
	}
	return warnings
}

const removedByAdmin = "removed by an administrator"

// @Summary		Remove an apt package from a hosted registry
// @Description	Requires the `apt:delete` permission on `tenant_id`. Soft-removes the
// @Description	package named by `name`, `version` (as written, with its epoch) and `arch`. The
// @Description	package leaves every suite that listed it, so the next `Release` snapshot has
// @Description	an index without it, and its `.deb` answers 404 at once. A removed package never
// @Description	reaches a mirror, and the same name, version and architecture is tombstoned for
// @Description	good, so it cannot be uploaded again. The file is kept until it is purged, so the
// @Description	package can be restored within the registry's `retention_days`. A package that a
// @Description	newer version superseded is not removed by that, and removing the newest version
// @Description	does not list the older ones again. Allowed whatever the license state. A client
// @Description	that fetched the index before the removal gets a 404 for the file until it runs
// @Description	`apt update`. A registry with tenant signing keeps serving its last signed
// @Description	`Release`, which still lists the package, until the tenant signs the new snapshot.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package to remove"
// @Success		200	{object}	AptAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or published package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package reference"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apt-packages/remove [post]
func (h *Handler) removeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := adminTarget(c, regs, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		reason := req.Reason
		if reason == "" {
			reason = removedByAdmin
		}
		p, err := h.Store.RemovePackage(ctx, reg.TenantID, reg.ID, req.ref(), principalActor(principal), reason)
		if err != nil {
			writeAdminError(c, err, "remove apt package")
			return
		}
		h.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: p.Name, Version: versionLabel(p), Outcome: hosted.OutcomeSuccess,
			Detail: "state=removed via=admin",
		})
		res := adminResult(p)
		res.Warnings = h.regenerateAfterChange(ctx, reg,
			"the signed Release still lists this package until a new snapshot is signed; its file is gone, so installing it fails until then")
		c.JSON(http.StatusOK, res)
	}
}

// @Summary		Restore a removed apt package
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed
// @Description	package back within the registry's `retention_days` of its removal: the `.deb`
// @Description	is served again, the suites that listed it list it again in a new snapshot whose
// @Description	`Date` is later than the one before, and its removal tombstone is cleared. If a
// @Description	suite lists a newer version of the package by then, the restored version is
// @Description	served but not listed there, and an older listed version is superseded by it. A
// @Description	package past its retention, or purged, is a 409. Allowed whatever the license
// @Description	state. With tenant signing the suite lists it again only once the tenant signs
// @Description	the new snapshot.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package to restore"
// @Success		200	{object}	AptAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package reference"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apt-packages/restore [post]
func (h *Handler) restoreHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := adminTarget(c, regs, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
		p, err := h.Store.RestorePackage(ctx, reg.TenantID, reg.ID, req.ref(), cutoff)
		if err != nil {
			writeAdminError(c, err, "restore apt package")
			return
		}
		h.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: p.Name, Version: versionLabel(p), Outcome: hosted.OutcomeSuccess,
			Detail: "via=admin",
		})
		res := adminResult(p)
		res.Warnings = h.regenerateAfterChange(ctx, reg,
			"the suites list this package again only once a new snapshot is signed; its file is served already")
		c.JSON(http.StatusOK, res)
	}
}

// @Summary		Purge a removed apt package
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible:
// @Description	marks the removed package purged and deletes its `.deb` from storage, unless
// @Description	another package that is not purged has the same content. A permanent purged
// @Description	tombstone stays, so the same name, version and architecture can never be uploaded
// @Description	again, and a purged package cannot be restored. The package must be removed first
// @Description	(a published package is a 409). Purging a purged package repeats the delete, so a
// @Description	purge that failed part-way can be retried. Allowed whatever the license state, and
// @Description	on a removed registry.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package to purge"
// @Success		200	{object}	AptAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or removed package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the package is not removed, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package reference"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apt-packages/purge [post]
func (h *Handler) purgeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := adminTarget(c, regs, true)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		p, err := h.Store.PurgePackage(ctx, reg.TenantID, reg.ID, req.ref(), principalActor(principal), h.deleteBlobs(reg))
		if err != nil {
			writeAdminError(c, err, "purge apt package")
			return
		}
		h.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: p.Name, Version: versionLabel(p), Outcome: hosted.OutcomeSuccess,
			Detail: "via=admin",
		})
		c.JSON(http.StatusOK, adminResult(p))
	}
}
