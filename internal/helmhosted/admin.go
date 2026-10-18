package helmhosted

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// RegistryLookup finds a registry of a tenant by id (registries.Store). GetAny
// also finds a removed registry, for purging its content.
type RegistryLookup interface {
	Get(ctx context.Context, tenantID, id string) (registries.Registry, error)
	GetAny(ctx context.Context, tenantID, id string) (registries.Registry, error)
}

// ChartVersion is a live chart version of a hosted registry.
type ChartVersion struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	Repository    string `json:"repository"`
	ChartDigest   string `json:"chart_digest"`
	SizeBytes     int64  `json:"size_bytes"`
	HasProvenance bool   `json:"has_provenance"`
	// Provenance is what checking the chart's provenance file found when the
	// chart was published.
	Provenance ChartProvenance `json:"provenance"`
	PushedAt   time.Time       `json:"pushed_at"`
} //@name HelmChartVersion

// ChartProvenance is what checking a chart's provenance file against the keys
// registered on the registry found.
type ChartProvenance struct {
	// State is verified when a registered key vouches for the chart, unsigned
	// when it came with no provenance file, unverifiable when the registry had
	// no key to check the file against, and not_recorded for a chart published
	// before the check was kept. A file that does not verify refuses the
	// publish, so it is never listed.
	State string `json:"state" enums:"verified,unsigned,unverifiable,not_recorded"`
	// KeyID is the fingerprint of the registered key that vouched for the
	// chart; empty unless State is verified.
	KeyID string `json:"key_id,omitempty"`
	// Reason says why nothing vouched for the chart; empty when State is
	// verified.
	Reason string `json:"reason,omitempty"`
	// VerifiedAt is when the chart was checked.
	VerifiedAt *time.Time `json:"verified_at,omitempty"`
} //@name HelmChartProvenance

// provenanceOf is what the chart list says about a version's provenance check.
func provenanceOf(v Version) ChartProvenance {
	if v.Signature.State == "" {
		return ChartProvenance{State: "not_recorded"}
	}
	p := ChartProvenance{State: string(v.Signature.State), KeyID: v.Signature.KeyID, Reason: v.Signature.Reason}
	if !v.Signature.VerifiedAt.IsZero() {
		at := v.Signature.VerifiedAt
		p.VerifiedAt = &at
	}
	return p
}

// ChartAdminResult is what an administrator's removal, restore or purge of a
// chart version did.
type ChartAdminResult struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// State is the state the chart version is in now.
	State string `json:"state" enums:"ready,removed,purged"`
	// Digests are the manifests the call acted on.
	Digests []string `json:"digests"`
} //@name HelmChartAdminResult

// ChartRequest is the body of the removal, restore and purge calls.
type ChartRequest struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// Reason is recorded on the removal tombstone (removal only).
	Reason string `json:"reason,omitempty"`
} //@name HelmChartRequest

// RegisterRoutes registers the admin-API endpoints of hosted Helm registries:
// listing, uploading, removing, restoring and purging charts. Removal,
// restore and purge never check the license, so a lapsed organization can
// still remove what it has. Upload needs helm:publish and the license, listing
// helm:pull, removal helm:delete, restore registries:admin, purge
// registries:hard_delete.
func (h *Handler) RegisterRoutes(admin *gin.RouterGroup) {
	regs := h.cfg.Registries
	if regs == nil {
		return
	}
	group := admin.Group("/tenants/:tenant_id/registries/:registry_id/helm-charts")
	group.GET("", api.RequireAdminPermission(rbac.PermissionHelmPull), h.listHandler(regs))
	group.POST("", api.RequireAdminPermission(rbac.PermissionHelmPublish), h.uploadHandler(regs))
	group.POST("/remove", api.RequireAdminPermission(rbac.PermissionHelmDelete), h.removeHandler(regs))
	group.POST("/restore", api.RequireAdminPermission(rbac.PermissionRegistriesAdmin), h.restoreHandler(regs))
	group.POST("/purge", api.RequireAdminPermission(rbac.PermissionRegistriesHardDelete), h.purgeHandler(regs))
}

// hostedHelmRegistry loads the hosted Helm registry of an admin call, writing
// the error and returning false when there is none. includeRemoved also finds
// a removed registry, for purging.
func hostedHelmRegistry(c *gin.Context, regs RegistryLookup, includeRemoved bool) (registries.Registry, bool) {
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
	if err != nil || reg.Ecosystem != registries.Helm {
		if err != nil && !errors.Is(err, registries.ErrNotFound) {
			api.WriteInternalError(c, err, "helm registry lookup")
			return reg, false
		}
		api.RegistryNotFound(c)
		return reg, false
	}
	if reg.Kind != registries.KindHosted {
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "registry is a mirror; only a hosted registry holds charts")
		return reg, false
	}
	return reg, true
}

func invalid(c *gin.Context, field, message string) {
	api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, field+" "+message,
		api.FieldError{Field: field, Message: message})
}

// chartCall loads the registry and binds and validates the body of a removal,
// restore or purge, then builds the registry's engine.
func (h *Handler) chartCall(c *gin.Context, regs RegistryLookup, includeRemoved bool) (registries.Registry, ChartRequest, string, *ociregistry.Engine, bool) {
	var req ChartRequest
	reg, ok := hostedHelmRegistry(c, regs, includeRemoved)
	if !ok {
		return reg, req, "", nil, false
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid request body")
		return reg, req, "", nil, false
	}
	if !ValidChartName(req.Name) {
		invalid(c, "name", "must be a chart name: lowercase letters and digits separated by single ., _ or -")
		return reg, req, "", nil, false
	}
	key, err := VersionKey(req.Version)
	if err != nil {
		invalid(c, "version", "must be a semantic version")
		return reg, req, "", nil, false
	}
	eng, err := h.oci.NewEngine(c.Request.Context(), reg)
	switch {
	case api.IsBucketNotConfigured(err):
		api.WriteError(c, api.BucketNotConfiguredStatus, api.CodeBucketNotConfigured, api.BucketNotConfiguredMessage)
		return reg, req, "", nil, false
	case err != nil:
		api.WriteInternalError(c, err, "helm registry engine")
		return reg, req, "", nil, false
	}
	return reg, req, key, eng, true
}

// writeAdminError maps the engine's errors to the admin API's shapes.
func writeAdminError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, errNoSuchVersion), errors.Is(err, ociregistry.ErrNotFound):
		api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "no such chart version with live content in the registry")
	case errors.Is(err, ociregistry.ErrNotRemoved):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the chart version is not removed; remove it first (restore and purge need a removed version)")
	case errors.Is(err, ociregistry.ErrPurged):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the chart version was purged; its content is gone and it cannot be restored")
	case errors.Is(err, ociregistry.ErrRetentionEnded):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "the retention period of the removed chart version has ended; it can no longer be restored")
	case errors.Is(err, ociregistry.ErrIncomplete):
		api.WriteError(c, http.StatusConflict, api.CodeConflict, "a blob the removed chart version names was deleted since; it cannot be restored")
	default:
		api.WriteInternalError(c, err, what)
	}
}

var errNoSuchVersion = errors.New("helmhosted: no such chart version")

const removedByAdmin = "removed by an administrator"

// versionsOf returns the pushes of a chart version, errNoSuchVersion if there
// are none.
func (h *Handler) versionsOf(ctx context.Context, reg registries.Registry, name, key string) ([]Version, error) {
	vs, err := h.cfg.Charts.Versions(ctx, reg.TenantID, reg.ID, name, key)
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		return nil, errNoSuchVersion
	}
	return vs, nil
}

// RemoveVersion removes a chart version: every manifest the version was
// pushed as is soft-removed, so the version answers 404 at once on index.yaml,
// on download and on `helm pull oci://`, and its version tombstone stops it
// from being published again until a restore. It returns the digests removed;
// errNoSuchVersion if the registry never held the version, and
// ociregistry.ErrNotFound if all of it is removed already.
func (h *Handler) removeVersion(ctx context.Context, reg registries.Registry, eng *ociregistry.Engine, name, version, key, by, reason string) ([]string, error) {
	if _, err := h.versionsOf(ctx, reg, name, key); err != nil {
		return nil, err
	}
	// The tombstone goes first, so a push of the version either is refused
	// by it or recorded before the pushes are read below (Versions waits for
	// a Record in progress), and is removed with them.
	if _, _, err := h.cfg.Tombstones.Add(ctx, reg.TenantID, reg.ID, registries.Helm, name, version, tombstones.KindRemoved, reason, by); err != nil {
		return nil, err
	}
	vs, err := h.versionsOf(ctx, reg, name, key)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, v := range vs {
		ds, err := eng.RemoveManifests(ctx, v.Repo, v.ManifestDigest, by, reason)
		switch {
		case errors.Is(err, ociregistry.ErrNotFound):
			continue
		case err != nil:
			return removed, err
		}
		removed = append(removed, ds...)
	}
	if len(removed) == 0 {
		return nil, ociregistry.ErrNotFound
	}
	h.uncatalogChart(ctx, vs[0])
	return removed, nil
}

func actor(p auth.Principal) string {
	return p.Actor()
}

// reportAdmin audits a change an administrator or a ChartMuseum client made to
// a chart version, naming the way it was made.
func (h *Handler) reportAdmin(c *gin.Context, reg registries.Registry, via string, ev hosted.Event, digests []string) {
	ev.Outcome = hosted.OutcomeSuccess
	ev.Detail = "via=" + via + " digests=" + strconv.Quote(strings.Join(digests, ","))
	h.oci.Report(c.Request.Context(), reg, api.PrincipalFrom(c), ev)
}

// @Summary		List the charts of a hosted Helm registry
// @Description	Requires the `helm:pull` permission on `tenant_id`. Lists the live chart versions: the
// @Description	ones the repository index lists and `helm pull` can fetch. Removed versions are not listed.
// @Description	Each carries `provenance`: what checking its provenance file found when it was published.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Helm registry ID"
// @Success		200	{object}	map[string][]HelmChartVersion	"data: the live chart versions"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/helm-charts [get]
func (h *Handler) listHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedHelmRegistry(c, regs, false)
		if !ok {
			return
		}
		live, err := h.cfg.Charts.Live(c.Request.Context(), reg.TenantID, reg.ID)
		if err != nil {
			api.WriteInternalError(c, err, "list helm charts")
			return
		}
		out := make([]ChartVersion, len(live))
		for i, v := range live {
			out[i] = ChartVersion{Name: v.Name, Version: v.Version, Repository: v.Repo, ChartDigest: v.ChartDigest,
				SizeBytes: v.ChartSize, HasProvenance: v.ProvDigest != "", Provenance: provenanceOf(v), PushedAt: v.PushedAt}
		}
		c.JSON(http.StatusOK, gin.H{"data": out})
	}
}

// @Summary		Upload a chart to a hosted Helm registry
// @Description	Requires the `helm:publish` permission on `tenant_id` and a license that includes hosted
// @Description	registries. A multipart form with the chart archive in `chart` and an optional
// @Description	provenance file in `prov`. The chart name must be a valid OCI repository name
// @Description	(lowercase, else 422); a chart name lives in one repository of the registry, fixed by
// @Description	its first push, and a new name goes in the repository of its own name. In strict mode a
// @Description	reservation must cover the chart name. Uploading a version again is accepted when the
// @Description	chart is the same and refused (409) when its content differs, when the version was
// @Description	removed, or when it would drop an existing provenance file. A provenance file is checked
// @Description	against the OpenPGP keys registered on the registry: one that does not verify, or does not
// @Description	state the chart's digest, is refused (422), and so is a chart without a verified one when the
// @Description	registry's `signature_policy` is `require`. The chart is available to
// @Description	`helm pull oci://` and to the repository index.
// @Tags			registries
// @Accept			mpfd
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path		string	true	"Tenant ID"
// @Param			registry_id	path		string	true	"Hosted Helm registry ID"
// @Param			chart		formData	file	true	"Chart archive (.tgz)"
// @Param			prov		formData	file	false	"Provenance file (.tgz.prov)"
// @Success		201	{object}	HelmChartPublished
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: not a multipart form"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch, permission or strict mode; quota_exceeded: the license does not include hosted registries"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the version exists with other content, was removed, or the chart is bound to another repository"
// @Failure		413	{object}	api.ErrorEnvelope	"bad_request: the upload is too large"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: not a chart, or a name or version the registry cannot hold"
// @Failure		424	{object}	api.ErrorEnvelope	"conflict: the tenant has no storage bucket"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/helm-charts [post]
func (h *Handler) uploadHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, ok := hostedHelmRegistry(c, regs, false)
		if !ok {
			return
		}
		pub, uerr := h.upload(c, reg, api.PrincipalFrom(c))
		if uerr != nil {
			var fields []api.FieldError
			if uerr.field != "" {
				fields = append(fields, api.FieldError{Field: uerr.field, Message: uerr.message})
			}
			if uerr.status >= http.StatusInternalServerError {
				api.WriteError(c, uerr.status, uerr.code, "internal error")
				return
			}
			api.WriteError(c, uerr.status, uerr.code, uerr.message, fields...)
			return
		}
		c.JSON(http.StatusCreated, pub)
	}
}

// @Summary		Remove a chart version from a hosted Helm registry
// @Description	Requires the `helm:delete` permission on `tenant_id`. Soft-removes the chart
// @Description	version: it answers 404 at once on the repository index, on download and on
// @Description	`helm pull oci://`, with every manifest the version was pushed as. The version is
// @Description	tombstoned for good, so it cannot be published again (not under another repository
// @Description	either) until it is restored. The content is kept until it is purged, so the version
// @Description	can be restored within the registry's `retention_days`. Allowed whatever the license
// @Description	state. Clients that already pulled the chart keep their copy, and Helm caches
// @Description	downloaded charts, so a removal does not reach a client's cache.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Helm registry ID"
// @Param			body		body	HelmChartRequest	true	"Chart name, version and optional reason"
// @Success		200	{object}	HelmChartAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or live chart version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid name or version"
// @Failure		424	{object}	api.ErrorEnvelope	"conflict: the tenant has no storage bucket"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/helm-charts/remove [post]
func (h *Handler) removeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, key, eng, ok := h.chartCall(c, regs, false)
		if !ok {
			return
		}
		reason := req.Reason
		if reason == "" {
			reason = removedByAdmin
		}
		digests, err := h.removeVersion(c.Request.Context(), reg, eng, req.Name, req.Version, key, actor(api.PrincipalFrom(c)), reason)
		if err != nil {
			writeAdminError(c, err, "remove helm chart")
			return
		}
		h.reportAdmin(c, reg, "admin", hosted.Event{Kind: hosted.EventDelete, Name: req.Name, Version: req.Version}, digests)
		c.JSON(http.StatusOK, ChartAdminResult{Name: req.Name, Version: req.Version, State: "removed", Digests: digests})
	}
}

// @Summary		Restore a removed chart version
// @Description	Requires the `registries:admin` permission on `tenant_id`. Brings a removed chart
// @Description	version back within the registry's `retention_days` of its removal: it is served again
// @Description	by index.yaml, download and `helm pull oci://`, and its version tombstone is cleared so
// @Description	the same chart can be pushed again. A version past its retention, a purged one, or one
// @Description	whose content was deleted since is a 409. Allowed whatever the license state.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Helm registry ID"
// @Param			body		body	HelmChartRequest	true	"Chart name and version"
// @Success		200	{object}	HelmChartAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or chart version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: not removed, retention ended, purged, incomplete, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid name or version"
// @Failure		424	{object}	api.ErrorEnvelope	"conflict: the tenant has no storage bucket"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/helm-charts/restore [post]
func (h *Handler) restoreHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, key, eng, ok := h.chartCall(c, regs, false)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		vs, err := h.versionsOf(ctx, reg, req.Name, key)
		if err != nil {
			writeAdminError(c, err, "restore helm chart")
			return
		}
		var restored []string
		for _, v := range vs {
			err := eng.RestoreManifest(ctx, v.Repo, v.ManifestDigest, reg.RetentionDays)
			switch {
			case errors.Is(err, ociregistry.ErrNotRemoved), errors.Is(err, ociregistry.ErrNotFound):
				continue
			case err != nil:
				writeAdminError(c, err, "restore helm chart")
				return
			}
			restored = append(restored, v.ManifestDigest)
		}
		if len(restored) == 0 {
			writeAdminError(c, ociregistry.ErrNotRemoved, "restore helm chart")
			return
		}
		if _, err := h.cfg.Tombstones.ClearRemoved(ctx, reg.TenantID, reg.ID, registries.Helm, req.Name, req.Version); err != nil {
			api.WriteInternalError(c, err, "clear helm chart tombstone")
			return
		}
		h.catalogChart(ctx, vs[0])
		h.reportAdmin(c, reg, "admin", hosted.Event{Kind: hosted.EventChange, Action: audit.ActionHostedRestore, Name: req.Name, Version: req.Version}, restored)
		c.JSON(http.StatusOK, ChartAdminResult{Name: req.Name, Version: req.Version, State: "ready", Digests: restored})
	}
}

// @Summary		Purge a removed chart version
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: deletes
// @Description	the removed chart version's manifests for good and its stored manifest objects. The
// @Description	chart layer is deleted by the registry's garbage collection once nothing refers to it
// @Description	and its grace period has passed. A permanent purged tombstone stays, so the version can
// @Description	never be published again, and a purged version cannot be restored. The version must be
// @Description	removed first (a live one is a 409). Allowed whatever the license state, and on a
// @Description	removed registry.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Hosted Helm registry ID"
// @Param			body		body	HelmChartRequest	true	"Chart name and version"
// @Success		200	{object}	HelmChartAdminResult
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: registry or removed chart version"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: the version is not removed, or the registry is a mirror"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid name or version"
// @Failure		424	{object}	api.ErrorEnvelope	"conflict: the tenant has no storage bucket"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/helm-charts/purge [post]
func (h *Handler) purgeHandler(regs RegistryLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg, req, key, eng, ok := h.chartCall(c, regs, true)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		vs, err := h.versionsOf(ctx, reg, req.Name, key)
		if err != nil {
			writeAdminError(c, err, "purge helm chart")
			return
		}
		var purged []string
		var failure error
		for _, v := range vs {
			ds, err := eng.PurgeManifests(ctx, v.Repo, v.ManifestDigest)
			switch {
			case errors.Is(err, ociregistry.ErrNotFound) && len(ds) == 0:
				continue
			case err != nil && len(ds) == 0:
				writeAdminError(c, err, "purge helm chart")
				return
			case err != nil:
				failure = err
			}
			purged = append(purged, ds...)
		}
		if len(purged) == 0 {
			writeAdminError(c, ociregistry.ErrNotFound, "purge helm chart")
			return
		}
		if _, _, err := h.cfg.Tombstones.Add(ctx, reg.TenantID, reg.ID, registries.Helm, req.Name, req.Version,
			tombstones.KindPurged, "purged by an administrator", actor(api.PrincipalFrom(c))); err != nil {
			api.WriteInternalError(c, err, "write helm chart tombstone")
			return
		}
		h.reportAdmin(c, reg, "admin", hosted.Event{Kind: hosted.EventChange, Action: audit.ActionHostedPurge, Name: req.Name, Version: req.Version}, purged)
		if failure != nil {
			// The manifests are purged; deleting their objects failed and is
			// retried by garbage collection.
			api.WriteInternalError(c, failure, "delete purged helm chart objects")
			return
		}
		c.JSON(http.StatusOK, ChartAdminResult{Name: req.Name, Version: req.Version, State: "purged", Digests: purged})
	}
}

// HandleDelete answers DELETE /helm/<slug>/api/charts/<name>/<version>, the
// ChartMuseum removal: the same removal as an administrator's, with the same
// permanent tombstone and the same restore.
//
// @Summary		Remove a chart version (ChartMuseum API)
// @Description	Requires the `helm:delete` permission. Removes the chart version as an administrator's
// @Description	removal does (see the admin API): it answers 404 at once, can be restored within the
// @Description	registry's retention, and cannot be published again until restored. Allowed whatever
// @Description	the license state.
// @Tags			helm-classic
// @Produce		json
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			name	path	string	true	"Chart name"
// @Param			version	path	string	true	"Chart version"
// @Success		200		{object}	map[string]bool	"deleted"
// @Failure		403		{object}	map[string]string	"missing permission"
// @Failure		404		{object}	map[string]string	"no such live chart version"
// @Router			/helm/{slug}/api/charts/{name}/{version} [delete]
func (h *Handler) HandleDelete(c *gin.Context, name, version string) {
	reg, principal := api.RegistryFrom(c), api.PrincipalFrom(c)
	ctx := c.Request.Context()
	if !api.HasPermission(principal, rbac.PermissionHelmDelete) {
		e := &uploadError{status: http.StatusForbidden, code: api.CodeForbidden, message: "insufficient permission: this token lacks the " + string(rbac.PermissionHelmDelete) + " permission"}
		h.reportRefused(ctx, reg, principal, name, version, e)
		c.JSON(e.status, gin.H{"error": e.message})
		return
	}
	key, err := VersionKey(version)
	if err != nil || !ValidChartName(name) {
		c.JSON(http.StatusNotFound, gin.H{"error": "no such chart version"})
		return
	}
	eng, err := h.oci.NewEngine(ctx, reg)
	if api.IsBucketNotConfigured(err) {
		c.JSON(api.BucketNotConfiguredStatus, gin.H{"error": api.BucketNotConfiguredMessage})
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "helm delete: building the engine failed", "registry_id", reg.ID, "err", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	digests, err := h.removeVersion(ctx, reg, eng, name, version, key, actor(principal), "removed with a ChartMuseum DELETE request")
	switch {
	case errors.Is(err, errNoSuchVersion), errors.Is(err, ociregistry.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "no such chart version"})
		return
	case err != nil:
		slog.ErrorContext(ctx, "helm delete: removing the chart version failed", "registry_id", reg.ID, "err", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	h.reportAdmin(c, reg, "chartmuseum", hosted.Event{Kind: hosted.EventDelete, Name: name, Version: version}, digests)
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}
