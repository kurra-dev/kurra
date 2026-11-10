package apkhosted

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// AdminPackage is one package an administrator's call changed.
type AdminPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Arch    string `json:"arch"`
	// Filename is the name the package is served under.
	Filename string `json:"filename"`
	// State is the state the package is in now.
	State string `json:"state" enums:"ready,removed,purged"`
} //@name ApkAdminPackage

// AdminResult is what an administrator's removal, restore or purge of a
// hosted apk package did. A package version has one entry per architecture.
type AdminResult struct {
	Packages []AdminPackage `json:"packages"`
	// Warnings say what the call did not change yet. A registry with tenant
	// signing keeps serving its signed indexes until the tenant signs the new
	// snapshot.
	Warnings []string `json:"warnings,omitempty"`
} //@name ApkAdminResult

// adminRequest is the body of the removal, restore and purge calls.
type adminRequest struct {
	// Name is the package name.
	Name string `json:"name"`
	// Version is the pkgver as written, revision included; spelling variants
	// of one version name the same package.
	Version string `json:"version"`
	// Reason is recorded on the removal tombstone.
	Reason string `json:"reason,omitempty"`
} //@name ApkAdminRequest

// membershipRequest is the body of the calls that list a package in more
// repositories or stop listing it in some.
type membershipRequest struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// Arch is the architecture of the package: noarch, or the one it is built
	// for.
	Arch   string `json:"arch"`
	Branch string `json:"branch,omitempty"`
	// Repositories are the repository names; default main.
	Repositories []string `json:"repositories,omitempty"`
	// Architectures narrow a noarch package to some of the registry's
	// architectures; default all of them.
	Architectures []string `json:"architectures,omitempty"`
} //@name ApkMembershipRequest

// registerRemovalRoutes registers the admin-API endpoints that remove,
// restore and purge a hosted apk package. Removal needs apk:delete, restore
// registries:admin, purge registries:hard_delete.
func (h *Handler) registerRemovalRoutes(packages *gin.RouterGroup, regs RegistryLookup) {
	remove := api.RequireAdminPermission(rbac.PermissionApkDelete)
	restore := api.RequireAdminPermission(rbac.PermissionRegistriesAdmin)
	purge := api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete)
	packages.POST("/remove", remove, h.removeHandler(regs))
	packages.POST("/restore", restore, h.restoreHandler(regs))
	packages.POST("/purge", purge, h.purgeHandler(regs))
}

// adminTarget loads the registry of an admin call and binds its body. It
// writes the error response and returns false when the call cannot go on.
func adminTarget(c *gin.Context, regs RegistryLookup, includeRemoved bool) (reg registries.Registry, req adminRequest, ok bool) {
	reg, ok = hostedApkRegistry(c, regs, includeRemoved)
	if !ok {
		return reg, req, false
	}
	if !api.BindJSON(c, &req) {
		return reg, req, false
	}
	if msg := validateRef(req.Name, req.Version); msg != "" {
		unprocessable(c, "name", msg)
		return reg, req, false
	}
	return reg, req, true
}

// validateRef returns a message when name and version are not an apk package
// name and version.
func validateRef(name, version string) string {
	switch {
	case !apkfile.ValidName(name):
		return "name must be an Alpine package name"
	case version == "":
		return "version is required"
	}
	if _, err := apkpackage.VersionKey(version); err != nil {
		return "version must be a valid Alpine package version"
	}
	return ""
}

func (r adminRequest) ref() apkpackage.Ref {
	return apkpackage.Ref{Name: r.Name, Version: r.Version}
}

// writeAdminError maps the package store's errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, apkpackage.ErrNotFound):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such package")
	case errors.Is(err, apkpackage.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the package is not removed; remove it first (restore and purge need a removed package)")
	case errors.Is(err, apkpackage.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the package was purged; its file is gone and it cannot be restored")
	case errors.Is(err, apkpackage.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed package has ended; it can no longer be restored")
	case errors.Is(err, apkpackage.ErrPackageExists):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the package is already listed in that repository")
	default:
		api.WriteInternalError(c, err, what)
	}
}

// deleteBlobs deletes objects of the registry's tenant storage, for a purge.
func (h *Handler) deleteBlobs(reg registries.Registry) func(ctx context.Context, keys []string) error {
	owner := auth.Principal{TenantID: reg.TenantID}
	return func(ctx context.Context, keys []string) error {
		for _, key := range keys {
			art := registry.Artifact{Ecosystem: apkPublishedEcosystem, StorageKey: key}
			if err := h.Gateway.DeleteDirect(ctx, owner, art); err != nil {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
		return nil
	}
}

// versionLabel is version/arch, how the audit line spells a package's version.
func versionLabel(p apkpackage.Package) string { return p.Version + "/" + p.Arch }

func adminResult(pkgs []apkpackage.Package) AdminResult {
	res := AdminResult{Packages: make([]AdminPackage, 0, len(pkgs))}
	for _, p := range pkgs {
		res.Packages = append(res.Packages, AdminPackage{Name: p.Name, Version: p.Version, Arch: p.Arch, Filename: p.FileName(), State: p.State()})
	}
	return res
}

// regenerateAfterChange brings the registry's repositories up to a removal or
// restore. A failure is not the caller's: the change is stored, and the next
// read of a repository, or the next fetch of its pending index, regenerates.
// It returns the warnings the response carries.
func (h *Handler) regenerateAfterChange(ctx context.Context, reg registries.Registry, signedNote string) []string {
	var warnings []string
	repos, err := h.Store.ListRepos(ctx, reg.TenantID, reg.ID)
	for _, r := range repos {
		if rerr := h.regenerate(ctx, reg, r.RepoRef); rerr != nil && err == nil {
			err = rerr
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "apk index regeneration failed", "registry_id", reg.ID, "err", err)
		warnings = append(warnings, "the indexes could not be regenerated now; they are regenerated on the next read or change")
	}
	if registries.ApkSigning(reg.Settings) == registries.SigningTenant {
		warnings = append(warnings, signedNote)
	}
	return warnings
}

const removedByAdmin = "removed by an administrator"

// reportAll audits an admin change once per package it covered.
func (h *Handler) reportAll(ctx context.Context, reg registries.Registry, p auth.Principal, pkgs []apkpackage.Package, ev hosted.Event) {
	for _, pkg := range pkgs {
		ev.Name, ev.Version = pkg.Name, versionLabel(pkg)
		h.report(ctx, reg, p, ev)
	}
}

// @Summary		Remove an apk package from a hosted registry
// @Description	Requires the `apk:delete` permission on `tenant_id`. Soft-removes the
// @Description	packages named by `name` and `version` (as written, revision included) in every
// @Description	architecture. They leave every repository that listed them, so the next `APKINDEX`
// @Description	has an index without them, and their `.apk` files answer 404 at once. A removed
// @Description	package never reaches a mirror, and the same name and version is tombstoned for good,
// @Description	so it cannot be uploaded again. The files are kept until purged, so the package can
// @Description	be restored within the registry's `retention_days`. A client that fetched the index before the removal gets a 404 for the file
// @Description	until it runs `apk update`. A registry with tenant signing keeps serving its last
// @Description	signed `APKINDEX`, which still lists the package, until the tenant signs the new
// @Description	snapshot.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package to remove"
// @Success		200	{object}	ApkAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or published package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package reference"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apk-packages/remove [post]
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
		pkgs, err := h.Store.RemovePackage(ctx, reg.TenantID, reg.ID, req.ref(), principalActor(principal), reason)
		if err != nil {
			writeAdminError(c, err, "remove apk package")
			return
		}
		h.reportAll(ctx, reg, principal, pkgs, hosted.Event{
			Kind: hosted.EventDelete, Outcome: hosted.OutcomeSuccess, Metadata: map[string]any{"state": "removed", "via": "admin"},
		})
		res := adminResult(pkgs)
		res.Warnings = h.regenerateAfterChange(ctx, reg,
			"the signed index still lists this package until a new snapshot is signed; its file is gone, so installing it fails until then")
		c.JSON(http.StatusOK, res)
	}
}

// @Summary		Restore a removed apk package
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings the removed
// @Description	packages back within the registry's `retention_days` of their removal: the `.apk`
// @Description	files are served again, the repositories that listed them list them again in a new
// @Description	snapshot, and the removal tombstone is cleared. A package past its retention, or
// @Description	purged, is a 409. With tenant signing the
// @Description	repositories list it again only once the tenant signs the new snapshot.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package to restore"
// @Success		200	{object}	ApkAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package reference"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apk-packages/restore [post]
func (h *Handler) restoreHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := adminTarget(c, regs, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		cutoff := registries.RestoreCutoff(reg.RetentionDays, h.now())
		pkgs, err := h.Store.RestorePackage(ctx, reg.TenantID, reg.ID, req.ref(), cutoff)
		if err != nil {
			writeAdminError(c, err, "restore apk package")
			return
		}
		h.reportAll(ctx, reg, principal, pkgs, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Outcome: hosted.OutcomeSuccess, Metadata: map[string]any{"via": "admin"},
		})
		res := adminResult(pkgs)
		res.Warnings = h.regenerateAfterChange(ctx, reg,
			"the repositories list this package again only once a new snapshot is signed; its file is served already")
		c.JSON(http.StatusOK, res)
	}
}

// @Summary		Purge a removed apk package
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible:
// @Description	marks the removed packages purged and deletes their `.apk` files from storage, unless
// @Description	another package that is not purged has the same content. A permanent purged
// @Description	tombstone stays, so the same name and version can never be uploaded again, and a
// @Description	purged package cannot be restored. The package must be removed first (a published
// @Description	package is a 409). Purging a purged package repeats the delete, so a purge that
// @Description	failed part-way can be retried. Allowed on a removed
// @Description	registry.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			body		body	adminRequest	true	"Package to purge"
// @Success		200	{object}	ApkAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or removed package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the package is not removed, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package reference"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apk-packages/purge [post]
func (h *Handler) purgeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, ok := adminTarget(c, regs, true)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		pkgs, err := h.Store.PurgePackage(ctx, reg.TenantID, reg.ID, req.ref(), principalActor(principal), h.deleteBlobs(reg))
		if err != nil {
			writeAdminError(c, err, "purge apk package")
			return
		}
		h.reportAll(ctx, reg, principal, pkgs, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Outcome: hosted.OutcomeSuccess, Metadata: map[string]any{"via": "admin"},
		})
		c.JSON(http.StatusOK, adminResult(pkgs))
	}
}

// membershipTarget loads the registry of a membership call, binds its body and
// expands it into the package and the repositories it names.
func membershipTarget(c *gin.Context, regs RegistryLookup) (reg registries.Registry, ref apkpackage.PackageRef, repos []apkpackage.RepoRef, ok bool) {
	reg, ok = hostedApkRegistry(c, regs, false)
	if !ok {
		return reg, ref, nil, false
	}
	var req membershipRequest
	if !api.BindJSON(c, &req) {
		return reg, ref, nil, false
	}
	if msg := validateRef(req.Name, req.Version); msg != "" {
		unprocessable(c, "name", msg)
		return reg, ref, nil, false
	}
	if !apkfile.ValidArch(req.Arch) {
		unprocessable(c, "arch", "must be an architecture such as x86_64 or noarch")
		return reg, ref, nil, false
	}
	repos, msg := repoRefs(reg, strings.TrimSpace(req.Branch), splitList(req.Repositories...), req.Architectures, req.Arch)
	if msg != "" {
		unprocessable(c, "repositories", msg)
		return reg, ref, nil, false
	}
	return reg, apkpackage.PackageRef{Name: req.Name, Version: req.Version, Arch: req.Arch}, repos, true
}

// checkPromotion runs on a promotion the checks an upload of the package runs:
// its name against the reservations, the public-name guardrail and
// governance, and its stored signature against the registry's current keys.
// A refusal is written and audited; it reports whether the promotion may
// continue.
func (h *Handler) checkPromotion(c *gin.Context, reg registries.Registry, ref apkpackage.PackageRef) bool {
	ctx := c.Request.Context()
	pkg, err := h.Store.GetPackage(ctx, reg.TenantID, reg.ID, ref)
	if err != nil {
		writeAdminError(c, err, "get apk package")
		return false
	}
	if !h.checkReserved(c, reg, pkg.Name) || !h.checkGuardrail(c, reg, pkg.Name) ||
		!h.checkGovernance(c, reg, pkg.Name, versionLabel(pkg), pkg.SizeBytes, pkg.SHA256) {
		return false
	}
	keys, err := h.Keys.List(ctx, reg.TenantID, reg.ID)
	if err != nil {
		api.WriteInternalError(c, err, "list signing keys")
		return false
	}
	if len(signingkeys.RSAKeys(keys)) == 0 {
		return true
	}
	rc, err := h.Gateway.GetDirect(ctx, api.PrincipalFrom(c), packageArtifact(reg, pkg))
	if err != nil {
		if api.IsBucketNotConfigured(err) {
			api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeBucketNotConfigured, api.BucketNotConfiguredMessage)
			return false
		}
		api.WriteInternalError(c, err, "read apk package")
		return false
	}
	defer func() { _ = rc.Close() }()
	parsed, err := apkfile.Parse(rc)
	if err != nil {
		api.WriteInternalError(c, err, "parse stored apk package")
		return false
	}
	if _, msg := verifyPackageSignature(keys, parsed); msg != "" {
		h.refuseUpload(c, reg, pkg.Name, http.StatusUnprocessableEntity, api.CodeValidationError, msg+". Nothing was listed.")
		return false
	}
	return true
}

// @Summary		List a published apk package in more repositories
// @Description	Requires the `apk:publish` permission on `tenant_id`. Lists the already published package (name, version and `arch`, which
// @Description	is `noarch` or the architecture it is built for) in each named repository of
// @Description	`branch`: a promotion. A noarch package goes into the repository of every accepted
// @Description	architecture unless `architectures` narrows it. A package already listed in one of
// @Description	them is a 409. The package passes the checks of an upload first: a name no
// @Description	reservation covers in strict mode is a 403, governance can refuse it, and its
// @Description	signature must still verify against the registry's current keys (a 422). kurra
// @Description	regenerates the index of each repository.
// @Tags			publish
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted apk registry ID"
// @Param			body		body	membershipRequest	true	"Package and repositories"
// @Success		200	{object}	object	"{ok, repositories: [{branch, repo, arch, snapshot_revision, snapshot_state}]}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: strict mode is on and no reservation covers the name, or governance refused it"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or published package"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: already listed, the name is listed by a mirror of the tenant, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package or repository, or the signature does not verify"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apk-packages/repositories/add [post]
func (h *Handler) addToReposHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, pkg, repos, ok := membershipTarget(c, regs)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		if !h.checkPromotion(c, reg, pkg) {
			return
		}
		for _, r := range repos {
			if err := h.Store.AddToRepo(ctx, reg.TenantID, reg.ID, pkg, r); err != nil {
				writeAdminError(c, err, "list apk package in repository")
				return
			}
		}
		h.report(ctx, reg, api.PrincipalFrom(c), hostedChange(pkg, repos, "listed"))
		c.JSON(http.StatusOK, gin.H{"ok": true, "repositories": h.regenerateRepos(ctx, reg, repos)})
	}
}

// @Summary		Stop listing an apk package in repositories
// @Description	Requires the `apk:delete` permission on `tenant_id`. Stops listing the package (name, version
// @Description	and `arch`) in each named repository of `branch`, so the next index lacks it and its
// @Description	file answers 404 there. The package and its file stay, and it stays listed in the
// @Description	other repositories; use the remove call to take it out of the registry. A package
// @Description	not listed in one of the repositories is a 404.
// @Tags			publish
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted apk registry ID"
// @Param			body		body	membershipRequest	true	"Package and repositories"
// @Success		200	{object}	object	"{ok, repositories: [{branch, repo, arch, snapshot_revision, snapshot_state}]}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, or the package is not listed there"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid package or repository"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/apk-packages/repositories/remove [post]
func (h *Handler) removeFromReposHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, pkg, repos, ok := membershipTarget(c, regs)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		for _, r := range repos {
			if err := h.Store.RemoveFromRepo(ctx, reg.TenantID, reg.ID, pkg, r); err != nil {
				writeAdminError(c, err, "unlist apk package from repository")
				return
			}
		}
		h.report(ctx, reg, api.PrincipalFrom(c), hostedChange(pkg, repos, "unlisted"))
		c.JSON(http.StatusOK, gin.H{"ok": true, "repositories": h.regenerateRepos(ctx, reg, repos)})
	}
}

func hostedChange(pkg apkpackage.PackageRef, repos []apkpackage.RepoRef, what string) hosted.Event {
	names := make([]string, len(repos))
	for i, r := range repos {
		names[i] = r.String()
	}
	action := audit.ActionHostedRelist
	if what == "unlisted" {
		action = audit.ActionHostedUnlist
	}
	return hosted.Event{
		Kind: hosted.EventChange, Action: action, Name: pkg.Name, Version: pkg.Version + "/" + pkg.Arch, Outcome: hosted.OutcomeSuccess,
		Metadata: map[string]any{"membership": what, "repositories": names},
	}
}
