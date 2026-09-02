// artifacts.go implements OSS artifact search and inspection over
// internal/catalog — the first endpoint to actually use
// contributing/api.md §9's cursor-pagination convention. CVE and
// attestation data have no real backend yet (the product scope doc Phase
// 2/3): both fields always render the fixed "not available" shape below,
// honest about the gap rather than fabricated. Governance status
// (Deps.Blocklist) is enterprise-only and nil in OSS builds — the detail
// response then always reports "allow".
package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// notAvailableVulnerabilities/notAvailableAttestations are this file's
// fixed placeholder values — see the package doc comment above.
var (
	notAvailableVulnerabilities = notAvailable{Status: "not_available", Reason: "no scanner configured"}
	notAvailableAttestations    = notAvailable{Status: "not_available", Reason: "no attestation backend configured"}
)

type notAvailable struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type checksums struct {
	SHA256 string `json:"sha256"`
	SHA1   string `json:"sha1"`
	SRI    string `json:"sri"`
}

// governanceStatus mirrors policy.Verdict directly rather than adding
// set_by/set_at — cache.BlocklistChecker.Check only returns a Verdict,
// not the enterprise override row itself, and that's enough for "is this
// artifact currently servable, and why."
type governanceStatus struct {
	Decision string   `json:"decision"`
	Reasons  []string `json:"reasons,omitempty"`
}

type artifactSummary struct {
	Ecosystem      string    `json:"ecosystem"`
	Name           string    `json:"name"`
	Version        string    `json:"version"`
	Path           string    `json:"path"`
	SizeBytes      int64     `json:"size_bytes"`
	CachedAt       time.Time `json:"cached_at"`
	LastAccessedAt time.Time `json:"last_accessed_at"`
	DownloadCount  int64     `json:"download_count"`
}

type artifactDetail struct {
	artifactSummary
	Checksums       checksums        `json:"checksums"`
	Vulnerabilities notAvailable     `json:"vulnerabilities"`
	Attestations    notAvailable     `json:"attestations"`
	Governance      governanceStatus `json:"governance"`
}

type listArtifactsMeta struct {
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
}

func recordToSummary(r catalog.Record) artifactSummary {
	return artifactSummary{
		Ecosystem:      r.Ecosystem,
		Name:           r.Name,
		Version:        r.Version,
		Path:           r.Path,
		SizeBytes:      r.SizeBytes,
		CachedAt:       r.CachedAt,
		LastAccessedAt: r.LastAccessedAt,
		DownloadCount:  r.DownloadCount,
	}
}

// @Summary		Search cached artifacts
// @Description	Requires RoleReadOnly on tenant_id. Cursor-paginated — see contributing/api.md §9.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	false	"Filter by ecosystem"
// @Param			name		query	string	false	"Filter by name (substring match)"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]artifactSummary,meta=listArtifactsMeta}
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/artifacts [get]
func listArtifactsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		// Catalog is nil until cmd/kurra wires a postgres-backed store —
		// an empty result rather than a 500, same posture other optional
		// Deps fields take elsewhere in this package.
		if deps.Catalog == nil {
			c.JSON(http.StatusOK, gin.H{"data": []artifactSummary{}, "meta": listArtifactsMeta{}})
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit")) // 0 on a missing/invalid value — catalog.Reader treats that as "use the default"

		page, err := deps.Catalog.List(c.Request.Context(), tenantID, catalog.ListFilter{
			Ecosystem: c.Query("ecosystem"),
			Name:      c.Query("name"),
			Cursor:    c.Query("cursor"),
			Limit:     limit,
		})
		if err != nil {
			WriteInternalError(c, err, "list artifacts")
			return
		}

		summaries := make([]artifactSummary, len(page.Records))
		for i, r := range page.Records {
			summaries[i] = recordToSummary(r)
		}
		c.JSON(http.StatusOK, gin.H{
			"data": summaries,
			"meta": listArtifactsMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// @Summary		Look up one cached artifact's details
// @Description	Requires RoleReadOnly on tenant_id. ecosystem/name/version/path are query parameters, not path segments — an artifact's name/path can itself contain "/" (scoped npm names, Maven groupId:artifactId, arbitrary upstream paths), which a URL-encoded path segment can't carry reliably through net/http's router. See enterprise/upstreamaccess/routes.go's identical reasoning for CIDR.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			name		query	string	true	"Package name"
// @Param			version		query	string	true	"Version"
// @Param			path		query	string	false	"Remaining upstream-specific path"
// @Success		200	{object}	artifactDetail
// @Failure		400	{object}	APIError	"bad_request: missing ecosystem/name/version"
// @Failure		404	{object}	APIError	"not_found"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/artifacts/lookup [get]
func lookupArtifactHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		if deps.Catalog == nil {
			WriteError(c, http.StatusNotFound, CodeNotFound, "artifact not found")
			return
		}

		ecosystem, name, version, path := c.Query("ecosystem"), c.Query("name"), c.Query("version"), c.Query("path")
		if ecosystem == "" || name == "" || version == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem, name, and version query parameters are required")
			return
		}

		ctx := c.Request.Context()
		rec, err := deps.Catalog.Get(ctx, tenantID, ecosystem, name, version, path)
		if errors.Is(err, catalog.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "artifact not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "get artifact")
			return
		}

		detail := artifactDetail{
			artifactSummary: recordToSummary(rec),
			Checksums:       checksums{SHA256: rec.SHA256, SHA1: rec.SHA1, SRI: rec.SRI},
			Vulnerabilities: notAvailableVulnerabilities,
			Attestations:    notAvailableAttestations,
			Governance:      governanceStatus{Decision: policy.Allow.String()},
		}
		if deps.Blocklist != nil {
			art := registry.Artifact{Ecosystem: ecosystem, Name: name, Version: version, Path: path}
			verdict, err := deps.Blocklist.Check(ctx, auth.Principal{TenantID: tenantID}, art)
			if err != nil {
				WriteInternalError(c, err, "governance check")
				return
			}
			detail.Governance = governanceStatus{Decision: verdict.Decision.String(), Reasons: verdict.Reasons}
		}

		c.JSON(http.StatusOK, detail)
	}
}
