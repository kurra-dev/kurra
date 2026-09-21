// artifacts.go implements OSS artifact search and inspection over
// internal/catalog.  Governance status (Deps.Blocklist) is enterprise-only
// and nil in OSS builds — the detail response then always reports "allow".
// Reputation status (Deps.Gateway.Reputation, see reputation_status.go) is also
// enterprise-only, but unlike Governance it reports an explicit
// not_available rather than "allow" when unconfigured/unlicensed, and is
// only populated for a caller holding rbac.PermissionGovernanceRead.
package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registry"
)

// notAvailableAttestations is this file's fixed placeholder value for
// every ecosystem attestationStatus has no real verification backend
// for — see the package doc comment above. attestationsForDetail
// replaces Reason with notAvailableReason's ecosystem-aware text before
// this ever reaches a caller; this generic wording only survives for
// terraform's own sub-cases (parse failure, lookup error, not yet
// verified), which keep terraformAttestationStatus's own framing.
var notAvailableAttestations = notAvailable{Status: "not_available", Reason: "no attestation backend configured"}

// registryDisplayName names the real public registry a fixed-upstream
// ecosystem proxies from, for attestation "not available" messaging
// only — not a routing table (see internal/registry/<eco>'s own
// defaultUpstream for the actual fetch URL, which this must stay
// consistent with but doesn't import to avoid pulling every adapter
// package into this one just for a display string). docker/helm/apt
// aren't here: each tenant points those at its own configured upstream
// host (RegistryOCIMirrors/Upstreams), so there's no single registry
// name to give. terraform isn't here either — its own sub-case
// messaging in terraformAttestationStatus already explains itself.
var registryDisplayName = map[string]string{
	"npm":   "npm's registry",
	"pypi":  "PyPI",
	"go":    "the Go module proxy",
	"cargo": "crates.io",
	"maven": "Maven Central",
	"nuget": "NuGet.org",
}

// notAvailableReason explains, per ecosystem, why there's nothing for
// kurra to verify on a proxied artifact — distinct from
// notAvailableAttestations' generic wording, which reads like a
// deployment gap rather than a fact about the upstream. A self-published
// ecosystem (the "-published" suffix convention — see
// provenance-panel.tsx) isn't proxied at all, so it gets its own honest
// wording instead of either bucket above.
func notAvailableReason(ecosystem string) string {
	if strings.HasSuffix(ecosystem, "-published") {
		return "This is a self-published artifact, not proxied from a public registry — signature verification isn't available for it yet."
	}
	if display, ok := registryDisplayName[ecosystem]; ok {
		return fmt.Sprintf("%s doesn't publish a per-package signature kurra can verify — nothing to check for this proxied artifact.", display)
	}
	return "This upstream doesn't publish a signature kurra can verify — nothing to check for this proxied artifact."
}

type notAvailable struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// signingKey is the public identity of the PGP key that verified an
// artifact's signature — see terraform.SigningKeyInfo, which this
// mirrors field-for-field. Only ever set on a "verified"
// attestationStatus; there's no key to show for "not_available".
type signingKey struct {
	KeyID       string     `json:"key_id"`
	Fingerprint string     `json:"fingerprint"`
	Name        string     `json:"name,omitempty"`
	Email       string     `json:"email,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

// attestationKind discriminates which real verification backend (if any)
// produced an attestationStatus. Extensible: a future
// self-published-Terraform-provider authenticity check
// (provenance.SchemeGPGDetachedSignature, tenant-registered keys rather
// than HashiCorp's pinned one — see the SLSA attestation design)
// gets its own kind here, e.g. attestationKindTerraformSelfPublishedGPGSig,
// rather than overloading attestationKindTerraformGPGSig — the two mean
// different things (verified against HashiCorp's key vs. a tenant's own)
// even though both are GPG.
type attestationKind string

const (
	attestationKindNotAvailable    attestationKind = "not_available"
	attestationKindTerraformGPGSig attestationKind = "terraform_gpg_signature" // upstream-proxied provider, pinned HashiCorp key
	attestationKindSLSAProvenance  attestationKind = "slsa_provenance"         // tenant-supplied Sigstore bundle for a self-produced artifact
)

// slsaProvenanceDetail is attestationStatus.SLSA's shape — only ever set
// when Kind is attestationKindSLSAProvenance and Status is "verified"
// (mirrors signingKey's own "no key to show for not_available" posture).
type slsaProvenanceDetail struct {
	PredicateType    string `json:"predicate_type"`
	BuilderID        string `json:"builder_id"`
	SourceRepository string `json:"source_repository,omitempty"`
	SourceRef        string `json:"source_ref,omitempty"`
	WorkflowRef      string `json:"workflow_ref,omitempty"`
	RunInvocationURI string `json:"run_invocation_uri,omitempty"`
	TrustRoot        string `json:"trust_root"`
}

// attestationStatus is artifactDetail.Attestations' shape — notAvailable's
// status/reason, a Kind discriminator, plus whichever real verification
// backend actually produced this result: SigningKey for Terraform's
// existing GPG signature check (terraformAttestationStatus), SLSA for a
// tenant-supplied Sigstore bundle on a self-produced artifact
// (slsaAttestationStatus, provenance_attestation.go). Exactly one of
// SigningKey/SLSA is non-nil, matching Kind; both nil for
// not_available. VerifiedAt used to be baked into Reason as free text
// (parsed back out client-side via regex) — now a real field, so a
// second real backend didn't have to keep extending that string format.
// Vulnerabilities has its own real backend now (npm only — see
// vulnerability_status.go) with its own richer union, so it no longer
// shares this notAvailable-embedding shape.
type attestationStatus struct {
	notAvailable
	Kind       attestationKind       `json:"kind"`
	VerifiedAt *time.Time            `json:"verified_at,omitempty"`
	SigningKey *signingKey           `json:"signing_key,omitempty"` // terraform_gpg_signature only
	SLSA       *slsaProvenanceDetail `json:"slsa,omitempty"`        // slsa_provenance only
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
//
// Source distinguishes "manual" (a real artifactgovernance override row
// exists — Clear/Escalate act on something) from "automated" (an
// automated checker like enterprise/advisoryquarantine decided this, no
// override row to clear) from "allow" (no override, no automated
// checker either — bare Allow). Empty only when deps.Blocklist itself is
// nil (an OSS build) — see lookupArtifactHandler.
type governanceStatus struct {
	Decision string   `json:"decision"`
	Reasons  []string `json:"reasons,omitempty"`
	Source   string   `json:"source,omitempty"`
}

type artifactSummary struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Path      string `json:"path"`
	// Platform is a human-readable OS/arch label ("linux_amd64"), see
	// registry.Artifact.Platform's doc. Omitted for every ecosystem but
	// Terraform's provider archives, where more than one cached row can
	// share ecosystem/name/version and differ only by platform.
	Platform       string    `json:"platform,omitempty"`
	SizeBytes      int64     `json:"size_bytes"`
	CachedAt       time.Time `json:"cached_at"`
	LastAccessedAt time.Time `json:"last_accessed_at"`
	DownloadCount  int64     `json:"download_count"`
}

type artifactDetail struct {
	artifactSummary
	Checksums       checksums           `json:"checksums"`
	Vulnerabilities vulnerabilityStatus `json:"vulnerabilities"`
	Attestations    attestationStatus   `json:"attestations"`
	Governance      governanceStatus    `json:"governance"`
	// Reputation is nil (omitted entirely, not merely empty) for a
	// caller without PermissionGovernanceRead
	// Unlike Governance, this field is gated: it discloses
	// even more security-detector detail than Governance already does,
	// and Governance's own ungated exposure to every artifacts:read
	// caller is a known, separate, pre-existing gap this field does not
	// repeat.
	Reputation *reputationStatus `json:"reputation,omitempty"`
}

// artifactDownloadResponse is downloadArtifactHandler's body — always 200
// for an artifact the catalog knows about (see lookupArtifactHandler's
// identical 404 for one it doesn't). Status "ok" carries a presigned GET
// URL and its expiry; "not_available" means the tenant's resolved
// storage backend can't presign (no S3-compatible bucket configured —
// see storage.Presigner's doc) or the blob has been evicted
// from storage since it was catalogued, with Reason saying which. Modeled
// on notAvailable above rather than a 4xx/5xx: an existing resource with
// one currently-unavailable capability, not a request/server error.
type artifactDownloadResponse struct {
	Status    string    `json:"status"`
	URL       string    `json:"url,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	Reason    string    `json:"reason,omitempty"`
}

type paginationMeta struct {
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
}

// packageSummary is one row of the browse/search page — one per
// (ecosystem, name) regardless of how many versions are cached under it,
// so a package with thousands of cached versions still shows a single
// row. See artifactSummary for the exploded per-version shape
// listArtifactVersionsHandler returns for a detail page's version
// selector.
type packageSummary struct {
	Ecosystem      string    `json:"ecosystem"`
	Name           string    `json:"name"`
	VersionCount   int64     `json:"version_count"`
	LastAccessedAt time.Time `json:"last_accessed_at"`
	DownloadCount  int64     `json:"download_count"`
}

func packageRecordToSummary(r catalog.PackageSummary) packageSummary {
	return packageSummary{
		Ecosystem:      r.Ecosystem,
		Name:           r.Name,
		VersionCount:   r.VersionCount,
		LastAccessedAt: r.LastAccessedAt,
		DownloadCount:  r.DownloadCount,
	}
}

func recordToSummary(r catalog.Record) artifactSummary {
	return artifactSummary{
		Ecosystem:      r.Ecosystem,
		Name:           r.Name,
		Version:        r.Version,
		Path:           r.Path,
		Platform:       r.Platform,
		SizeBytes:      r.SizeBytes,
		CachedAt:       r.CachedAt,
		LastAccessedAt: r.LastAccessedAt,
		DownloadCount:  r.DownloadCount,
	}
}

// @Summary		Search cached packages
// @Description	Requires RoleReadOnly on tenant_id. One row per (ecosystem, name), not per version. See version_count. Cursor-paginated.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id			path	string	true	"Tenant ID"
// @Param			ecosystem			query	string	false	"Filter by ecosystem, comma-separated to OR (e.g. \"npm,pypi\")"
// @Param			not_ecosystem		query	string	false	"Exclude ecosystem(s), comma-separated"
// @Param			name				query	string	false	"Filter by name (substring match), comma-separated to OR"
// @Param			not_name			query	string	false	"Exclude name substring(s), comma-separated"
// @Param			version				query	string	false	"Filter by version (substring match), comma-separated to OR"
// @Param			not_version			query	string	false	"Exclude version substring(s), comma-separated"
// @Param			platform			query	string	false	"Filter by platform (Terraform provider archives only), comma-separated to OR"
// @Param			not_platform		query	string	false	"Exclude platform(s), comma-separated"
// @Param			path				query	string	false	"Filter by path (substring match), comma-separated to OR"
// @Param			not_path			query	string	false	"Exclude path substring(s), comma-separated"
// @Param			upstream			query	string	false	"Filter by the tenant's configured upstream name (docker/helm only), comma-separated to OR"
// @Param			not_upstream		query	string	false	"Exclude upstream name(s), comma-separated"
// @Param			sha256				query	string	false	"Filter by exact SHA-256 digest"
// @Param			sha1				query	string	false	"Filter by exact SHA-1 digest"
// @Param			sha					query	string	false	"Filter by exact digest, matching sha256, sha1, or sri"
// @Param			min_size_bytes		query	int		false	"Minimum artifact size in bytes, inclusive"
// @Param			max_size_bytes		query	int		false	"Maximum artifact size in bytes, inclusive"
// @Param			min_download_count	query	int		false	"Minimum download count, inclusive"
// @Param			max_download_count	query	int		false	"Maximum download count, inclusive"
// @Param			cached_after		query	string	false	"Only artifacts first cached at/after this RFC3339 timestamp"
// @Param			cached_before		query	string	false	"Only artifacts first cached at/before this RFC3339 timestamp"
// @Param			accessed_after		query	string	false	"Only artifacts last accessed at/after this RFC3339 timestamp"
// @Param			accessed_before		query	string	false	"Only artifacts last accessed at/before this RFC3339 timestamp"
// @Param			cursor				query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit				query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]packageSummary,meta=paginationMeta}
// @Failure		400	{object}	APIError	"bad_request: a min_/max_/*_after/*_before param failed to parse, or an invalid cursor"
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
			c.JSON(http.StatusOK, gin.H{"data": []packageSummary{}, "meta": paginationMeta{}})
			return
		}

		filter, err := packageQueryFilter(c)
		if err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, err.Error())
			return
		}
		filter.Cursor = c.Query("cursor")
		filter.Limit, _ = strconv.Atoi(c.Query("limit")) // 0 on a missing/invalid value — catalog.Reader treats that as "use the default"

		page, err := deps.Catalog.ListPackages(c.Request.Context(), tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list packages")
			return
		}

		summaries := make([]packageSummary, len(page.Records))
		for i, r := range page.Records {
			summaries[i] = packageRecordToSummary(r)
		}
		c.JSON(http.StatusOK, gin.H{
			"data": summaries,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// packageQueryFilter builds a catalog.ListFilter from listArtifactsHandler's
// query params — one plain snake_case param per field not an opaque filter DSL.
// The packag browser's "key:value"/"-key:value" search syntax is parsed client-side
// (web/src/lib/search-query.ts) into exactly these params.
func packageQueryFilter(c *gin.Context) (catalog.ListFilter, error) {
	filter := catalog.ListFilter{
		Ecosystem:    c.Query("ecosystem"),
		NotEcosystem: c.Query("not_ecosystem"),
		Name:         c.Query("name"),
		NotName:      c.Query("not_name"),
		Version:      c.Query("version"),
		NotVersion:   c.Query("not_version"),
		Platform:     c.Query("platform"),
		NotPlatform:  c.Query("not_platform"),
		Path:         c.Query("path"),
		NotPath:      c.Query("not_path"),
		Upstream:     c.Query("upstream"),
		NotUpstream:  c.Query("not_upstream"),
		SHA256:       c.Query("sha256"),
		SHA1:         c.Query("sha1"),
		SHA:          c.Query("sha"),
	}

	var err error
	if filter.MinSizeBytes, err = queryOptionalInt64(c, "min_size_bytes"); err != nil {
		return filter, err
	}
	if filter.MaxSizeBytes, err = queryOptionalInt64(c, "max_size_bytes"); err != nil {
		return filter, err
	}
	if filter.MinDownloadCount, err = queryOptionalInt64(c, "min_download_count"); err != nil {
		return filter, err
	}
	if filter.MaxDownloadCount, err = queryOptionalInt64(c, "max_download_count"); err != nil {
		return filter, err
	}
	if filter.CachedAfter, err = queryOptionalTime(c, "cached_after"); err != nil {
		return filter, err
	}
	if filter.CachedBefore, err = queryOptionalTime(c, "cached_before"); err != nil {
		return filter, err
	}
	if filter.AccessedAfter, err = queryOptionalTime(c, "accessed_after"); err != nil {
		return filter, err
	}
	if filter.AccessedBefore, err = queryOptionalTime(c, "accessed_before"); err != nil {
		return filter, err
	}
	return filter, nil
}

// queryOptionalInt64 parses key as an int64, returning nil when the query
// param is absent — a missing bound means "unbounded on that side", not 0.
func queryOptionalInt64(c *gin.Context, key string) (*int64, error) {
	raw := c.Query(key)
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%s must be an integer", key)
	}
	return &v, nil
}

// queryOptionalTime parses key as an RFC3339 timestamp, returning nil when
// the query param is absent.
func queryOptionalTime(c *gin.Context, key string) (*time.Time, error) {
	raw := c.Query(key)
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("%s must be an RFC3339 timestamp", key)
	}
	return &t, nil
}

// @Summary		List one package's cached versions
// @Description	Requires RoleReadOnly on tenant_id. Backs a package detail page's version selector: most-recently-cached first. Cursor-paginated. Accepts the same platform/path/sha/size/downloads/cached/accessed qualifiers as the package list endpoint (see its packageQueryFilter), narrowing which of this one package's versions come back.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			name		query	string	true	"Package name"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]artifactSummary,meta=paginationMeta}
// @Failure		400	{object}	APIError	"bad_request: missing ecosystem/name, or an invalid cursor"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/artifacts/versions [get]
func listArtifactVersionsHandler(deps Deps) gin.HandlerFunc {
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
		if deps.Catalog == nil {
			c.JSON(http.StatusOK, gin.H{"data": []artifactSummary{}, "meta": paginationMeta{}})
			return
		}

		// packageQueryFilter also reads ecosystem/name, but ListVersions
		// takes those as explicit params above and ignores the
		// filter's own copies (see its doc) — every other qualifier
		// (platform/path/sha/size/downloads/dates/...) still applies.
		filter, err := packageQueryFilter(c)
		if err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, err.Error())
			return
		}
		filter.Cursor = c.Query("cursor")
		filter.Limit, _ = strconv.Atoi(c.Query("limit"))

		page, err := deps.Catalog.ListVersions(c.Request.Context(), tenantID, ecosystem, name, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list artifact versions")
			return
		}

		summaries := make([]artifactSummary, len(page.Records))
		for i, r := range page.Records {
			summaries[i] = recordToSummary(r)
		}
		c.JSON(http.StatusOK, gin.H{
			"data": summaries,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// @Summary		Look up one cached artifact's details
// @Description	Requires RoleReadOnly on tenant_id. ecosystem/name/version/path are query parameters, not path segments: an artifact's name/path can itself contain "/" (scoped npm names, Maven groupId:artifactId, arbitrary upstream paths), which a URL-encoded path segment can't carry reliably through net/http's router. See enterprise/upstreamaccess/routes.go's identical reasoning for CIDR. version is optional: empty for npm/PyPI (whose version already lives in the Path filename) and docker/helm (no version concept at all, only a manifest/blob digest in Path). See registry.Artifact.Version's doc; path is the one field guaranteed non-empty for every ecosystem, so it's required instead.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			name		query	string	true	"Package name"
// @Param			version		query	string	false	"Version: omitted/empty for ecosystems with no version concept (npm, PyPI, docker, helm)"
// @Param			path		query	string	true	"Remaining upstream-specific path"
// @Success		200	{object}	artifactDetail
// @Failure		400	{object}	APIError	"bad_request: missing ecosystem/name/path"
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
		if ecosystem == "" || name == "" || path == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem, name, and path query parameters are required")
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
			Vulnerabilities: vulnerabilitiesForDetail(ctx, deps, ecosystem, name, rec.Version, rec.Path),
			Attestations:    attestationsForDetail(ctx, deps, tenantID, ecosystem, name, version, path, rec.SHA256, rec.SRI, rec.Platform),
			Governance:      governanceStatus{Decision: policy.Allow.String()},
		}
		if deps.Blocklist != nil {
			art := registry.Artifact{Ecosystem: ecosystem, Name: name, Version: version, Path: path}
			verdict, err := deps.Blocklist.Check(ctx, auth.Principal{TenantID: tenantID}, art)
			if err != nil {
				WriteInternalError(c, err, "governance check")
				return
			}
			detail.Governance = governanceStatus{Decision: verdict.Decision.String(), Reasons: verdict.Reasons, Source: verdict.Source}
		}

		// Reputation is gated behind the same permission Governance
		// should already require but doesn't.
		// A caller without governance:read never triggers
		// reputationForDetail at all (no wasted fuzzy-match work), and
		// the field stays nil/omitted rather than 403ing the whole
		// response — read-only visibility into plain artifact metadata
		// stays intact for read_only callers; only this compliance-
		// flavored sub-field is hidden.
		principal := PrincipalFrom(c)
		if HasPermission(principal, rbac.PermissionGovernanceRead) {
			detail.Reputation = reputationForDetail(ctx, deps, principal, ecosystem, name, version, path)
		}

		c.JSON(http.StatusOK, detail)
	}
}

// @Summary		Get a presigned download URL for a cached artifact
// @Description	Requires RoleReadOnly on tenant_id. Same ecosystem/name/version/path query convention as .../artifacts/lookup. See that handler's doc. status "not_available" (still 200, see artifactDownloadResponse's doc) means this tenant's resolved storage backend can't mint a presigned URL: no S3-compatible bucket configured, or the blob has since been evicted from storage.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			name		query	string	true	"Package name"
// @Param			version		query	string	false	"Version: omitted/empty for ecosystems with no version concept (npm, PyPI, docker, helm)"
// @Param			path		query	string	true	"Remaining upstream-specific path"
// @Success		200	{object}	artifactDownloadResponse
// @Failure		400	{object}	APIError	"bad_request: missing ecosystem/name/path"
// @Failure		404	{object}	APIError	"not_found"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/artifacts/download [get]
func downloadArtifactHandler(deps Deps) gin.HandlerFunc {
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
		if ecosystem == "" || name == "" || path == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem, name, and path query parameters are required")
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

		// rec.UpstreamID (docker/helm only) has to ride along: it's folded
		// into registry.Artifact.CacheKey() (see its doc), so omitting it
		// here would presign — or fail to find — the wrong storage key for
		// a tenant with more than one OCI upstream configured.
		art := registry.Artifact{Ecosystem: ecosystem, Name: name, Version: version, Path: path, UpstreamID: rec.UpstreamID}

		// A denylisted/isolated artifact must not be downloadable through
		// the console either — PresignGet itself carries no governance
		// check (it's a direct-to-storage read, same posture as
		// GetDirect/ExistsDirect), so this is the only place a manual
		// override can stop the console's own Download button from handing
		// out a live URL for it. Same "not_available, not an error" shape
		// as every other reason this response already has for refusing a
		// URL — checked before presigning, not after, so a decision to
		// refuse never pays for a presign call it's about to discard.
		if deps.Blocklist != nil {
			verdict, err := deps.Blocklist.Check(ctx, auth.Principal{TenantID: tenantID}, art)
			if err != nil {
				WriteInternalError(c, err, "governance check")
				return
			}
			if verdict.Decision != policy.Allow {
				reason := "this artifact has been isolated or denylisted"
				if len(verdict.Reasons) > 0 {
					reason = strings.Join(verdict.Reasons, "; ")
				}
				c.JSON(http.StatusOK, artifactDownloadResponse{Status: "not_available", Reason: reason})
				return
			}
		}

		url, ok, err := deps.Gateway.PresignGet(ctx, auth.Principal{TenantID: tenantID}, art, deps.PresignTTL)
		if errors.Is(err, cache.ErrBucketNotConfigured) {
			c.JSON(http.StatusOK, artifactDownloadResponse{
				Status: "not_available",
				Reason: "no storage bucket configured for this tenant — an admin must configure one first",
			})
			return
		}
		if err != nil {
			WriteInternalError(c, err, "presign artifact download")
			return
		}
		if !ok {
			c.JSON(http.StatusOK, artifactDownloadResponse{
				Status: "not_available",
				Reason: "this tenant's storage backend doesn't support direct downloads (no S3-compatible bucket configured), or the artifact is no longer in storage",
			})
			return
		}

		c.JSON(http.StatusOK, artifactDownloadResponse{
			Status:    "ok",
			URL:       url,
			ExpiresAt: time.Now().Add(deps.PresignTTL),
		})
	}
}
