// oci_images.go exposes internal/ociimage's tag/manifest-structure
// bookkeeping to the admin API — the package detail page's tag-based
// Version selector and Layers panel for docker/helm repos. See
// internal/ociimage's package doc for why this is separate from
// internal/api/artifacts.go's catalog-backed endpoints: a tag-addressed
// pull never populates cached_artifacts at all, so this data has no
// other home.
package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/pagination"
)

type ociTagSummary struct {
	Tag            string    `json:"tag"`
	ManifestDigest string    `json:"manifest_digest"`
	MediaType      string    `json:"media_type"`
	ResolvedAt     time.Time `json:"resolved_at"`
} //@name OciTag

func ociTagToSummary(t ociimage.Tag) ociTagSummary {
	return ociTagSummary{
		Tag:            t.Tag,
		ManifestDigest: t.ManifestDigest,
		MediaType:      t.MediaType,
		ResolvedAt:     t.ResolvedAt,
	}
}

// ociManifestEntrySummary is one row of a manifest's structure — a
// config blob, a layer, or (role "manifest") a multi-arch index's
// per-platform child manifest, in which case Platform is set and
// Digest/SizeBytes/MediaType describe that child manifest itself, not a
// layer. ImageSizeBytes is set only on such a child kurra has recorded the
// structure of: the compressed size of its config and layers, which is the
// size a registry page shows for that platform.
type ociManifestEntrySummary struct {
	Role           string `json:"role"`
	Position       int    `json:"position"`
	Digest         string `json:"digest"`
	MediaType      string `json:"media_type"`
	SizeBytes      int64  `json:"size_bytes"`
	Platform       string `json:"platform,omitempty"`
	ImageSizeBytes *int64 `json:"image_size_bytes,omitempty"`
} //@name OciManifestEntry

func ociManifestEntryToSummary(e ociimage.ManifestEntry) ociManifestEntrySummary {
	return ociManifestEntrySummary{
		Role:      string(e.Role),
		Position:  e.Position,
		Digest:    e.Digest,
		MediaType: e.MediaType,
		SizeBytes: e.SizeBytes,
		Platform:  e.Platform,
	}
}

// ociImageHistoryEntrySummary is one entry of an image config's "history"
// array. empty_layer entries don't necessarily line up one-to-one with a
// manifest's layer entries — an image can have history steps that added
// no layer.
type ociImageHistoryEntrySummary struct {
	Position   int    `json:"position"`
	Created    string `json:"created"`
	CreatedBy  string `json:"created_by"`
	Author     string `json:"author"`
	Comment    string `json:"comment"`
	EmptyLayer bool   `json:"empty_layer"`
} //@name OciImageHistoryEntry

func ociImageHistoryEntryToSummary(e ociimage.HistoryEntry) ociImageHistoryEntrySummary {
	return ociImageHistoryEntrySummary{
		Position:   e.Position,
		Created:    e.Created,
		CreatedBy:  e.CreatedBy,
		Author:     e.Author,
		Comment:    e.Comment,
		EmptyLayer: e.EmptyLayer,
	}
}

// ociChartMaintainerSummary, ociChartDependencySummary, and
// ociChartMetadataSummary carry a Helm chart's Chart.yaml-derived
// metadata — the Helm equivalent of an image's build history.
type ociChartMaintainerSummary struct {
	Name  string `json:"name"`
	Email string `json:"email"`
} //@name OciChartMaintainer

type ociChartDependencySummary struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	Repository string `json:"repository"`
} //@name OciChartDependency

type ociChartMetadataSummary struct {
	Version      string                      `json:"version"`
	AppVersion   string                      `json:"app_version"`
	Description  string                      `json:"description"`
	Maintainers  []ociChartMaintainerSummary `json:"maintainers"`
	Dependencies []ociChartDependencySummary `json:"dependencies"`
} //@name OciChartMetadata

func ociChartMetadataToSummary(m ociimage.ChartMetadata) ociChartMetadataSummary {
	maintainers := make([]ociChartMaintainerSummary, len(m.Maintainers))
	for i, mn := range m.Maintainers {
		maintainers[i] = ociChartMaintainerSummary{Name: mn.Name, Email: mn.Email}
	}
	dependencies := make([]ociChartDependencySummary, len(m.Dependencies))
	for i, d := range m.Dependencies {
		dependencies[i] = ociChartDependencySummary{Name: d.Name, Version: d.Version, Repository: d.Repository}
	}
	return ociChartMetadataSummary{
		Version:      m.Version,
		AppVersion:   m.AppVersion,
		Description:  m.Description,
		Maintainers:  maintainers,
		Dependencies: dependencies,
	}
}

// ociAddressed is the catalog ecosystem the OCI image endpoints' ecosystem and
// hosted name, writing a 400 when they are invalid.
func ociAddressed(c *gin.Context) (string, bool) {
	ecosystem, err := AddressedEcosystem(c)
	if err != nil {
		WriteError(c, http.StatusBadRequest, CodeBadRequest, err.Error())
		return "", false
	}
	return ecosystem, true
}

// @Summary		List one OCI repo's known tags
// @Description	Requires the `oci_images:read` permission on `tenant_id`. Returns the tag a user actually pulled for a docker/helm repository, not the raw manifest/blob digests the /artifacts/versions endpoint returns for every other ecosystem. Most-recently-resolved first. Empty (not 404) for a repo that's only ever been pulled by explicit digest, or for any non-OCI ecosystem.
// @Tags			artifacts
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			hosted		query	bool	false	"true for a repository pushed to a hosted registry, false (the default) for a mirror's"
// @Param			name		query	string	true	"Repository name"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]ociTagSummary,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: missing ecosystem/name, or an invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/oci-images/tags [get]
func listOCITagsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ecosystem, ok := ociAddressed(c)
		if !ok {
			return
		}
		name := c.Query("name")
		if ecosystem == "" || name == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem and name query parameters are required")
			return
		}
		reads, ecosystem := ociReadsFor(deps, ecosystem)
		if reads == nil {
			c.JSON(http.StatusOK, gin.H{"data": []ociTagSummary{}, "meta": paginationMeta{}})
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := ociimage.TagListFilter{Cursor: c.Query("cursor"), Limit: limit}
		page, err := reads.ListTags(c.Request.Context(), tenantID, ecosystem, name, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list oci tags")
			return
		}

		summaries := make([]ociTagSummary, len(page.Records))
		for i, t := range page.Records {
			summaries[i] = ociTagToSummary(t)
		}
		c.JSON(http.StatusOK, gin.H{
			"data": summaries,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// @Summary		Get one manifest's structure
// @Description	Requires the `oci_images:read` permission on `tenant_id`. Backs a package detail page's Layers panel: the config/layer/child-manifest breakdown of one manifest digest, recorded the last time kurra actually saw that manifest's bytes (a tag-addressed pull, a digest-addressed pull, or a push). Empty (not 404) for a digest kurra has never seen.
// @Tags			artifacts
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			hosted		query	bool	false	"true for a repository pushed to a hosted registry, false (the default) for a mirror's"
// @Param			name		query	string	true	"Repository name"
// @Param			digest		query	string	true	"Manifest digest (sha256:<hex>)"
// @Success		200	{object}	object{data=[]ociManifestEntrySummary}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: missing ecosystem/name/digest"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/oci-images/manifest [get]
func getOCIManifestHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ecosystem, ok := ociAddressed(c)
		if !ok {
			return
		}
		name, digest := c.Query("name"), c.Query("digest")
		if ecosystem == "" || name == "" || digest == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem, name, and digest query parameters are required")
			return
		}
		reads, ecosystem := ociReadsFor(deps, ecosystem)
		if reads == nil {
			c.JSON(http.StatusOK, gin.H{"data": []ociManifestEntrySummary{}})
			return
		}

		entries, err := reads.GetManifest(c.Request.Context(), tenantID, ecosystem, name, digest)
		if err != nil {
			WriteInternalError(c, err, "get oci manifest structure")
			return
		}

		summaries := make([]ociManifestEntrySummary, len(entries))
		for i, e := range entries {
			summaries[i] = ociManifestEntryToSummary(e)
			if e.Role != ociimage.RoleManifest {
				continue
			}
			size, err := recordedImageSize(c.Request.Context(), reads, tenantID, ecosystem, name, e.Digest)
			if err != nil {
				WriteInternalError(c, err, "get oci child manifest structure")
				return
			}
			summaries[i].ImageSizeBytes = size
		}
		c.JSON(http.StatusOK, gin.H{"data": summaries})
	}
}

// recordedImageSize sums the config and layer sizes of the child manifest
// digest, nil when kurra has never recorded its structure (a platform nobody
// pulled).
func recordedImageSize(ctx context.Context, reads ociReads, tenantID, ecosystem, name, digest string) (*int64, error) {
	entries, err := reads.GetManifest(ctx, tenantID, ecosystem, name, digest)
	if err != nil || len(entries) == 0 {
		return nil, err
	}
	var total int64
	for _, e := range entries {
		if e.Role == ociimage.RoleConfig || e.Role == ociimage.RoleLayer {
			total += e.SizeBytes
		}
	}
	return &total, nil
}

// @Summary		Get one image config's build history
// @Description	Requires the `oci_images:read` permission on `tenant_id`. Backs a package detail page's Layers panel: the per-layer "created by" command extracted from the image config blob's own "history" array, recorded the first time kurra downloaded that config blob from upstream, or read back from the tenant's cache the first time it is asked for. Empty (not 404) for a config digest this tenant has not cached.
// @Tags			artifacts
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			ecosystem		query	string	true	"Ecosystem"
// @Param			hosted			query	bool	false	"true for a repository pushed to a hosted registry, false (the default) for a mirror's"
// @Param			name			query	string	true	"Repository name"
// @Param			config_digest	query	string	true	"Image config blob digest (sha256:<hex>)"
// @Success		200	{object}	object{data=[]ociImageHistoryEntrySummary}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: missing ecosystem/name/config_digest"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/oci-images/history [get]
func getOCIImageHistoryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ecosystem, ok := ociAddressed(c)
		if !ok {
			return
		}
		name, configDigest := c.Query("name"), c.Query("config_digest")
		if ecosystem == "" || name == "" || configDigest == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem, name, and config_digest query parameters are required")
			return
		}
		reads, base := ociReadsFor(deps, ecosystem)
		if reads == nil {
			c.JSON(http.StatusOK, gin.H{"data": []ociImageHistoryEntrySummary{}})
			return
		}

		entries, err := reads.GetImageHistory(c.Request.Context(), tenantID, base, name, configDigest)
		if err != nil {
			WriteInternalError(c, err, "get oci image history")
			return
		}
		if len(entries) == 0 && base == ecosystem {
			// A mirror's config cached by a path that did not record its history.
			entries = backfillOCIImageHistory(c.Request.Context(), deps, tenantID, base, name, configDigest)
		}

		summaries := make([]ociImageHistoryEntrySummary, len(entries))
		for i, e := range entries {
			summaries[i] = ociImageHistoryEntryToSummary(e)
		}
		c.JSON(http.StatusOK, gin.H{"data": summaries})
	}
}

// @Summary		Get one Helm chart's Chart.yaml-derived metadata
// @Description	Requires the `oci_images:read` permission on `tenant_id`. Backs a package detail page's Chart metadata card: chart/app version, description, dependencies, and maintainers, extracted from the chart config blob's own JSON body, recorded the first time kurra downloaded that config blob from upstream. found is false (not 404) for a config digest kurra has never downloaded, downloaded before this was recorded, or that isn't a Helm chart config at all.
// @Tags			artifacts
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			ecosystem		query	string	true	"Ecosystem"
// @Param			hosted			query	bool	false	"true for a chart pushed to a hosted registry, false (the default) for a mirror's"
// @Param			name			query	string	true	"Repository name"
// @Param			config_digest	query	string	true	"Chart config blob digest (sha256:<hex>)"
// @Success		200	{object}	object{found=bool,data=ociChartMetadataSummary}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: missing ecosystem/name/config_digest"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/oci-images/chart-metadata [get]
func getOCIChartMetadataHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ecosystem, ok := ociAddressed(c)
		if !ok {
			return
		}
		name, configDigest := c.Query("name"), c.Query("config_digest")
		if ecosystem == "" || name == "" || configDigest == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem, name, and config_digest query parameters are required")
			return
		}
		reads, ecosystem := ociReadsFor(deps, ecosystem)
		if reads == nil {
			c.JSON(http.StatusOK, gin.H{"found": false, "data": ociChartMetadataSummary{}})
			return
		}

		meta, found, err := reads.GetChartMetadata(c.Request.Context(), tenantID, ecosystem, name, configDigest)
		if err != nil {
			WriteInternalError(c, err, "get oci chart metadata")
			return
		}

		c.JSON(http.StatusOK, gin.H{"found": found, "data": ociChartMetadataToSummary(meta)})
	}
}
