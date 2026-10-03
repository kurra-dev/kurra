package mavenhosted

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

// RegistryLookup finds a registry of a tenant by id (registries.Store).
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// RegisterRoutes registers the admin-API endpoints for the artifacts of a
// hosted Maven registry. `mvn deploy`'s own wire protocol has no delete and no
// way to say a version is complete other than uploading maven-metadata.xml, so
// removing a version and promoting one by hand are genuine /api/v1 admin
// routes, not ecosystem adapter routes. Neither is license-gated, so a lapsed
// organization can still remove what it deployed. The permission checks are in
// the handlers, so a refused attempt is audited with the registry it named.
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
// the error and returning false when there is none.
func hostedMavenRegistry(c *gin.Context, regs RegistryLookup) (registries.Registry, bool) {
	tenantID := c.Param("tenant_id")
	if !api.SameAdminTenant(c, tenantID) {
		return registries.Registry{}, false
	}
	reg, err := regs.Get(c.Request.Context(), tenantID, c.Param("registry_id"))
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
// @Description	Requires the `maven:publish` permission on `tenant_id`. Removes the version at
// @Description	once: every file answers 404 and the version leaves maven-metadata.xml. A
// @Description	removed release also gets a permanent tombstone, so the same version can never be
// @Description	deployed again, and its content is kept in storage. A snapshot is mutable content
// @Description	and a version that was never made available has nothing to protect: both are
// @Description	deleted outright. `mvn deploy`'s own protocol has no delete operation, so this is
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
		reg, ok := hostedMavenRegistry(c, regs)
		if !ok {
			return
		}
		principal := api.PrincipalFrom(c)
		groupID, artifactID, version := c.Param("group_id"), c.Param("artifact_id"), c.Param("version")
		name := groupID + ":" + artifactID
		if !e.adminPermitted(c, reg, rbac.PermissionMavenPublish, opRemove, name, version) {
			return
		}
		err := e.Store.RemoveVersion(c.Request.Context(), reg.TenantID, reg.ID, groupID, artifactID, version, principal.UserID, "")
		if errors.Is(err, mavenpackage.ErrNotFound) {
			e.adminRefuse(c, reg, opRemove, name, version, http.StatusNotFound, api.CodeNotFound, "no such deployed version")
			return
		}
		if err != nil {
			slog.ErrorContext(c.Request.Context(), "remove maven version failed", "name", name, "version", version, "err", err)
			e.adminRefuse(c, reg, opRemove, name, version, http.StatusInternalServerError, api.CodeInternalError, "internal error")
			return
		}
		e.report(c.Request.Context(), reg, principal, hosted.Event{Kind: hosted.EventDelete, Name: name, Version: version, Outcome: hosted.OutcomeSuccess})
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// PromoteResponse is a version after a promotion.
type PromoteResponse struct {
	GroupID    string `json:"group_id"`
	ArtifactID string `json:"artifact_id"`
	Version    string `json:"version"`
	// State is ready once the version is available to readers.
	State string `json:"state" enums:"staged,ready"`
} //@name MavenPromoteResponse

// versionActionHandler serves POST .../{version}:{action}. promote is the only
// action.
//
// @Summary		Promote a staged version of a hosted Maven registry
// @Description	Requires the `registries:admin` permission on `tenant_id`. Makes a staged
// @Description	version available to readers, whatever principal deployed it, for publishers
// @Description	that never upload maven-metadata.xml (curl, custom tooling). The version must
// @Description	have no file still being written, and the registry's signature policy applies:
// @Description	a signature that does not verify, or a missing or unverified one when the
// @Description	registry requires signatures, answers 400 and the version stays staged. A
// @Description	version that is already available is returned unchanged. For a snapshot, every
// @Description	staged build is promoted. Not gated on the hosted-registry license. Every
// @Description	attempt is audited, a refused one included. The path
// @Description	segment is the version followed by `:promote`, for example `1.0.0:promote`.
// @Tags			publish
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Registry ID"
// @Param			group_id		path	string	true	"Maven groupId"
// @Param			artifact_id		path	string	true	"Maven artifactId"
// @Param			version_action	path	string	true	"Version followed by :promote"
// @Success		200	{object}	PromoteResponse
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: the registry's signature policy refuses the version"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, version or action"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror, the version was removed or files are still being written"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/maven-packages/{group_id}/{artifact_id}/{version_action} [post]
func (e *Handler) versionActionHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		i := strings.LastIndex(c.Param("version_action"), ":")
		if i <= 0 || c.Param("version_action")[i+1:] != "promote" {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "unknown action; the only one is :promote")
			return
		}
		version := c.Param("version_action")[:i]
		reg, ok := hostedMavenRegistry(c, regs)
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
		c.JSON(http.StatusOK, PromoteResponse{GroupID: groupID, ArtifactID: artifactID, Version: v.Version, State: v.State})
	}
}
