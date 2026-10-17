package ocihosted

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

// RegistryLookup finds a registry of a tenant by id (registries.Store). GetAny
// also finds a removed registry, for purging its content.
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
	GetAny(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// AdminResult is what an administrator's removal, restore or purge of hosted
// Docker content did.
type AdminResult struct {
	// Repository is the repository the call acted on.
	Repository string `json:"repository"`
	// State is the state the listed manifests are in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Digests are the manifests the call acted on.
	Digests []string `json:"digests"`
} //@name DockerImageAdminResult

// RemoveRequest is the body of the image removal call.
type RemoveRequest struct {
	// Repository is the repository name, such as "team/app".
	Repository string `json:"repository"`
	// Reference is a manifest digest or a tag of the repository. The manifest
	// it names is removed with every tag that points at it. Every live
	// manifest of the repository is removed when it is empty.
	Reference string `json:"reference,omitempty"`
	// Reason is recorded on the removal tombstone.
	Reason string `json:"reason,omitempty"`
} //@name DockerImageRemoveRequest

// RestoreRequest is the body of the image restore call.
type RestoreRequest struct {
	Repository string `json:"repository"`
	// Digest is the digest of the removed manifest.
	Digest string `json:"digest"`
} //@name DockerImageRestoreRequest

// PurgeRequest is the body of the image purge call.
type PurgeRequest struct {
	Repository string `json:"repository"`
	// Digest is the digest of one removed manifest. Every removed manifest of
	// the repository is purged when it is empty.
	Digest string `json:"digest,omitempty"`
} //@name DockerImagePurgeRequest

// RegisterRoutes registers the admin-API endpoints that remove, restore and
// purge hosted Docker images. None of them checks the license: a lapsed
// organization can still remove, restore and purge what it pushed. Removal
// needs oci:delete, restore registries:admin, purge registries:hard_delete.
func (h *Handler) RegisterRoutes(admin *gin.RouterGroup, regs RegistryLookup) {
	if regs == nil {
		return
	}
	group := admin.Group("/tenants/:tenant_id/registries/:registry_id/docker-images")
	purge := api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete)
	group.POST("/remove", api.RequireAdminPermission(rbac.PermissionOCIDelete), h.removeHandler(regs))
	group.POST("/restore", api.RequireAdminPermission(rbac.PermissionRegistriesAdmin), h.restoreHandler(regs))
	group.POST("/purge", purge, h.purgeHandler(regs))
}

// hostedDockerRegistry loads the hosted Docker registry of an admin call,
// writing the error and returning false when there is none. includeRemoved
// also finds a removed registry, for purging.
func hostedDockerRegistry(c *gin.Context, regs RegistryLookup, includeRemoved bool) (registries.Registry, bool) {
	tenantID := c.Param("tenant_id")
	if !api.SameAdminTenant(c, tenantID) {
		return registries.Registry{}, false
	}
	id := c.Param("registry_id")
	if uuid.Validate(id) != nil {
		api.RegistryNotFound(c)
		return registries.Registry{}, false
	}
	lookup := regs.Get
	if includeRemoved {
		lookup = regs.GetAny
	}
	reg, err := lookup(c.Request.Context(), tenantID, id)
	if err != nil || reg.Ecosystem != registries.Docker {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, "docker registry lookup")
			return reg, false
		}
		api.RegistryNotFound(c)
		return reg, false
	}
	if reg.Kind != registries.KindHosted {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; only a hosted registry holds images")
		return reg, false
	}
	return reg, true
}

// adminCall loads the registry and binds the body of an admin call, then
// builds the registry's engine.
func (h *Handler) adminCall(c *gin.Context, regs RegistryLookup, includeRemoved bool, body any) (registries.Registry, *ociregistry.Engine, bool) {
	reg, ok := hostedDockerRegistry(c, regs, includeRemoved)
	if !ok {
		return reg, nil, false
	}
	if err := c.ShouldBindJSON(body); err != nil {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid request body")
		return reg, nil, false
	}
	eng, err := h.newEngine(c.Request.Context(), reg)
	switch {
	case api.IsBucketNotConfigured(err):
		api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeBucketNotConfigured, api.BucketNotConfiguredMessage)
		return reg, nil, false
	case err != nil:
		api.WriteInternalError(c, err, "docker registry engine")
		return reg, nil, false
	}
	return reg, eng, true
}

// invalid answers a 422 for a field of an admin body.
func invalid(c *gin.Context, field, message string) {
	api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, field+" "+message,
		api.FieldError{Field: field, Message: message})
}

func validRepository(c *gin.Context, repo string) bool {
	if !ociregistry.ValidName(repo) {
		invalid(c, "repository", "must be a repository name such as team/app: lowercase letters and digits with . _ - separators, / between components")
		return false
	}
	return true
}

func validDigest(c *gin.Context, digest string, required bool) bool {
	if digest == "" && !required {
		return true
	}
	if !ociregistry.ValidDigest(digest) {
		invalid(c, "digest", "must be a sha256 digest such as sha256:<64 hex digits>")
		return false
	}
	return true
}

// writeAdminError maps the engine's errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	var re *ociregistry.Error
	switch {
	case errors.Is(err, ociregistry.ErrNotFound):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such image in the repository")
	case errors.Is(err, ociregistry.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the image is not removed; remove it first (restore and purge need removed images)")
	case errors.Is(err, ociregistry.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the image was purged; its content is gone and it cannot be restored")
	case errors.Is(err, ociregistry.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed image has ended; it can no longer be restored")
	case errors.Is(err, ociregistry.ErrIncomplete):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "a blob or manifest the removed image names was deleted since; it cannot be restored")
	case errors.As(err, &re) && re.Status == http.StatusNotFound:
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such repository or image")
	case errors.As(err, &re) && re.Status == http.StatusBadRequest:
		api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, re.Message)
	default:
		api.WriteInternalError(c, err, what)
	}
}

const removedByAdmin = "removed by an administrator"

func quoteList(items []string) string { return strconv.Quote(strings.Join(items, ",")) }

// reportAdmin audits an administrator's change through the governance seam.
func (h *Handler) reportAdmin(c *gin.Context, reg registries.Registry, ev hosted.Event, digests []string) {
	ev.Registry = reg
	ev.Outcome = hosted.OutcomeSuccess
	if len(digests) == 1 {
		ev.Version = digests[0]
	}
	ev.Detail = "via=admin digests=" + quoteList(digests) + ev.Detail
	h.report(c.Request.Context(), reg, api.PrincipalFrom(c), ev)
}

// @Summary		Remove a Docker image from a hosted registry
// @Description	Requires the `oci:delete` permission on `tenant_id`. Soft-removes the manifest
// @Description	`reference` (a digest or a tag) names, with every tag that points at it, or every
// @Description	manifest of the repository when `reference` is empty. The image answers 404 at once
// @Description	by tag and by digest, leaves tag listings and referrers, and the layers only it names
// @Description	can no longer be read. The digest is tombstoned for good, so the same manifest cannot
// @Description	be pushed to the repository again until it is restored; a tag can be pushed to a
// @Description	different image. The content is kept until it is purged, so the image can be restored
// @Description	within the registry's `retention_days`. Allowed whatever the license state. Clients
// @Description	that already pulled the image keep their copy.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Docker registry ID"
// @Param			body		body	RemoveRequest	true	"Repository, optional reference, optional reason"
// @Success		200	{object}	DockerImageAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, repository or live image"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid repository or reference"
// @Failure		424	{object}	api.ErrorEnvelope	"conflict: the tenant has no storage bucket"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/docker-images/remove [post]
func (h *Handler) removeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req RemoveRequest
		reg, eng, ok := h.adminCall(c, regs, false, &req)
		if !ok {
			return
		}
		if !validRepository(c, req.Repository) {
			return
		}
		if ref := req.Reference; ref != "" && !ociregistry.ValidDigest(ref) && !ociregistry.ValidTag(ref) {
			invalid(c, "reference", "must be a sha256 digest or a tag")
			return
		}
		reason := req.Reason
		if reason == "" {
			reason = removedByAdmin
		}
		digests, err := eng.RemoveManifests(c.Request.Context(), req.Repository, req.Reference, actor(api.PrincipalFrom(c)), reason)
		if err != nil {
			writeAdminError(c, err, "remove docker image")
			return
		}
		h.reportAdmin(c, reg, hosted.Event{Kind: hosted.EventDelete, Name: auditText(req.Repository), Detail: " state=removed"}, digests)
		c.JSON(http.StatusOK, AdminResult{Repository: req.Repository, State: "removed", Digests: digests})
	}
}

// @Summary		Restore a removed Docker image
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed image
// @Description	back within the registry's `retention_days` of its removal: it is served again with
// @Description	the tags its removal took, and its digest tombstone is cleared so the image can be
// @Description	pushed again. An image past its retention, a purged one, or one whose layers were
// @Description	deleted since is a 409. Allowed whatever the license state.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Docker registry ID"
// @Param			body		body	RestoreRequest	true	"Repository and digest"
// @Success		200	{object}	DockerImageAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, repository or image"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, incomplete, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid repository or digest"
// @Failure		424	{object}	api.ErrorEnvelope	"conflict: the tenant has no storage bucket"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/docker-images/restore [post]
func (h *Handler) restoreHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req RestoreRequest
		reg, eng, ok := h.adminCall(c, regs, false, &req)
		if !ok {
			return
		}
		if !validRepository(c, req.Repository) || !validDigest(c, req.Digest, true) {
			return
		}
		if err := eng.RestoreManifest(c.Request.Context(), req.Repository, req.Digest, reg.RetentionDays); err != nil {
			writeAdminError(c, err, "restore docker image")
			return
		}
		h.reportAdmin(c, reg, hosted.Event{Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: auditText(req.Repository)}, []string{req.Digest})
		c.JSON(http.StatusOK, AdminResult{Repository: req.Repository, State: "ready", Digests: []string{req.Digest}})
	}
}

// @Summary		Purge removed Docker images
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: deletes
// @Description	one removed image (or every removed image of the repository when `digest` is empty)
// @Description	for good and deletes its manifest from storage, unless another repository of the
// @Description	registry still holds the digest. Layers nothing refers to any more are deleted by
// @Description	the registry's garbage collection once their grace period has passed. A permanent
// @Description	purged tombstone stays, so the digest can never be pushed again, and a purged image
// @Description	cannot be restored. The image must be removed first (a live one is a 409). Allowed
// @Description	whatever the license state, and on a removed registry.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Docker registry ID"
// @Param			body		body	PurgeRequest	true	"Repository and optional digest"
// @Success		200	{object}	DockerImageAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry, repository or removed image"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the image is not removed, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid repository or digest"
// @Failure		424	{object}	api.ErrorEnvelope	"conflict: the tenant has no storage bucket"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/docker-images/purge [post]
func (h *Handler) purgeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req PurgeRequest
		reg, eng, ok := h.adminCall(c, regs, true, &req)
		if !ok {
			return
		}
		if !validRepository(c, req.Repository) || !validDigest(c, req.Digest, false) {
			return
		}
		digests, err := eng.PurgeManifests(c.Request.Context(), req.Repository, req.Digest)
		if err != nil && len(digests) == 0 {
			writeAdminError(c, err, "purge docker image")
			return
		}
		h.reportAdmin(c, reg, hosted.Event{Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: auditText(req.Repository)}, digests)
		if err != nil {
			// The manifests are purged; deleting their objects failed and is
			// retried by garbage collection.
			api.WriteInternalError(c, err, "delete purged docker image objects")
			return
		}
		c.JSON(http.StatusOK, AdminResult{Repository: req.Repository, State: "purged", Digests: digests})
	}
}
