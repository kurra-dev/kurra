package rpmhosted

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// AdminResult is what an administrator's removal, restore or purge of a
// hosted RPM package did.
type AdminResult struct {
	Name    string `json:"name"`
	Epoch   int    `json:"epoch"`
	Version string `json:"version"`
	Release string `json:"release"`
	Arch    string `json:"arch"`
	// Filename is the name the package is served under.
	Filename string `json:"filename"`
	// State is the state the package is in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Warnings say what the call did not change yet. A registry with tenant
	// signing keeps serving its signed repodata until the tenant signs the
	// new snapshot.
	Warnings []string `json:"warnings,omitempty"`
} //@name RPMAdminResult

// adminRequest is the body of the removal, restore and purge calls.
type adminRequest struct {
	// Name is the package name (case matters).
	Name string `json:"name"`
	// Epoch is the package's epoch; 0 when left out. The epoch is not part of
	// the file name, so the package is found by name, version, release and
	// architecture, and the call is refused when its stored epoch differs.
	Epoch int `json:"epoch"`
	// Version and Release are matched in their canonical form: "1.02" and
	// "1.2" are one version.
	Version string `json:"version"`
	Release string `json:"release"`
	Arch    string `json:"arch"`
	// Reason is recorded on the removal tombstone.
	Reason string `json:"reason"`
} //@name RPMAdminRequest

// registerRemovalRoutes registers the admin-API endpoints that remove,
// restore and purge a hosted RPM package, next to the upload. None of them
// checks the license: a lapsed organization can still remove, restore and
// purge what it uploaded. Removal needs rpm:delete, restore registries:admin,
// purge registries:hard_delete.
func (h *Handler) registerRemovalRoutes(packages *gin.RouterGroup, regs RegistryLookup) {
	remove := api.RequireAdminPermission(rbac.PermissionRPMDelete)
	restore := api.RequireAdminPermission(rbac.PermissionRegistriesAdmin)
	purge := api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete)
	packages.POST("/remove", remove, h.removeHandler(regs))
	packages.POST("/restore", restore, h.restoreHandler(regs))
	packages.POST("/purge", purge, h.purgeHandler(regs))
}

// adminTarget loads the registry of an admin call and binds its body. It
// writes the error response and returns false when the call cannot go on.
func adminTarget(c *gin.Context, regs RegistryLookup, includeRemoved bool) (reg registries.Registry, req adminRequest, ok bool) {
	reg, ok = hostedRPMRegistry(c, regs, includeRemoved)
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
		invalid("name", "must be an rpm package name")
	case req.Epoch < 0:
		invalid("epoch", "must not be negative")
	case req.Version == "":
		invalid("version", "is required")
	case req.Release == "":
		invalid("release", "is required")
	case !archPattern.MatchString(req.Arch):
		invalid("arch", "must be an architecture such as x86_64 or noarch")
	default:
		if _, err := rpmpackage.VersionKey(req.Version, req.Release, req.Arch); err != nil {
			invalid("version", "and release must be a valid rpm version and release")
			return reg, req, false
		}
		return reg, req, true
	}
	return reg, req, false
}

func (r adminRequest) ref() rpmpackage.Ref {
	return rpmpackage.Ref{Name: r.Name, Epoch: r.Epoch, Version: r.Version, Release: r.Release, Arch: r.Arch}
}

// writeAdminError maps the package store's errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, rpmpackage.ErrNotFound):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such package")
	case errors.Is(err, rpmpackage.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the package is not removed; remove it first (restore and purge need a removed package)")
	case errors.Is(err, rpmpackage.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the package was purged; its file is gone and it cannot be restored")
	case errors.Is(err, rpmpackage.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed package has ended; it can no longer be restored")
	default:
		api.WriteInternalError(c, err, what)
	}
}

func principalActor(p auth.Principal) string {
	if p.UserID != "" {
		return p.UserID
	}
	if p.TokenID != "" {
		return "token:" + p.TokenID
	}
	return ""
}

// auditText bounds text the caller supplied before it reaches the audit line.
func auditText(s string) string {
	const limit = 256
	if len(s) > limit {
		return s[:limit]
	}
	return s
}

// report records ev through the governance seam. An audit failure is logged:
// it cannot undo the write that already happened.
func (h *Handler) report(ctx context.Context, reg registries.Registry, p auth.Principal, ev hosted.Event) {
	if h.Governance == nil {
		return
	}
	ev.Registry = reg
	ev.Actor = principalActor(p)
	ev.OrganizationID = p.OrganizationID
	ev.Name = auditText(ev.Name)
	ev.Version = auditText(ev.Version)
	if err := h.Governance.Report(context.WithoutCancel(ctx), ev); err != nil {
		slog.WarnContext(ctx, "rpm hosted audit record failed", "kind", string(ev.Kind), "name", ev.Name, "err", err)
	}
}

// deleteBlobs deletes objects of the registry's tenant storage, for a purge.
func (h *Handler) deleteBlobs(reg registries.Registry) func(ctx context.Context, keys []string) error {
	owner := auth.Principal{TenantID: reg.TenantID}
	return func(ctx context.Context, keys []string) error {
		for _, key := range keys {
			art := registry.Artifact{Ecosystem: rpmPublishedEcosystem, StorageKey: key}
			if err := h.Gateway.DeleteDirect(ctx, owner, art); err != nil {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
		return nil
	}
}

// versionLabel is version-release.arch, how the audit line and the result
// spell a package's version.
func versionLabel(p rpmpackage.Package) string {
	return p.Version + "-" + p.Release + "." + p.Arch
}

func adminResult(p rpmpackage.Package, state string) AdminResult {
	return AdminResult{Name: p.Name, Epoch: p.Epoch, Version: p.Version, Release: p.Release, Arch: p.Arch, Filename: p.FileName(), State: state}
}

// regenerateAfterChange brings the registry's repodata up to a removal or
// restore. A failure is not the caller's: the change is stored, and the next
// read of a registry without tenant signing, or the next fetch of its
// pending repomd.xml, regenerates. It returns the warnings the response
// carries.
func (h *Handler) regenerateAfterChange(ctx context.Context, reg registries.Registry, signedNote string) []string {
	var warnings []string
	if err := h.regenerate(ctx, reg); err != nil {
		slog.WarnContext(ctx, "rpm repodata regeneration failed", "registry_id", reg.ID, "err", err)
		warnings = append(warnings, "the repodata could not be regenerated now; it is regenerated on the next read or change")
	}
	if registries.RPMSigning(reg.Settings) == registries.SigningTenant {
		warnings = append(warnings, signedNote)
	}
	return warnings
}

const removedByAdmin = "removed by an administrator"

// @Summary		Remove an RPM package from a hosted registry
// @Description	Requires the `rpm:delete` permission on `tenant_id`. Soft-removes the package
// @Description	named by `name`, `version`, `release` and `arch`; `epoch` defaults to 0 and must
// @Description	match the stored one. The `.rpm` answers 404 at once, the next repodata snapshot
// @Description	leaves the package out, a removed package never reaches a mirror, and the same
// @Description	name, version, release and architecture is tombstoned for good, whatever its epoch,
// @Description	so it cannot be uploaded again. The file is kept until it is purged, so the package
// @Description	can be restored within the registry's `retention_days`. Allowed whatever the license
// @Description	state. A registry with tenant signing keeps serving its last signed repodata, which
// @Description	still lists the package, until the tenant signs the new snapshot (see
// @Description	`rpm/pending-repomd`); installing the package fails in between because its file is
// @Description	gone. A client that cached the repodata (dnf keeps it for `metadata_expire`, 48 hours
// @Description	by default) may still resolve the package until it refreshes; `dnf --refresh` does.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package to remove"
// @Success		200	{object}	RPMAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or published package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package reference"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/rpm-packages/remove [post]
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
			writeAdminError(c, err, "remove rpm package")
			return
		}
		h.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: p.Name, Version: versionLabel(p), Outcome: hosted.OutcomeSuccess,
			Detail: fmt.Sprintf("state=removed via=admin epoch=%d", p.Epoch),
		})
		res := adminResult(p, rpmpackage.StateRemoved)
		res.Warnings = h.regenerateAfterChange(ctx, reg,
			"repodata still lists this package until a new snapshot is signed; its file is gone, so installing it fails until then")
		c.JSON(http.StatusOK, res)
	}
}

// @Summary		Restore a removed RPM package
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed
// @Description	package back within the registry's `retention_days` of its removal: the `.rpm` is
// @Description	served again, the next repodata snapshot lists it and its removal tombstone is
// @Description	cleared. A package past its retention, or purged, is a 409. Allowed whatever the
// @Description	license state. With tenant signing the repodata lists it again only once the
// @Description	tenant signs the new snapshot.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package to restore"
// @Success		200	{object}	RPMAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package reference"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/rpm-packages/restore [post]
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
			writeAdminError(c, err, "restore rpm package")
			return
		}
		h.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: p.Name, Version: versionLabel(p), Outcome: hosted.OutcomeSuccess,
			Detail: fmt.Sprintf("via=admin epoch=%d", p.Epoch),
		})
		res := adminResult(p, rpmpackage.StateReady)
		res.Warnings = h.regenerateAfterChange(ctx, reg,
			"repodata lists this package again only once a new snapshot is signed; its file is served already")
		c.JSON(http.StatusOK, res)
	}
}

// @Summary		Purge a removed RPM package
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible:
// @Description	marks the removed package purged and deletes its `.rpm` from storage, unless
// @Description	another package row still references the same content. A permanent purged tombstone
// @Description	stays, so the same name, version, release and architecture can never be uploaded
// @Description	again, and a purged package cannot be restored. The package must be removed first (a
// @Description	published package is a 409). Purging a purged package repeats the delete, so a purge
// @Description	that failed part-way can be retried. Allowed whatever the license state, and on a
// @Description	removed registry.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package to purge"
// @Success		200	{object}	RPMAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or removed package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the package is not removed, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package reference"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/rpm-packages/purge [post]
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
			writeAdminError(c, err, "purge rpm package")
			return
		}
		h.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: p.Name, Version: versionLabel(p), Outcome: hosted.OutcomeSuccess,
			Detail: fmt.Sprintf("via=admin epoch=%d", p.Epoch),
		})
		c.JSON(http.StatusOK, adminResult(p, rpmpackage.StatePurged))
	}
}

// AllVersionsPurged implements reservations.PurgeChecker for RPM: true when
// every package of that name, in every hosted RPM registry of the tenant, is
// purged.
func (h *Handler) AllVersionsPurged(ctx context.Context, tenantID, ecosystem, name string) (bool, error) {
	if ecosystem != registries.RPM {
		return false, nil
	}
	return h.Store.AllVersionsPurged(ctx, tenantID, name)
}
