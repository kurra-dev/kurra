package helmvirtual

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/helmchart"
	"github.com/kurra-dev/kurra/internal/helmregistry"
	"github.com/kurra-dev/kurra/internal/registry"
)

// requireHostedRegistryLicensed reports whether the calling principal's
// organization is licensed for entitlement.FeatureHostedRegistry, writing
// the admin API's standard error response and returning false if not. Only
// the writes that add content (CreateRegistryHandler and UploadChartHandler)
// call it. Reads and DeleteRegistryHandler stay ungated so an organization
// whose license lapsed keeps serving and can still remove what it has.
func requireHostedRegistryLicensed(c *gin.Context, entitlementChecker entitlement.Checker) bool {
	orgID := api.PrincipalFrom(c).OrganizationID
	licensed, err := entitlementChecker.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		api.WriteInternalError(c, err, "entitlement lookup")
		return false
	}
	if !licensed {
		api.WriteError(c, http.StatusForbidden, api.CodeForbidden, "hosted registries are not licensed for this organization")
		return false
	}
	return true
}

type createHelmRegistryRequest struct {
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
} //@name CreateHelmRegistryRequest

// helmRegistryResponse is a Helm registry plus the two URLs a tenant
// needs to actually use it: one for `helm push oci://...`/OCI clients,
// one for classic `helm repo add`.
type helmRegistryResponse struct {
	helmregistry.Registry
	OCIURL     string `json:"oci_url"`
	ClassicURL string `json:"classic_url"`
} //@name HelmRegistry

func newHelmRegistryResponse(reg helmregistry.Registry) helmRegistryResponse {
	return helmRegistryResponse{
		Registry:   reg,
		OCIURL:     "oci://" + reg.Hostname,
		ClassicURL: "https://" + reg.Hostname + "/",
	}
}

// CreateRegistryHandler creates a tenant-hosted virtual Helm registry. A
// POST-collection like kurra's own upstreams/credentials (a tenant can
// have many), not a PUT-singular resource.
//
// @Summary		Create a Helm registry
// @Description	Requires the `admin` role on `tenant_id`. Counts against the tenant's shared
// @Description	upstream/helm-registry hostname quota.
// @Tags			helm-registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string						true	"Tenant ID"
// @Param			body		body	createHelmRegistryRequest	true	"Registry name/hostname"
// @Success		201	{object}	helmRegistryResponse
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: malformed body"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: missing name or bad hostname"
// @Failure		403	{object}	api.ErrorEnvelope	"quota_exceeded: tenant has reached its upstream/helm-registry limit"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: hostname already in use"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/helm-registries [post]
func CreateRegistryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}
		if !requireHostedRegistryLicensed(c, deps.Entitlement) {
			return
		}

		var req createHelmRegistryRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid request body")
			return
		}
		var details []api.FieldError
		if req.Name == "" {
			details = append(details, api.FieldError{Field: "name", Message: "is required"})
		}
		if !api.IsValidHostname(req.Hostname) {
			details = append(details, api.FieldError{Field: "hostname", Message: "must not contain whitespace or a scheme/path"})
		}
		if len(details) > 0 {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError,
				"name is required and hostname must not contain whitespace or a scheme/path", details...)
			return
		}
		if !api.HostnameQuotaOK(c, deps.Deps, tenantID) {
			return
		}

		reg, err := deps.HelmRegistries.CreateRegistry(c.Request.Context(), tenantID, req.Name, req.Hostname)
		if errors.Is(err, helmregistry.ErrHostnameTaken) {
			api.WriteError(c, http.StatusConflict, api.CodeConflict, "hostname already in use")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "create helm registry")
			return
		}
		c.JSON(http.StatusCreated, newHelmRegistryResponse(reg))
	}
}

// ListRegistriesHandler lists a tenant's virtual Helm registries.
//
// @Summary		List Helm registries
// @Description	Requires the `read_only` role on `tenant_id`.
// @Tags			helm-registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	object{data=[]helmRegistryResponse}
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/helm-registries [get]
func ListRegistriesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		regs, err := deps.HelmRegistries.ListRegistries(c.Request.Context(), tenantID)
		if err != nil {
			api.WriteInternalError(c, err, "list helm registries")
			return
		}
		out := make([]helmRegistryResponse, len(regs))
		for i, r := range regs {
			out[i] = newHelmRegistryResponse(r)
		}
		c.JSON(http.StatusOK, gin.H{"data": out})
	}
}

// GetRegistryHandler returns one of a tenant's virtual Helm registries.
//
// @Summary		Get a Helm registry
// @Description	Requires the `read_only` role on `tenant_id`.
// @Tags			helm-registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Success		200	{object}	helmRegistryResponse
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: helm registry not found"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/helm-registries/{registry_id} [get]
func GetRegistryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		reg, err := deps.HelmRegistries.GetRegistry(c.Request.Context(), tenantID, c.Param("registry_id"))
		if errors.Is(err, helmregistry.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "helm registry not found")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "helm registry lookup")
			return
		}
		c.JSON(http.StatusOK, newHelmRegistryResponse(reg))
	}
}

// DeleteRegistryHandler deletes a tenant's virtual Helm registry —
// cascading its hostname claim, OCI tag index, and classic chart catalog,
// first synchronously deleting every blob/manifest those rows currently
// reference (gcRegistryStorage — see gc.go) while they're still around to
// enumerate. That GC pass runs before the row deletion, not after, on
// purpose: it needs the very rows DeleteRegistry is about to remove as
// its source of what to clean up.
//
// @Summary		Delete a Helm registry
// @Description	Requires the `admin` role on `tenant_id`. Garbage-collects every blob/manifest the
// @Description	registry's OCI tag index and classic chart catalog reference first.
// @Tags			helm-registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Success		204	"no body"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: helm registry not found"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/helm-registries/{registry_id} [delete]
func DeleteRegistryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		ctx := c.Request.Context()
		registryID := c.Param("registry_id")
		reg, err := deps.HelmRegistries.GetRegistry(ctx, tenantID, registryID)
		if errors.Is(err, helmregistry.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "helm registry not found")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "helm registry lookup")
			return
		}

		gcRegistryStorage(ctx, deps, api.PrincipalFrom(c), reg.ID)

		if err := deps.HelmRegistries.DeleteRegistry(ctx, tenantID, registryID); err != nil {
			api.WriteInternalError(c, err, "delete helm registry")
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// ListChartsHandler lists a Helm registry's classic chart catalog
// (internal/helmchart). A chart pushed via `helm push oci://...` shows
// up here too — see sync.go — as long as its repository/tag came from
// the OCI push itself and not some other tenant-chosen mapping; charts
// reachable only through a nested OCI repository path (rather than the
// bare chart name) still need GET /v2/<repo>/tags/list to discover,
// since this list is keyed by chart name/version, not by repository path.
//
// @Summary		List a Helm registry's charts
// @Description	Requires the `read_only` role on `tenant_id`. Includes charts pushed via
// @Description	`helm push oci://...` as well as the classic upload endpoint below.
// @Tags			helm-registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Success		200	{object}	object{data=[]helmchart.Chart}
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: helm registry not found"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/helm-registries/{registry_id}/charts [get]
func ListChartsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}

		reg, err := deps.HelmRegistries.GetRegistry(c.Request.Context(), tenantID, c.Param("registry_id"))
		if errors.Is(err, helmregistry.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "helm registry not found")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "helm registry lookup")
			return
		}

		charts, err := deps.HelmCharts.ListCharts(c.Request.Context(), reg.ID)
		if err != nil {
			api.WriteInternalError(c, err, "list charts")
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": charts})
	}
}

// helmMaxChartBytes bounds an uploaded chart archive — real charts are
// small tarballs; generous headroom, not a real limit, same posture as
// kurra's own OCI manifest size cap.
const helmMaxChartBytes = 64 << 20

// UploadChartHandler accepts a multipart chart upload ("chart" file
// field, a raw .tgz), parses Chart.yaml out of it (internal/helmchart),
// stores the raw bytes as a blob (the same storage key scheme OCI blobs
// use — see classic.go's download handler), and upserts the classic
// catalog entry. Re-uploading the same name+version overwrites, matching
// manifesttag.Store.UpsertTag's "repointing is normal" posture.
//
// @Summary		Upload a chart
// @Description	Requires the `member` role on `tenant_id`. Multipart body, one "chart" file field
// @Description	carrying a raw .tgz. Re-uploading the same name+version overwrites it.
// @Tags			helm-registries
// @Produce		json
// @Security		BearerAuth
// @Accept			multipart/form-data
// @Param			tenant_id	path		string	true	"Tenant ID"
// @Param			registry_id	path		string	true	"Registry ID"
// @Param			chart		formData	file	true	"Chart archive (.tgz)"
// @Success		201	{object}	helmchart.Chart
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: missing/oversized/unreadable multipart field"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid chart archive"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: helm registry not found"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/helm-registries/{registry_id}/charts [post]
func UploadChartHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !api.SameAdminTenant(c, tenantID) {
			return
		}
		if !requireHostedRegistryLicensed(c, deps.Entitlement) {
			return
		}

		reg, err := deps.HelmRegistries.GetRegistry(c.Request.Context(), tenantID, c.Param("registry_id"))
		if errors.Is(err, helmregistry.ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "helm registry not found")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "helm registry lookup")
			return
		}

		fh, err := c.FormFile("chart")
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "multipart 'chart' file field is required")
			return
		}
		if fh.Size > helmMaxChartBytes {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "chart archive too large")
			return
		}
		f, err := fh.Open()
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "unreadable chart upload")
			return
		}
		defer func() { _ = f.Close() }()

		body, err := io.ReadAll(io.LimitReader(f, helmMaxChartBytes))
		if err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "chart upload read failed")
			return
		}

		md, err := helmchart.ParseArchive(bytes.NewReader(body))
		if err != nil {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, fmt.Sprintf("invalid chart archive: %s", err.Error()))
			return
		}
		if md.Name == "" || registry.HasPathTraversalSegment(md.Name) || registry.HasPathTraversalSegment(md.Version) {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, "invalid chart name or version in Chart.yaml")
			return
		}

		sum := sha256.Sum256(body)
		digest := "sha256:" + hex.EncodeToString(sum[:])

		principal := api.PrincipalFrom(c)
		ctx := c.Request.Context()
		art := registry.Artifact{Ecosystem: "helm", Name: md.Name, Path: "blobs/" + digest, UpstreamID: reg.ID}
		if _, err := deps.Gateway.PutDirect(ctx, principal, art, bytes.NewReader(body)); err != nil {
			api.WriteInternalError(c, err, "chart write")
			return
		}

		// Captured before the upsert below overwrites it — see
		// helmVirtualManifestPutHandler's identical pattern (oci.go).
		var oldDigest string
		if old, err := deps.HelmCharts.GetChart(ctx, reg.ID, md.Name, md.Version); err == nil {
			oldDigest = old.ContentDigest
		}

		chart, err := deps.HelmCharts.UpsertChart(ctx, reg.ID, md, digest, int64(len(body)))
		if err != nil {
			api.WriteInternalError(c, err, "chart catalog write")
			return
		}

		// Best-effort, detached from the request — see gc.go.
		gcCtx := context.WithoutCancel(ctx)
		if oldDigest != "" && oldDigest != digest {
			go gcClassicChartBlob(gcCtx, deps, principal, reg.ID, md.Name, oldDigest)
		}

		// Makes this chart `helm pull oci://...`-able too — see sync.go.
		go syncOCICatalogFromClassicUpload(gcCtx, deps, principal, reg.ID, md, digest, int64(len(body)))

		c.JSON(http.StatusCreated, chart)
	}
}
