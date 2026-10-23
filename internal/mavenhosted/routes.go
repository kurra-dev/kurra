package mavenhosted

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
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

// RegisterRoutes registers the admin-API endpoints for the artifacts of a
// hosted Maven registry. `mvn deploy`'s own wire protocol has no delete and no
// way to say a version is complete other than uploading maven-metadata.xml, so
// removing, restoring and purging a version and promoting one by hand are
// genuine /api/v1 admin routes, not ecosystem adapter routes. None is
// license-gated, so a lapsed organization can still remove what it deployed.
// The permission checks are in the handlers, so a refused attempt is audited
// with the registry it named.
func (e *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	if regs == nil {
		return
	}
	pkgs := admin.Group("/tenants/:tenant_id/registries/:registry_id/maven-packages")
	pkgs.DELETE("/:group_id/:artifact_id/:version", e.deleteVersionHandler(regs))
	// The action rides on the version segment, as in .../1.0.0:promote.
	pkgs.POST("/:group_id/:artifact_id/:version_action", e.versionActionHandler(regs))
}

// adminRefuse answers a refused admin write in the admin API's error envelope
// and audits the attempt as having changed nothing.
func (e *Handler) adminRefuse(c *gin.Context, reg registries.Registry, op, name, version string, status int, code, message string) {
	api.WriteError(c, status, code, message)
	e.report(c.Request.Context(), reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventRefused, Name: name, Version: version, Outcome: outcomeFor(status),
		Detail: "operation=" + strconv.Quote(op) + " status=" + strconv.Itoa(status) + " reason=" + strconv.Quote(auditText(message)),
	})
}

// adminPermitted answers 403 and audits the attempt unless the principal holds
// perm.
func (e *Handler) adminPermitted(c *gin.Context, reg registries.Registry, perm rbac.Permission, op, name, version string) bool {
	if api.HasPermission(api.PrincipalFrom(c), perm) {
		return true
	}
	e.adminRefuse(c, reg, op, name, version, http.StatusForbidden, api.CodeForbidden, "insufficient permission: "+string(perm)+" is required")
	return false
}

// hostedMavenRegistry loads the hosted Maven registry of the request, writing
// the error and returning false when there is none. includeRemoved also finds
// a removed registry, for purging.
func hostedMavenRegistry(c *gin.Context, regs RegistryLookup, includeRemoved bool) (registries.Registry, bool) {
	tenantID := c.Param("tenant_id")
	if !api.SameAdminTenant(c, tenantID) {
		return registries.Registry{}, false
	}
	lookup := regs.Get
	if includeRemoved {
		lookup = regs.GetAny
	}
	reg, err := lookup(c.Request.Context(), tenantID, c.Param("registry_id"))
	if err != nil || reg.Ecosystem != registries.Maven {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, "maven registry lookup")
			return reg, false
		}
		api.RegistryNotFound(c)
		return reg, false
	}
	if reg.Kind != registries.KindHosted {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; only hosted registries hold deployed artifacts")
		return reg, false
	}
	return reg, true
}

// @Summary		Remove a version from a hosted Maven registry
// @Description	Requires the `maven:delete` permission on `tenant_id`. Removes the version at
// @Description	once: every file answers 404 and the version leaves maven-metadata.xml; it never
// @Description	falls through to a mirror. A removed release also gets a permanent tombstone, so
// @Description	the same version can never be deployed again, and its content is kept in storage
// @Description	until it is purged, so the version can be restored within the registry's
// @Description	`retention_days`. A snapshot is mutable content and a version that was never made
// @Description	available has nothing to protect: both are deleted outright, with the content no
// @Description	other file uses. `mvn deploy`'s own protocol has no delete operation, so this is
// @Description	the only way to remove a deployed version. Clients that already downloaded the
// @Description	version keep their copy, and a client that cached the 404 keeps it until its
// @Description	update interval passes or it runs with `-U`. Not gated on the hosted-registry
// @Description	license, so a lapsed organization can still remove its versions. Every
// @Description	attempt is audited, a refused one included.
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Param			group_id	path	string	true	"Maven groupId"
// @Param			artifact_id	path	string	true	"Maven artifactId"
// @Param			version		path	string	true	"Version to remove"
// @Success		204	"no body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or deployed version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/maven-packages/{group_id}/{artifact_id}/{version} [delete]
func (e *Handler) deleteVersionHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedMavenRegistry(c, regs, false)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		groupID, artifactID, version := c.Param("group_id"), c.Param("artifact_id"), c.Param("version")
		name := groupID + ":" + artifactID
		if !e.adminPermitted(c, reg, rbac.PermissionMavenDelete, opRemove, name, version) {
			return
		}
		removal, err := e.Store.RemoveVersion(c.Request.Context(), reg.TenantID, reg.ID, groupID, artifactID, version, principalActor(principal), removedByAdmin, e.deleteBlobs(reg))
		if errors.Is(err, mavenpackage.ErrNotFound) {
			e.adminRefuse(c, reg, opRemove, name, version, http.StatusNotFound, api.CodeNotFound, "no such deployed version")
			return
		}
		if err != nil {
			slog.ErrorContext(c.Request.Context(), "remove maven version failed", "name", name, "version", version, "err", err)
			e.adminRefuse(c, reg, opRemove, name, version, http.StatusInternalServerError, api.CodeInternalError, "internal error")
			return
		}
		state := mavenpackage.StateRemoved
		if removal.Deleted {
			state = "deleted"
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{
			Kind: hosted.EventDelete, Name: name, Version: version, Outcome: hosted.OutcomeSuccess,
			Detail: "state=" + state + " via=admin",
		})
		c.AbortWithStatus(http.StatusNoContent)
	}
}

const removedByAdmin = "removed by an administrator"

// deleteBlobs deletes objects of the registry's tenant storage, for a purge or
// an outright delete.
func (e *Handler) deleteBlobs(reg registries.Registry) mavenpackage.BlobDeleter {
	owner := auth.Principal{TenantID: reg.TenantID}
	return func(ctx context.Context, keys []string) error {
		for _, key := range keys {
			art := registry.Artifact{Ecosystem: mavenPublishedEcosystem, StorageKey: key}
			if err := e.Gateway.DeleteDirect(ctx, owner, art); err != nil {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
		return nil
	}
}

// VersionResponse is a version after an administrator's promotion, restore or
// purge.
type VersionResponse struct {
	GroupID    string `json:"group_id"`
	ArtifactID string `json:"artifact_id"`
	Version    string `json:"version"`
	// State is the state the version is in now: ready once it is available to
	// readers (after a promotion or a restore) and purged after a purge.
	State string `json:"state" enums:"staged,ready,purged"`
} //@name MavenVersionResponse

// versionActionHandler serves POST .../{version}:{action}: promote, restore
// and purge.
//
// @Summary		Promote, restore or purge a version of a hosted Maven registry
// @Description	The last path segment is the version followed by the action, for example
// @Description	`1.0.0:promote`. None of the actions is gated on the hosted-registry license,
// @Description	and every attempt is audited, a refused one included.
// @Description
// @Description	`:promote` requires the `registries:admin` permission on `tenant_id`. Makes a
// @Description	staged version available to readers, whatever principal deployed it, for
// @Description	publishers that never upload maven-metadata.xml (curl, custom tooling). The
// @Description	version must have no file still being written, and the registry's signature
// @Description	policy applies: a signature that does not verify, or a missing or unverified one
// @Description	when the registry requires signatures, answers 400 and the version stays staged.
// @Description	A version that is already available is returned unchanged. For a snapshot, every
// @Description	staged build is promoted.
// @Description
// @Description	`:restore` requires the `registries:admin` permission. Returns a removed release
// @Description	to the available state within the registry's `retention_days` of its removal and
// @Description	clears its removal tombstone. After the retention period, or after a purge, it
// @Description	answers 409. A client that cached the 404 of the removal keeps it until its
// @Description	update interval passes or it runs with `-U`.
// @Description
// @Description	`:purge` requires the `registries:hard_delete` permission. Irreversible: marks a
// @Description	removed release purged, keeps a permanent purged tombstone so the version can
// @Description	never be deployed again, and deletes its content from storage unless another
// @Description	version of the registry still uses the same bytes. The release must be removed
// @Description	first (409 otherwise). Purging a purged release repeats the delete, so a purge
// @Description	that failed part-way can be retried. Allowed on a removed registry.
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Registry ID"
// @Param			group_id		path	string	true	"Maven groupId"
// @Param			artifact_id		path	string	true	"Maven artifactId"
// @Param			version			path	string	true	"Version followed by :promote, :restore or :purge, e.g. 1.0.0:promote"
// @Success		200	{object}	VersionResponse
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: the registry's signature policy refuses the version"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, version or action"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror, the version is removed, not removed, past retention or purged, or files are still being written"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/maven-packages/{group_id}/{artifact_id}/{version} [post]
func (e *Handler) versionActionHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		segment := c.Param("version_action")
		i := strings.LastIndex(segment, ":")
		if i <= 0 {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "unknown action; use :promote, :restore or :purge")
			return
		}
		version := segment[:i]
		switch segment[i+1:] {
		case "promote":
			e.promote(c, regs, version)
		case "restore":
			e.restore(c, regs, version)
		case "purge":
			e.purge(c, regs, version)
		default:
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "unknown action; use :promote, :restore or :purge")
		}
	}
}

// restore returns a removed release to ready.
func (e *Handler) restore(c *gin.Context, regs RegistryLookup, version string) {
	reg, ok := hostedMavenRegistry(c, regs, false)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)
	groupID, artifactID := c.Param("group_id"), c.Param("artifact_id")
	name := groupID + ":" + artifactID
	if !e.adminPermitted(c, reg, rbac.PermissionRegistriesAdmin, opRestore, name, version) {
		return
	}
	cutoff := registries.RestoreCutoff(reg.RetentionDays, time.Now())
	v, err := e.Store.RestoreVersion(ctx, reg.TenantID, reg.ID, groupID, artifactID, version, cutoff)
	if err != nil {
		e.removalFailed(c, reg, opRestore, name, version, err)
		return
	}
	e.report(ctx, reg, principal, hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: name, Version: v.Version, Outcome: hosted.OutcomeSuccess,
		Detail: "via=admin",
	})
	c.JSON(http.StatusOK, VersionResponse{GroupID: groupID, ArtifactID: artifactID, Version: v.Version, State: v.State})
}

// purge deletes the content of a removed release for good.
func (e *Handler) purge(c *gin.Context, regs RegistryLookup, version string) {
	reg, ok := hostedMavenRegistry(c, regs, true)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)
	groupID, artifactID := c.Param("group_id"), c.Param("artifact_id")
	name := groupID + ":" + artifactID
	if !e.adminPermitted(c, reg, rbac.PermissionRegistriesHardDelete, opPurge, name, version) {
		return
	}
	v, err := e.Store.PurgeVersion(ctx, reg.TenantID, reg.ID, groupID, artifactID, version, principalActor(principal), e.deleteBlobs(reg))
	if err != nil {
		e.removalFailed(c, reg, opPurge, name, version, err)
		return
	}
	e.report(ctx, reg, principal, hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: name, Version: v.Version, Outcome: hosted.OutcomeSuccess,
		Detail: "via=admin",
	})
	c.JSON(http.StatusOK, VersionResponse{GroupID: groupID, ArtifactID: artifactID, Version: v.Version, State: v.State})
}

// removalFailed answers an error of a restore or purge in the admin API's
// shapes and audits the refusal.
func (e *Handler) removalFailed(c *gin.Context, reg registries.Registry, op, name, version string, err error) {
	switch {
	case errors.Is(err, mavenpackage.ErrNotFound):
		e.adminRefuse(c, reg, op, name, version, http.StatusNotFound, api.CodeNotFound, "no such deployed version")
	case errors.Is(err, mavenpackage.ErrNotRemoved):
		e.adminRefuse(c, reg, op, name, version, http.StatusConflict, api.CodeConflict, "the version is not removed; remove it first (restore and purge need a removed release)")
	case errors.Is(err, mavenpackage.ErrPurged):
		e.adminRefuse(c, reg, op, name, version, http.StatusConflict, api.CodeConflict, "the version was purged; its content is gone and it cannot be restored")
	case errors.Is(err, mavenpackage.ErrRetentionEnded):
		e.adminRefuse(c, reg, op, name, version, http.StatusConflict, api.CodeConflict, "the retention period of the removed version has ended; it can no longer be restored")
	default:
		slog.ErrorContext(c.Request.Context(), "maven "+op+" failed", "name", name, "version", version, "err", err)
		e.adminRefuse(c, reg, op, name, version, http.StatusInternalServerError, api.CodeInternalError, "internal error")
	}
}

// promote makes a staged version available to readers.
func (e *Handler) promote(c *gin.Context, regs RegistryLookup, version string) {
	reg, ok := hostedMavenRegistry(c, regs, false)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	principal := api.PrincipalFrom(c)
	groupID, artifactID := c.Param("group_id"), c.Param("artifact_id")
	name := groupID + ":" + artifactID
	if !e.adminPermitted(c, reg, rbac.PermissionRegistriesAdmin, opPromote, name, version) {
		return
	}
	refuse := func(status int, code, message string) {
		e.adminRefuse(c, reg, opPromote, name, version, status, code, message)
	}

	if err := e.reverify(ctx, principal, reg, groupID, artifactID, version); err != nil {
		slog.ErrorContext(ctx, "verify maven signatures failed", "name", name, "version", version, "err", err)
		refuse(http.StatusInternalServerError, api.CodeInternalError, "internal error")
		return
	}
	v, err := e.Store.PromoteVersion(ctx, reg.TenantID, reg.ID, groupID, artifactID, version, principal.UserID, promotionCheck(reg))
	var refused *mavenpackage.PromotionError
	switch {
	case errors.As(err, &refused):
		refuse(http.StatusBadRequest, api.CodeBadRequest, refused.Reason)
		return
	case errors.Is(err, mavenpackage.ErrNotFound):
		refuse(http.StatusNotFound, api.CodeNotFound, "no such deployed version")
		return
	case errors.Is(err, mavenpackage.ErrVersionRemoved):
		refuse(http.StatusConflict, api.CodeConflict, "the version was removed")
		return
	case errors.Is(err, mavenpackage.ErrPendingFiles):
		refuse(http.StatusConflict, api.CodeConflict, "files of the version are still being written")
		return
	case err != nil:
		slog.ErrorContext(ctx, "promote maven version failed", "name", name, "version", version, "err", err)
		refuse(http.StatusInternalServerError, api.CodeInternalError, "internal error")
		return
	}
	e.reportAvailable(c, reg, name, version, "promoted_by_admin=true")
	c.JSON(http.StatusOK, VersionResponse{GroupID: groupID, ArtifactID: artifactID, Version: v.Version, State: v.State})
}

// AllVersionsPurged implements reservations.PurgeChecker for Maven: true when
// every version of the artifact ("groupId:artifactId"), in every hosted Maven
// registry of the tenant, is purged.
func (e *Handler) AllVersionsPurged(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	if ecosystem != registries.Maven {
		return false, nil
	}
	return e.Store.AllVersionsPurged(ctx, tenantID, name)
}
