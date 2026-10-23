package pypihosted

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
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// AdminResult is what an administrator's restore or purge of hosted PyPI
// content did.
type AdminResult struct {
	Name string `json:"name"`
	// State is the state the listed content is in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Versions are the releases the call acted on, as first uploaded.
	Versions []string `json:"versions,omitempty"`
	// Files are the filenames the call acted on: the one file of a
	// per-file call, or the files a release restore brought back or a
	// purge covered.
	Files []string `json:"files,omitempty"`
} //@name PyPIAdminResult

// writeAdminError maps the package store's errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, pypipackage.ErrNotFound):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such project, release or file")
	case errors.Is(err, pypipackage.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the content is not removed; remove it first (restore needs removed content)")
	case errors.Is(err, pypipackage.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the content was purged; it is gone and cannot be restored")
	case errors.Is(err, pypipackage.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed content has ended; it can no longer be restored")
	case errors.Is(err, pypipackage.ErrReleaseNotActive):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the file's release is removed; restore the release instead")
	case errors.Is(err, pypipackage.ErrSdistExists):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the release has another source distribution now; the file cannot be restored")
	case errors.Is(err, pypipackage.ErrFilePending):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "an upload to the release is in progress; retry shortly")
	default:
		api.WriteInternalError(c, err, what)
	}
}

// deleteBlobs deletes objects of the registry's tenant storage, for a purge.
func (e *Handler) deleteBlobs(reg registries.Registry) func(ctx context.Context, keys []string) error {
	owner := auth.Principal{TenantID: reg.TenantID}
	return func(ctx context.Context, keys []string) error {
		for _, key := range keys {
			art := registry.Artifact{Ecosystem: pypiPublishedEcosystem, StorageKey: key}
			if err := e.Gateway.DeleteDirect(ctx, owner, art); err != nil {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
		return nil
	}
}

func quoteList(items []string) string { return strconv.Quote(strings.Join(items, ",")) }

func releaseVersions(rels []pypipackage.Release) []string {
	out := make([]string, 0, len(rels))
	for _, r := range rels {
		out = append(out, r.Version)
	}
	slices.Sort(out)
	return out
}

// @Summary		Remove a hosted PyPI project
// @Description	Requires the `pypi:delete` permission on `tenant_id`. Soft-removes every active
// @Description	release of the project as removing each one would: the files leave the index at once,
// @Description	the file routes answer 404 and each version is tombstoned. The index still answers
// @Description	200 with no files, so the name stays with the registry. Content is kept until purged.
// @Description	Not gated on the hosted-registry license.
// @Tags			publish
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"PyPI project name"
// @Success		204	"no body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, project or active release"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name} [delete]
func (e *Handler) deletePackageHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedPyPIRegistry(c, regs, "pypi project delete", false)
		if !ok {
			return
		}
		name := pypipackage.NormalizeName(c.Param("name"))
		principal := api.PrincipalFrom(c)
		rels, files, err := e.Store.RemovePackage(c.Request.Context(), reg.TenantID, reg.ID, name, principalActor(principal), "removed by an administrator")
		if err != nil {
			writeAdminError(c, err, "remove pypi project")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: name, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=package state=removed via=admin versions=" + quoteList(releaseVersions(rels)) + " files=" + strconv.Itoa(files),
		})
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// @Summary		Remove one file of a hosted PyPI release
// @Description	Requires the `pypi:delete` permission on `tenant_id`. Soft-removes one ready file:
// @Description	it leaves the index at once and its file, `.metadata` and provenance routes answer 404.
// @Description	The release and its other files stay. The filename is recorded for good: PyPI never
// @Description	reuses a filename, so uploading it again is refused, even with identical content.
// @Description	Content is kept until purged. Not gated on the hosted-registry license.
// @Tags			publish
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"PyPI project name"
// @Param			filename	path	string	true	"Filename of the file"
// @Success		204	"no body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, project or ready file"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/files/{filename} [delete]
func (e *Handler) deleteFileHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedPyPIRegistry(c, regs, "pypi file delete", false)
		if !ok {
			return
		}
		name := pypipackage.NormalizeName(c.Param("name"))
		principal := api.PrincipalFrom(c)
		f, err := e.Store.RemoveFile(c.Request.Context(), reg.TenantID, reg.ID, name, c.Param("filename"), principalActor(principal))
		if err != nil {
			writeAdminError(c, err, "remove pypi file")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: name, Version: f.Version, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=file state=removed via=admin filename=" + strconv.Quote(f.Filename),
		})
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// @Summary		Restore a removed PyPI release
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed release
// @Description	(any spelling of the version) back within the registry's `retention_days` of its
// @Description	removal, with the files its removal took: they are listed and served again and the
// @Description	removal tombstone is cleared. Files removed on their own stay removed. A release past
// @Description	its retention, or purged, is a 409. Allowed whatever the license state.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"PyPI project name"
// @Param			version		path	string	true	"Version to restore"
// @Success		200	{object}	AdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, project or release"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, or the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/{version}/restore [post]
func (e *Handler) restoreReleaseHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedPyPIRegistry(c, regs, "pypi release restore", false)
		if !ok {
			return
		}
		name := pypipackage.NormalizeName(c.Param("name"))
		principal := api.PrincipalFrom(c)
		cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
		rel, files, err := e.Store.RestoreRelease(c.Request.Context(), reg.TenantID, reg.ID, name, c.Param("version"), cutoff)
		if err != nil {
			writeAdminError(c, err, "restore pypi release")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: name, Version: rel.Version, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=release via=admin files=" + strconv.Itoa(files),
		})
		c.JSON(http.StatusOK, AdminResult{Name: name, State: pypipackage.StateReady, Versions: []string{rel.Version}})
	}
}

// @Summary		Restore a removed PyPI file
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a file that was
// @Description	removed on its own back within the registry's `retention_days` of its removal. A file
// @Description	removed with its release is restored by restoring the release (409 here). A file past
// @Description	its retention, or purged, is a 409, as is one whose release has another source
// @Description	distribution now. Allowed whatever the license state.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"PyPI project name"
// @Param			filename	path	string	true	"Filename of the file"
// @Success		200	{object}	AdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, project or file"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, release removed, or the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/files/{filename}/restore [post]
func (e *Handler) restoreFileHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedPyPIRegistry(c, regs, "pypi file restore", false)
		if !ok {
			return
		}
		name := pypipackage.NormalizeName(c.Param("name"))
		principal := api.PrincipalFrom(c)
		cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
		f, err := e.Store.RestoreFile(c.Request.Context(), reg.TenantID, reg.ID, name, c.Param("filename"), cutoff)
		if err != nil {
			writeAdminError(c, err, "restore pypi file")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: name, Version: f.Version, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=file via=admin filename=" + strconv.Quote(f.Filename),
		})
		c.JSON(http.StatusOK, AdminResult{Name: name, State: pypipackage.StateReady, Versions: []string{f.Version}, Files: []string{f.Filename}})
	}
}

// @Summary		Purge a removed PyPI release
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: marks
// @Description	the removed release and its files purged and deletes their content from storage,
// @Description	except objects another file still references (content is shared between files with
// @Description	identical bytes). A permanent purged tombstone stays, so the version can never be
// @Description	uploaded again, and the filenames stay recorded. The release must be removed first
// @Description	(an active release is a 409). Purging a purged release repeats the delete, so a purge
// @Description	that failed part-way can be retried. Allowed whatever the license state.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"PyPI project name"
// @Param			version		path	string	true	"Version to purge"
// @Success		200	{object}	AdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, project or release"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the release is not removed, or the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/{version}/purge [post]
func (e *Handler) purgeReleaseHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedPyPIRegistry(c, regs, "pypi release purge", true)
		if !ok {
			return
		}
		name := pypipackage.NormalizeName(c.Param("name"))
		principal := api.PrincipalFrom(c)
		rel, files, err := e.Store.PurgeRelease(c.Request.Context(), reg.TenantID, reg.ID, name, c.Param("version"), principalActor(principal), e.deleteBlobs(reg))
		if err != nil {
			writeAdminError(c, err, "purge pypi release")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: name, Version: rel.Version, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=release via=admin files=" + strconv.Itoa(files),
		})
		c.JSON(http.StatusOK, AdminResult{Name: name, State: pypipackage.StatePurged, Versions: []string{rel.Version}})
	}
}

// @Summary		Purge the removed releases of a PyPI project
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Purges every
// @Description	removed release of the project as purging each one would. Every release must be
// @Description	removed first: a project with an active release is a 409. Allowed whatever the
// @Description	license state.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"PyPI project name"
// @Success		200	{object}	AdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or project"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: a release is still active, or the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/purge [post]
func (e *Handler) purgePackageHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedPyPIRegistry(c, regs, "pypi project purge", true)
		if !ok {
			return
		}
		name := pypipackage.NormalizeName(c.Param("name"))
		principal := api.PrincipalFrom(c)
		rels, files, err := e.Store.PurgePackage(c.Request.Context(), reg.TenantID, reg.ID, name, principalActor(principal), e.deleteBlobs(reg))
		if err != nil {
			writeAdminError(c, err, "purge pypi project")
			return
		}
		versions := releaseVersions(rels)
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: name, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=package via=admin versions=" + quoteList(versions) + " files=" + strconv.Itoa(files),
		})
		c.JSON(http.StatusOK, AdminResult{Name: name, State: pypipackage.StatePurged, Versions: versions})
	}
}

// @Summary		Purge a removed PyPI file
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: marks
// @Description	the removed file purged and deletes its content, except objects another file still
// @Description	references. The filename stays recorded and can never be uploaded again. The file
// @Description	must be removed first (a ready file is a 409). Purging a purged file repeats the
// @Description	delete. Allowed whatever the license state.
// @Tags			registries
// @Produce			json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			name		path	string	true	"PyPI project name"
// @Param			filename	path	string	true	"Filename of the file"
// @Success		200	{object}	AdminResult
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, project or file"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the file is not removed, or the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/pypi-packages/{name}/files/{filename}/purge [post]
func (e *Handler) purgeFileHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedPyPIRegistry(c, regs, "pypi file purge", true)
		if !ok {
			return
		}
		name := pypipackage.NormalizeName(c.Param("name"))
		principal := api.PrincipalFrom(c)
		f, err := e.Store.PurgeFile(c.Request.Context(), reg.TenantID, reg.ID, name, c.Param("filename"), principalActor(principal), e.deleteBlobs(reg))
		if err != nil {
			writeAdminError(c, err, "purge pypi file")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: name, Version: f.Version, Outcome: hosted.OutcomeSuccess,
			Detail: "scope=file via=admin filename=" + strconv.Quote(f.Filename),
		})
		c.JSON(http.StatusOK, AdminResult{Name: name, State: pypipackage.StatePurged, Versions: []string{f.Version}, Files: []string{f.Filename}})
	}
}

// AllVersionsPurged implements reservations.PurgeChecker for PyPI: true when
// every file of the name, in every hosted PyPI registry of the tenant, is
// purged.
func (e *Handler) AllVersionsPurged(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	if ecosystem != registries.PyPI {
		return false, nil
	}
	return e.Store.AllVersionsPurged(ctx, tenantID, pypipackage.NormalizeName(name))
}
