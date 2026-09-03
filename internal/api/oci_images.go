// oci_images.go exposes internal/ociimage's tag/manifest-structure
// bookkeeping to the admin API — the package detail page's tag-based
// Version selector and Layers panel for docker/helm repos. See
// internal/ociimage's package doc for why this is separate from
// internal/api/artifacts.go's catalog-backed endpoints: a tag-addressed
// pull never populates cached_artifacts at all, so this data has no
// other home.
package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ociimage"
)

type ociTagSummary struct {
	Tag            string    `json:"tag"`
	ManifestDigest string    `json:"manifest_digest"`
	MediaType      string    `json:"media_type"`
	ResolvedAt     time.Time `json:"resolved_at"`
}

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
// layer.
type ociManifestEntrySummary struct {
	Role      string `json:"role"`
	Position  int    `json:"position"`
	Digest    string `json:"digest"`
	MediaType string `json:"media_type"`
	SizeBytes int64  `json:"size_bytes"`
	Platform  string `json:"platform,omitempty"`
}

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

// @Summary		List one OCI repo's known tags
// @Description	Requires RoleReadOnly on tenant_id. Backs a package detail page's Version selector for a docker/helm repo — the tag a user actually pulled, not the raw manifest/blob digests internal/api/artifacts.go's /artifacts/versions returns for every other ecosystem. Most-recently-resolved first. Empty (not 404) for a repo that's only ever been pulled by explicit digest, or for any non-OCI ecosystem.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			name		query	string	true	"Repository name"
// @Success		200	{object}	object{data=[]ociTagSummary}
// @Failure		400	{object}	APIError	"bad_request: missing ecosystem/name"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/oci-images/tags [get]
func listOCITagsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ecosystem, name := c.Query("ecosystem"), c.Query("name")
		if ecosystem == "" || name == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem and name query parameters are required")
			return
		}
		if deps.OCIImages == nil {
			c.JSON(http.StatusOK, gin.H{"data": []ociTagSummary{}})
			return
		}

		tags, err := deps.OCIImages.ListTags(c.Request.Context(), tenantID, ecosystem, name)
		if err != nil {
			WriteInternalError(c, err, "list oci tags")
			return
		}

		summaries := make([]ociTagSummary, len(tags))
		for i, t := range tags {
			summaries[i] = ociTagToSummary(t)
		}
		c.JSON(http.StatusOK, gin.H{"data": summaries})
	}
}

// @Summary		Get one manifest's structure
// @Description	Requires RoleReadOnly on tenant_id. Backs a package detail page's Layers panel — the config/layer/child-manifest breakdown of one manifest digest, recorded the last time kurra actually saw that manifest's bytes (a tag-addressed pull, a digest-addressed pull, or a push). Empty (not 404) for a digest kurra has never seen.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			name		query	string	true	"Repository name"
// @Param			digest		query	string	true	"Manifest digest (sha256:<hex>)"
// @Success		200	{object}	object{data=[]ociManifestEntrySummary}
// @Failure		400	{object}	APIError	"bad_request: missing ecosystem/name/digest"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/oci-images/manifest [get]
func getOCIManifestHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ecosystem, name, digest := c.Query("ecosystem"), c.Query("name"), c.Query("digest")
		if ecosystem == "" || name == "" || digest == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem, name, and digest query parameters are required")
			return
		}
		if deps.OCIImages == nil {
			c.JSON(http.StatusOK, gin.H{"data": []ociManifestEntrySummary{}})
			return
		}

		entries, err := deps.OCIImages.GetManifest(c.Request.Context(), tenantID, ecosystem, name, digest)
		if err != nil {
			WriteInternalError(c, err, "get oci manifest structure")
			return
		}

		summaries := make([]ociManifestEntrySummary, len(entries))
		for i, e := range entries {
			summaries[i] = ociManifestEntryToSummary(e)
		}
		c.JSON(http.StatusOK, gin.H{"data": summaries})
	}
}
