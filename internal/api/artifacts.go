// artifacts.go implements OSS artifact search and inspection over
// internal/catalog.  Governance status (Deps.Blocklist) is enterprise-only
// and nil in OSS builds — the detail response then always reports "allow".
// Reputation status (Deps.Gateway.Reputation, see reputation_status.go) is also
// enterprise-only, but unlike Governance it reports an explicit
// not_available rather than "allow" when unconfigured/unlicensed, and is
// only populated for a caller holding rbac.PermissionGovernanceRead.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/gomodpath"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	aptregistry "github.com/kurra-dev/kurra/internal/registry/apt"
	rpmregistry "github.com/kurra-dev/kurra/internal/registry/rpm"
	"github.com/kurra-dev/kurra/internal/storage"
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
// package into this one just for a display string). docker/helm/apt/
// composer/rpm aren't here: each tenant points those at its own
// mirror registry's upstream host, so there's no
// single registry name to give. terraform isn't here either — its own sub-case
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
		return fmt.Sprintf("%s doesn't publish a per-package signature kurra can verify, nothing to check for this proxied artifact.", display)
	}
	return "This upstream doesn't publish a signature kurra can verify, nothing to check for this proxied artifact."
}

type notAvailable struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// signingKey is the public identity of the PGP key that verified an
// artifact's signature. Only present when the attestation status is
// "verified"; there's no key to show for "not_available".
type signingKey struct {
	KeyID       string     `json:"key_id"`
	Fingerprint string     `json:"fingerprint"`
	Name        string     `json:"name,omitempty"`
	Email       string     `json:"email,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
} //@name SigningKey

// attestationKind identifies which verification method, if any, produced
// an artifact's attestation status.
type attestationKind string //@name AttestationKind

const (
	attestationKindNotAvailable    attestationKind = "not_available"
	attestationKindTerraformGPGSig attestationKind = "terraform_gpg_signature" // upstream-proxied provider, pinned HashiCorp key
	attestationKindSLSAProvenance  attestationKind = "slsa_provenance"         // tenant-supplied Sigstore bundle for a self-produced artifact
)

// slsaProvenanceDetail holds an artifact's SLSA provenance information.
// Only present when the attestation kind is "slsa_provenance" and status
// is "verified".
type slsaProvenanceDetail struct {
	PredicateType    string `json:"predicate_type"`
	BuilderID        string `json:"builder_id"`
	SourceRepository string `json:"source_repository,omitempty"`
	SourceRef        string `json:"source_ref,omitempty"`
	WorkflowRef      string `json:"workflow_ref,omitempty"`
	RunInvocationURI string `json:"run_invocation_uri,omitempty"`
	TrustRoot        string `json:"trust_root"`
} //@name SlsaProvenanceDetail

// slsaClaimedIdentity is the identity a provenance bundle that did not pass
// stated: read from its signing certificate, which is not trusted. It is what
// the bundle said about itself, never what kurra established.
type slsaClaimedIdentity struct {
	BuilderID        string `json:"builder_id,omitempty"`
	SourceRepository string `json:"source_repository,omitempty"`
	SourceRef        string `json:"source_ref,omitempty"`
	WorkflowRef      string `json:"workflow_ref,omitempty"`
	RunInvocationURI string `json:"run_invocation_uri,omitempty"`
} //@name SlsaClaimedIdentity

// attestationStatus reports whether kurra was able to verify an
// artifact's provenance or signature, and by which method. status and
// reason describe the outcome; when verification succeeded, exactly one
// of signing_key or slsa carries the matching details, and verified_at
// records when the check ran. Both are absent when status is
// "not_available". A slsa_provenance statement that failed carries claimed
// instead when the bundle stated an identity.
type attestationStatus struct {
	notAvailable
	Kind       attestationKind       `json:"kind"`
	VerifiedAt *time.Time            `json:"verified_at,omitempty"`
	SigningKey *signingKey           `json:"signing_key,omitempty"` // terraform_gpg_signature only
	SLSA       *slsaProvenanceDetail `json:"slsa,omitempty"`        // slsa_provenance, verified only
	Claimed    *slsaClaimedIdentity  `json:"claimed,omitempty"`     // slsa_provenance, failed only
} //@name AttestationStatus

type checksums struct {
	SHA256 string `json:"sha256"`
	SHA1   string `json:"sha1"`
	SRI    string `json:"sri"`
} //@name Checksums

// governanceStatus reports whether this artifact is currently allowed,
// and why. decision is the current verdict (for example "allow" or
// "deny"); reasons explains it when relevant. source distinguishes a
// manual override ("manual") from an automated policy decision
// ("automated") from the default with no override in place ("allow").
// Empty when governance isn't available for this deployment.
type governanceStatus struct {
	Decision string   `json:"decision"`
	Reasons  []string `json:"reasons,omitempty"`
	Source   string   `json:"source,omitempty"`
} //@name GovernanceStatus

type artifactSummary struct {
	// StorageKey is the object's key in the tenant's bucket. It identifies
	// one cached file when two mirrors of an ecosystem cached the same
	// path: pass it as storage_key to lookup and download.
	StorageKey string `json:"storage_key,omitempty"`
	Ecosystem  string `json:"ecosystem"`
	// Hosted is true for a file published to one of the tenant's hosted
	// registries and false for one a mirror cached. Lookup, versions and
	// download take it, with ecosystem, to name which of the two is meant.
	Hosted  bool   `json:"hosted"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Path    string `json:"path"`
	// Platform is a human-readable OS/arch label ("linux_amd64"). Omitted
	// for every ecosystem but Terraform's provider archives, where more
	// than one cached row can share ecosystem/name/version and differ
	// only by platform.
	Platform       string    `json:"platform,omitempty"`
	SizeBytes      int64     `json:"size_bytes"`
	CachedAt       time.Time `json:"cached_at"`
	LastAccessedAt time.Time `json:"last_accessed_at"`
	DownloadCount  int64     `json:"download_count"`
	// Upstream is where the artifact was fetched from; omitted when
	// unknown (an ecosystem with no fixed upstream, or a since-removed
	// mirror registry). See artifactUpstream.
	Upstream *artifactUpstream `json:"upstream,omitempty"`
} //@name ArtifactSummary

type artifactDetail struct {
	artifactSummary
	Checksums       checksums           `json:"checksums"`
	Vulnerabilities vulnerabilityStatus `json:"vulnerabilities"`
	Attestations    attestationStatus   `json:"attestations"`
	Governance      governanceStatus    `json:"governance"`
	// Reputation is omitted entirely (not merely empty) for a caller
	// without the governance:read permission. Unlike governance, this
	// field discloses more detailed security-detector findings, so it's
	// gated more tightly.
	Reputation *reputationStatus `json:"reputation,omitempty"`
	// ReleasedAt is when the upstream published this version: present for a
	// mirror package whose ecosystem states it, for every caller and without
	// a licence. Omitted otherwise.
	ReleasedAt *time.Time `json:"released_at,omitempty"`
	// ReleaseAge is how the minimum release age policy treats this version.
	// Omitted entirely for a caller without governance:read, like Reputation.
	ReleaseAge *releaseAgeStatus `json:"release_age,omitempty"`
	// RegistrySignature is what verifying the upstream registry's signature
	// found, for a mirror whose registry signs its metadata. For a file of a
	// hosted Maven, rpm, apk or Terraform provider registry it is what the
	// registry found when the file was published (enforced_at is "publish")
	// and has no policy fields. The policy fields inside it are omitted for a
	// caller without governance:read.
	RegistrySignature *registrySignatureStatus `json:"registry_signature,omitempty"`
	// UpstreamAttestation is what verifying the build attestation the
	// upstream published for the file found (a signed statement of the
	// workflow that built it), for a mirror whose registry publishes them
	// beside its registry signature. No policy fields: nothing enforces it.
	UpstreamAttestation *registrySignatureStatus `json:"upstream_attestation,omitempty"`
	// Integrity is set for a chart cached by a classic Helm mirror: whether
	// its bytes were checked against the digest the upstream's index gave.
	Integrity *integrityStatus `json:"integrity,omitempty"`
} //@name ArtifactDetail

// artifactDownloadResponse is always returned with a 200 status for an
// artifact that exists in the catalog. status "ok" carries a presigned
// download URL and its expiry; status "not_available" means a URL can't
// currently be issued — for example no S3-compatible storage is
// configured for this tenant, or the underlying file has since been
// evicted from storage — with reason explaining why. This isn't a
// 4xx/5xx error: the artifact exists, but this one capability is
// temporarily unavailable.
type artifactDownloadResponse struct {
	Status string `json:"status"`
	URL    string `json:"url,omitempty"`
	// ExpiresAt is when a presigned URL stops working; a download Kurra serves itself has none.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Reason    string     `json:"reason,omitempty"`
} //@name ArtifactDownload

type paginationMeta struct {
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
} //@name PaginationMeta

// packageSummary is one row of the package list: one per (ecosystem,
// name) regardless of how many versions are cached under it, so a
// package with thousands of cached versions still shows as a single row.
// See the versions endpoint for the expanded, per-version listing. A package
// published to a hosted registry and a mirror's package of the same name are
// two rows, told apart by hosted.
type packageSummary struct {
	Ecosystem string `json:"ecosystem"`
	// Hosted is true for a package published to one of the tenant's hosted
	// registries and false for one a mirror cached.
	Hosted         bool      `json:"hosted"`
	Name           string    `json:"name"`
	VersionCount   int64     `json:"version_count"`
	LastAccessedAt time.Time `json:"last_accessed_at"`
	DownloadCount  int64     `json:"download_count"`
} //@name PackageSummary

func packageRecordToSummary(r catalog.PackageSummary) packageSummary {
	ecosystem, hosted := catalog.SplitEcosystem(r.Ecosystem)
	return packageSummary{
		Ecosystem:      ecosystem,
		Hosted:         hosted,
		Name:           r.Name,
		VersionCount:   r.VersionCount,
		LastAccessedAt: r.LastAccessedAt,
		DownloadCount:  r.DownloadCount,
	}
}

func recordToSummary(r catalog.Record) artifactSummary {
	ecosystem, hosted := catalog.SplitEcosystem(r.Ecosystem)
	return artifactSummary{
		StorageKey:     r.StorageKey,
		Ecosystem:      ecosystem,
		Hosted:         hosted,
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
// @Description	Requires the `artifacts:read` permission on `tenant_id`. One row per (ecosystem, name), not per version. See version_count. Cursor-paginated. An ecosystem covers the packages of the tenant's mirrors and of its hosted registries alike: `ecosystem=npm` lists both. A row says which it is in `hosted`, and `hosted` or `mirror` narrows the search to one (`hosted=true` is `mirror=false`); the two can't be combined.
// @Tags			artifacts
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id			path	string	true	"Tenant ID"
// @Param			ecosystem			query	string	false	"Filter by ecosystem, comma-separated to OR (e.g. \"npm,pypi\"), for mirrors and hosted registries alike"
// @Param			not_ecosystem		query	string	false	"Exclude ecosystem(s), comma-separated, for mirrors and hosted registries alike"
// @Param			hosted				query	bool	false	"true keeps only packages published to a hosted registry, false only those a mirror cached. Can't be combined with mirror"
// @Param			mirror				query	bool	false	"true keeps only packages a mirror cached, false only those published to a hosted registry. Can't be combined with hosted"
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
// @Failure		400	{object}	ErrorEnvelope	"bad_request: a min_/max_/*_after/*_before param failed to parse, or an invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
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
		filter.Hosted, err = hostedScope(c)
		if err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, err.Error())
			return
		}
		filter.Ecosystem = withHostedEcosystems(filter.Ecosystem)
		filter.NotEcosystem = withHostedEcosystems(filter.NotEcosystem)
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

// withHostedEcosystems adds the catalog ecosystem of the hosted registries to
// every ecosystem in a comma-separated filter list, so a search for npm covers
// the packages published to a hosted npm registry as well as the mirrors'. A
// caller never writes that ecosystem: hosted and mirror narrow the search to
// one of the two.
func withHostedEcosystems(list string) string {
	if list == "" {
		return ""
	}
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range strings.Split(list, ",") {
		add(id)
		if id != "" {
			add(catalog.HostedEcosystem(id))
		}
	}
	return strings.Join(out, ",")
}

// boolParam reads an optional true or false query parameter: nil when it is
// absent or empty.
func boolParam(c *gin.Context, name string) (*bool, error) {
	switch v := c.Query(name); v {
	case "":
		return nil, nil
	case "true":
		t := true
		return &t, nil
	case "false":
		f := false
		return &f, nil
	default:
		return nil, fmt.Errorf("%s must be true or false", name)
	}
}

// hostedScope reads the search's hosted and mirror parameters as one answer to
// "hosted packages only?": true for hosted only, false for mirrors only, nil for
// both. Giving both is an error, since mirror=true is hosted=false.
func hostedScope(c *gin.Context) (*bool, error) {
	hosted, err := boolParam(c, "hosted")
	if err != nil {
		return nil, err
	}
	mirror, err := boolParam(c, "mirror")
	if err != nil {
		return nil, err
	}
	if hosted != nil && mirror != nil {
		return nil, errors.New("hosted and mirror can't be combined")
	}
	if mirror != nil {
		h := !*mirror
		return &h, nil
	}
	return hosted, nil
}

// AddressedEcosystem is the catalog ecosystem of the one package an endpoint
// names with the ecosystem and hosted query parameters: the ecosystem's
// mirrors' package, or with hosted=true the package published to a hosted
// registry. They are different packages even when they share a name.
func AddressedEcosystem(c *gin.Context) (string, error) {
	hosted, err := boolParam(c, "hosted")
	if err != nil {
		return "", err
	}
	return catalog.AddressedEcosystem(c.Query("ecosystem"), hosted != nil && *hosted)
}

// FilteredEcosystems is the catalog ecosystems a list endpoint's ecosystem
// values and hosted query parameter cover; see catalog.FilterEcosystems.
func FilteredEcosystems(c *gin.Context, ecosystems []string) ([]string, *FieldError) {
	hosted, err := boolParam(c, "hosted")
	if err != nil {
		return nil, &FieldError{Field: "hosted", Message: "must be true or false"}
	}
	out, err := catalog.FilterEcosystems(ecosystems, hosted)
	if err != nil {
		return nil, &FieldError{Field: "ecosystem", Message: err.Error()}
	}
	return out, nil
}

// packageQueryFilter builds a catalog.ListFilter from listArtifactsHandler's
// query params — one plain snake_case param per field not an opaque filter DSL.
// The packag browser's "key:value"/"-key:value" search syntax is parsed client-side
// (web/src/app/lib/search-query.ts) into exactly these params.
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
// @Description	Requires the `artifacts:read` permission on `tenant_id`. Backs a package detail page's version selector: most-recently-cached first. Cursor-paginated. Accepts the same platform/path/sha/size/downloads/cached/accessed filters as the package list endpoint, narrowing which of this one package's versions come back.
// @Tags			artifacts
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			hosted		query	bool	false	"true for the package published to a hosted registry, false (the default) for the mirrors' package of that name"
// @Param			name		query	string	true	"Package name"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]artifactSummary,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: missing ecosystem/name, hosted is not true or false, or an invalid cursor"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/artifacts/versions [get]
func listArtifactVersionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ecosystem, err := AddressedEcosystem(c)
		if err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, err.Error())
			return
		}
		name := c.Query("name")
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
		ups := newArtifactUpstreamResolver(deps, tenantID)
		for i, r := range page.Records {
			summaries[i] = recordToSummary(r)
			summaries[i].Upstream = ups.resolve(c.Request.Context(), r)
		}
		c.JSON(http.StatusOK, gin.H{
			"data": summaries,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// @Summary		Look up one cached artifact's details
// @Description	Requires the `artifacts:read` permission on `tenant_id`. ecosystem, name, version and path are query parameters rather than path segments, since an artifact's name or path can itself contain "/" (scoped npm package names, Maven groupId:artifactId, or an arbitrary upstream path). version is optional: it's already encoded in path for npm and PyPI, and doesn't apply at all to Docker/Helm images (which are addressed by a manifest or blob digest instead). path is the one value guaranteed to be present for every ecosystem, so it's the required field.
// @Tags			artifacts
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			hosted		query	bool	false	"true for the file published to a hosted registry, false (the default) for the mirrors' file of that name"
// @Param			name		query	string	true	"Package name"
// @Param			version		query	string	false	"Version: omitted/empty for ecosystems with no version concept (npm, PyPI, docker, helm)"
// @Param			path		query	string	true	"Remaining upstream-specific path"
// @Param			storage_key	query	string	false	"The file's storage_key, to pick one when two registries cached the same path"
// @Success		200	{object}	artifactDetail
// @Failure		400	{object}	ErrorEnvelope	"bad_request: missing ecosystem/name/path, or hosted is not true or false"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: more than one registry cached this artifact; pass storage_key"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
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

		ecosystem, err := AddressedEcosystem(c)
		if err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, err.Error())
			return
		}
		name, version, path := c.Query("name"), c.Query("version"), c.Query("path")
		if ecosystem == "" || name == "" || path == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem, name, and path query parameters are required")
			return
		}

		ctx := c.Request.Context()
		rec, ok := lookupCatalogRecord(c, deps, tenantID, ecosystem, name, version, path)
		if !ok {
			return
		}
		version, path = rec.Version, rec.Path

		// Governance, advisories and reputation are keyed on the base
		// ecosystem; a hosted file is addressed as "<eco>-published", which no
		// blocklist rule or advisory row uses, so the compliance panels must
		// look these up under the split ecosystem the wire serve path uses —
		// otherwise a blocklisted or advisory-affected hosted file is reported
		// as Allow / no vulnerabilities.
		pullEcosystem, hostedFile := catalog.SplitEcosystem(ecosystem)

		vulnerabilities := func() vulnerabilityStatus {
			if advisory.IsDistro(pullEcosystem) {
				return distroVulnerabilitiesForDetail(ctx, deps, tenantID, rec)
			}
			return vulnerabilitiesForDetail(ctx, deps, pullEcosystem, name, rec.Version, rec.Path)
		}
		detail := artifactDetail{
			artifactSummary: recordToSummary(rec),
			Checksums:       checksums{SHA256: rec.SHA256, SHA1: rec.SHA1, SRI: rec.SRI},
			Vulnerabilities: vulnerabilities(),
			Attestations:    attestationsForDetail(ctx, deps, tenantID, ecosystem, name, version, rec.SHA256, rec.SRI, rec.Platform),
			Governance:      governanceStatus{Decision: policy.Allow.String()},
		}
		detail.Upstream = newArtifactUpstreamResolver(deps, tenantID).resolve(ctx, rec)
		detail.Integrity = helmIntegrityForDetail(ctx, deps, tenantID, rec)
		principal := PrincipalFrom(c)
		if deps.Blocklist != nil {
			art := registry.Artifact{Ecosystem: pullEcosystem, Name: name, Version: version, Path: path, Hosted: hostedFile}
			verdict, err := deps.Blocklist.Check(ctx, principal, art)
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
		// stays intact for reader callers; only this compliance-
		// flavored sub-field is hidden.
		withPolicy := HasPermission(principal, rbac.PermissionGovernanceRead)
		if withPolicy {
			detail.Reputation = reputationForDetail(ctx, deps, principal, pullEcosystem, name, version, path)
		}

		// The publish date is for everyone; the policy row follows the same
		// permission as Reputation.
		status, releasedAt := releaseAgeForDetail(ctx, deps, principal, tenantID, rec, withPolicy)
		detail.ReleaseAge = status
		if !releasedAt.IsZero() {
			detail.ReleasedAt = &releasedAt
		}
		detail.RegistrySignature = registrySignatureForDetail(ctx, deps, principal, tenantID, rec, withPolicy)
		detail.UpstreamAttestation = upstreamAttestationForDetail(ctx, deps, principal, tenantID, rec, withPolicy)

		c.JSON(http.StatusOK, detail)
	}
}

// @Summary		Get a presigned download URL for a cached artifact
// @Description	Requires the `artifacts:read` permission and the ecosystem's pull permission (for example `npm:pull`) on `tenant_id`. Each URL minted is recorded in the audit trail as `artifact.download`. Uses the same ecosystem/name/version/path query parameters as GET .../artifacts/lookup. status "not_available" (still a 200 response, with a reason) means no URL can be offered: governance blocks the artifact, the storage can't mint presigned URLs, or the object has since been evicted. A tenant without storage gets 424.
// @Tags			artifacts
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			hosted		query	bool	false	"true for the file published to a hosted registry, false (the default) for the mirrors' file of that name"
// @Param			name		query	string	true	"Package name"
// @Param			version		query	string	false	"Version: omitted/empty for ecosystems with no version concept (npm, PyPI, docker, helm)"
// @Param			path		query	string	true	"Remaining upstream-specific path"
// @Param			storage_key	query	string	false	"The file's storage_key, to pick one when two registries cached the same path"
// @Param			stream		query	bool	false	"true to receive the file itself, as an attachment, instead of the JSON answer. The JSON answer's url is this request with stream=true when the tenant's bucket has no public endpoint, because a presigned URL could then only be signed for the address Kurra dials"
// @Success		200	{object}	artifactDownloadResponse
// @Failure		409	{object}	ErrorEnvelope	"conflict: more than one registry cached this artifact; pass storage_key"
// @Failure		400	{object}	ErrorEnvelope	"bad_request: missing ecosystem/name/path, or hosted is not true or false"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: the caller lacks the ecosystem's pull permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		424	{object}	ErrorEnvelope	"bucket_not_configured: this tenant has no storage configured"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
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

		eco, err := AddressedEcosystem(c)
		if err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, err.Error())
			return
		}
		name, version, path := c.Query("name"), c.Query("version"), c.Query("path")
		if eco == "" || name == "" || path == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem, name, and path query parameters are required")
			return
		}

		// Cached bytes are what a pull serves, so the console's download
		// needs the ecosystem's pull permission as well as artifacts:read.
		// A hosted registry's files need the same one as the ecosystem's
		// mirrors'. Checked before the catalog lookup so a refusal reveals
		// nothing about what is cached.
		principal := PrincipalFrom(c)
		base, _ := catalog.SplitEcosystem(eco)
		pullEcosystem, known := ecosystem.Parse(base)
		pull, mapped := registryReadPermissions[pullEcosystem]
		if !known || !mapped || !HasPermission(principal, pull) {
			WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient permission to download this ecosystem's artifacts")
			return
		}

		ctx := c.Request.Context()
		rec, ok := lookupCatalogRecord(c, deps, tenantID, eco, name, version, path)
		if !ok {
			return
		}
		version, path = rec.Version, rec.Path
		if !hostedFileServed(c, deps, tenantID, rec) {
			return
		}
		if reason, refused := hostedFileRefused(ctx, deps, principal, rec); refused {
			c.JSON(http.StatusOK, artifactDownloadResponse{Status: "not_available", Reason: reason})
			return
		}

		// The catalogued storage key is the object's real key: a mirror's
		// key carries its registry, which the ecosystem/name/path alone
		// can't reconstruct.
		art := registry.Artifact{Ecosystem: eco, Name: rec.Name, Version: version, Path: path, UpstreamID: rec.UpstreamID, StorageKey: rec.StorageKey}

		// A URL to the cached bytes is a download, so the console runs the same
		// gates the wire read runs. The verifying adapter judges the cached
		// bytes against what the upstream publishes (signature/attestation) and
		// doubles as the release-age adapter; it is nil for a hosted row or a
		// since-removed mirror, which leaves the presign's policy gates to the
		// name alone, as before.
		reg, ageArt, mirror := mirrorRegistry(ctx, deps, tenantID, rec)
		art.RegistryID, art.UpstreamCredentialID = ageArt.RegistryID, ageArt.UpstreamCredentialID
		var adapter registry.Adapter
		if mirror {
			adapter, _ = mirrorVerifierAdapter(deps, reg)
			// apt's verifier judges a cached package only once its index and
			// keys are bound; without this it reports "not applicable" and the
			// policy passes a file the wire would refuse.
			if apt, ok := adapter.(*aptregistry.Adapter); ok {
				bindAptVerification(deps, principal, reg, apt)
			}
			// The same upstream-access IP allowlist and reservation deny the
			// wire's ResolveRegistry applies to a mirror read.
			if status, msg := checkUpstreamAccess(c, deps.UpstreamAccess, reg.ID); status != 0 {
				if status == http.StatusForbidden {
					c.JSON(http.StatusOK, artifactDownloadResponse{Status: "not_available", Reason: msg})
				} else {
					WriteInternalError(c, errors.New(msg), "upstream access check")
				}
				return
			}
			switch denied, failed := mirrorReservationDenied(c, deps, principal, reg, rec, adapter); {
			case failed:
				c.JSON(http.StatusOK, artifactDownloadResponse{Status: "not_available", Reason: "could not check whether this name is reserved"})
				return
			case denied:
				c.JSON(http.StatusOK, artifactDownloadResponse{Status: "not_available", Reason: reservedMessage("this artifact, or a name it provides,")})
				return
			}
			if reg.Ecosystem == ecosystem.PyPI {
				if reason, refused := pypiRecordRefused(ctx, deps, principal, reg, rec); refused {
					c.JSON(http.StatusOK, artifactDownloadResponse{Status: "not_available", Reason: reason})
					return
				}
			}
		}

		// Where the tenant's clients cannot reach its store, Kurra serves the
		// bytes itself: the request with stream=true is the download, and
		// the one without it checks the gates and hands back that address.
		if c.Query("stream") == "true" {
			streamArtifact(c, deps, principal, art, adapter, tenantID, eco, name, version, path)
			return
		}
		if downloadViaKurra(ctx, deps, tenantID) {
			_, found, err := deps.Gateway.StatHit(ctx, principal, art, adapter)
			if reason, refused := governanceRefusal(err); refused {
				c.JSON(http.StatusOK, artifactDownloadResponse{Status: "not_available", Reason: reason})
				return
			}
			if IsBucketNotConfigured(err) {
				WriteError(c, BucketNotConfiguredStatus, CodeBucketNotConfigured, BucketNotConfiguredMessage)
				return
			}
			if err != nil {
				WriteInternalError(c, err, "check artifact download")
				return
			}
			if !found {
				c.JSON(http.StatusOK, artifactDownloadResponse{
					Status: "not_available",
					Reason: "the artifact is no longer in storage",
				})
				return
			}
			query := c.Request.URL.Query()
			query.Set("stream", "true")
			c.JSON(http.StatusOK, artifactDownloadResponse{Status: "ok", URL: c.Request.URL.Path + "?" + query.Encode()})
			return
		}

		// PresignGetWithAdapter runs the same governance gates a pull does, so
		// an isolated, denylisted, reputation-blocked or too-new artifact gets
		// no URL.
		p, ok, err := deps.Gateway.PresignGetWithAdapter(ctx, principal, art, adapter, storage.PresignOptions{
			TTL:                        deps.PresignTTL,
			ResponseContentType:        storage.ContentTypeFor(path),
			ResponseContentDisposition: attachmentDisposition(path),
		})
		if reason, refused := governanceRefusal(err); refused {
			c.JSON(http.StatusOK, artifactDownloadResponse{Status: "not_available", Reason: reason})
			return
		}
		if IsBucketNotConfigured(err) {
			WriteError(c, BucketNotConfiguredStatus, CodeBucketNotConfigured, BucketNotConfiguredMessage)
			return
		}
		if err != nil {
			WriteInternalError(c, err, "presign artifact download")
			return
		}
		if !ok {
			c.JSON(http.StatusOK, artifactDownloadResponse{
				Status: "not_available",
				Reason: "this tenant's storage can't mint direct download links, or the artifact is no longer in storage",
			})
			return
		}

		auditArtifactDownload(c, deps, principal, tenantID, art, eco, name, version, path)

		slog.InfoContext(ctx, "artifact download presigned", "ecosystem", eco, "name", name, "presign_host", p.Host)
		c.JSON(http.StatusOK, artifactDownloadResponse{
			Status:    "ok",
			URL:       p.URL,
			ExpiresAt: &p.ExpiresAt,
		})
	}
}

// downloadViaKurra reports whether the console's downloads of tenantID's files
// go through Kurra: its bucket has no public endpoint, so a presigned URL could
// only be signed for the address Kurra dials, and nothing says a browser can
// reach it. A bucket with a public endpoint is signed for that address. A
// tenant with no bucket, or a deployment that cannot say, is left to the
// presign path.
func downloadViaKurra(ctx context.Context, deps Deps, tenantID string) bool {
	if deps.Buckets == nil {
		return false
	}
	b, err := deps.Buckets.GetBucket(ctx, tenantID)
	if err != nil {
		return false
	}
	return b.PublicEndpoint == ""
}

// streamArtifact serves art's bytes as a download. It runs the gates the
// presign path runs, and refuses with an error rather than the JSON the
// console's request gets, because a browser tab is reading this response.
func streamArtifact(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, tenantID, eco, name, version, path string) {
	ctx := c.Request.Context()
	body, size, found, err := deps.Gateway.OpenHit(ctx, principal, art, adapter)
	opts := StreamOptions{Ecosystem: eco, Cache: "hit", Buffering: BufferingAllowed}
	noteOpenFailure(c, err, opts)
	if reason, refused := governanceRefusal(err); refused {
		WriteError(c, http.StatusForbidden, CodeForbidden, reason)
		return
	}
	if IsBucketNotConfigured(err) {
		WriteError(c, BucketNotConfiguredStatus, CodeBucketNotConfigured, BucketNotConfiguredMessage)
		return
	}
	if err != nil {
		WriteInternalError(c, err, "open artifact download")
		return
	}
	if !found {
		WriteError(c, http.StatusNotFound, CodeNotFound, "the artifact is no longer in storage")
		return
	}
	defer func() { _ = body.Close() }()

	auditArtifactDownload(c, deps, principal, tenantID, art, eco, name, version, path)
	slog.InfoContext(ctx, "artifact download streamed", "ecosystem", eco, "name", name)

	c.Header("Content-Type", storage.ContentTypeFor(path))
	c.Header("Content-Disposition", attachmentDisposition(path))
	c.Header("Cache-Control", "private, no-store")
	if size >= 0 {
		c.Header("Content-Length", strconv.FormatInt(size, 10))
	}
	c.Status(http.StatusOK)
	// A failed or short copy cuts the connection: a chunked response would
	// otherwise end cleanly and the browser would keep a truncated file as
	// complete.
	n, err := StreamBody(c, body, opts)
	base, _ := catalog.SplitEcosystem(eco)
	recordStreamUsage(c, deps, tenantID, base, n, true)
	if err != nil {
		slog.WarnContext(ctx, "artifact download stream broke", "ecosystem", eco, "name", name, "err", err)
	}
}

// auditArtifactDownload records a download, whether a URL was minted for it or
// Kurra served it.
func auditArtifactDownload(c *gin.Context, deps Deps, principal auth.Principal, tenantID string, art registry.Artifact, eco, name, version, path string) {
	if deps.Audit == nil {
		return
	}
	event := newAuditEvent(c, audit.ActionArtifactDownload)
	event.TenantID = tenantID
	event.OrganizationID = principal.OrganizationID
	event.Artifact = art.CacheKey()
	base, hosted := catalog.SplitEcosystem(eco)
	event.Detail = fmt.Sprintf("ecosystem=%s hosted=%t name=%s version=%s path=%s", base, hosted, name, version, path)
	if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
	}
}

// hostedFileServed reports whether the hosted registry behind rec serves the
// file now, writing a 404 when it does not: a removed, staged or
// policy-refused file keeps its catalog row and its bytes, but the console
// must not hand out what the registry itself refuses. A removed registry
// serves nothing. Otherwise mirror rows pass, and so do Docker and Helm rows,
// whose catalog follows their tags. An ecosystem with no HostedFileChecker
// gets no download.
func hostedFileServed(c *gin.Context, deps Deps, tenantID string, rec catalog.Record) bool {
	ctx := c.Request.Context()
	eco, hosted := catalog.SplitEcosystem(rec.Ecosystem)
	if !hosted {
		// A mirror's cached file is served while the mirror is: a removed
		// one keeps its rows and bytes until it is purged.
		if rec.RegistryID != "" && deps.Registries != nil {
			if _, err := deps.Registries.Get(ctx, tenantID, rec.RegistryID); err != nil {
				WriteError(c, http.StatusNotFound, CodeNotFound, "artifact not found")
				return false
			}
		}
		return true
	}
	// Hosted keys live under their registry's prefix. Get finds live
	// registries only, so a removed registry's files get no download.
	registryID, _, _ := strings.Cut(rec.StorageKey, "/")
	if registryID == "" || deps.Registries == nil {
		WriteError(c, http.StatusNotFound, CodeNotFound, "artifact not found")
		return false
	}
	reg, err := deps.Registries.Get(ctx, tenantID, registryID)
	if err != nil || reg.Kind != registries.KindHosted || string(reg.Ecosystem) != eco {
		WriteError(c, http.StatusNotFound, CodeNotFound, "artifact not found")
		return false
	}
	if eco == string(ecosystem.Docker) || eco == string(ecosystem.Helm) {
		return true
	}
	checker := hostedFileChecker(deps, eco)
	if checker == nil {
		WriteError(c, http.StatusNotFound, CodeNotFound, "artifact not found")
		return false
	}
	served, err := checker.HostedFileServed(ctx, reg, rec)
	if err != nil {
		WriteInternalError(c, err, "hosted file lookup")
		return false
	}
	if !served {
		WriteError(c, http.StatusNotFound, CodeNotFound, "artifact not found")
		return false
	}
	return true
}

// hostedFileRefused applies to a hosted file what hostedReadAllowed applies to
// its wire read, under the registry's own ecosystem rather than the catalog's
// "<ecosystem>-published": the tenant's disabled ecosystems and, for an
// ecosystem without its own policy, the governance blocklist. The gates the
// presign runs look rules up under the catalog ecosystem, which none names.
func hostedFileRefused(ctx context.Context, deps Deps, principal auth.Principal, rec catalog.Record) (string, bool) {
	eco, hosted := catalog.SplitEcosystem(rec.Ecosystem)
	if !hosted || deps.Gateway == nil {
		return "", false
	}
	gw := deps.Gateway
	if gw.Settings != nil {
		if settings, err := gw.Settings.EffectiveSettings(ctx, principal.TenantID); err == nil && cache.IsEcosystemDisabled(settings, eco) {
			return "the " + eco + " ecosystem is disabled for this tenant", true
		}
	}
	if ecosystemFlagsNotBlocks(eco) {
		return "", false
	}
	art := registry.Artifact{Ecosystem: eco, Name: rec.Name, Version: rec.Version, Path: rec.Path, Hosted: true}
	var blocked *cache.ErrArtifactBlocked
	switch err := gw.CheckBlocklist(ctx, principal, art); {
	case err == nil:
		return "", false
	case errors.As(err, &blocked):
		return blockedMessage(ctx, nil, art, blocked.Verdict), true
	default:
		return governanceUnavailableMessage(art), true
	}
}

// mirrorReservationDenied reports whether the organisation's hosted registries
// reserve (or have ever hosted) a name this mirror record carries — the same
// per-ecosystem derivation each ecosystem's wire handler runs, so the console
// cannot drift from it. failed is a lookup error the caller surfaces rather
// than serving. A nil denier (the reservation feature absent) denies nothing.
func mirrorReservationDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, rec catalog.Record, adapter registry.Adapter) (denied, failed bool) {
	if deps.MirrorDenier == nil {
		return false, false
	}
	ctx := c.Request.Context()
	var names []string
	switch reg.Ecosystem {
	case ecosystem.Maven:
		names = mavenDenyNames(rec.Path)
	case ecosystem.RPM:
		names = rpmFilenameNames(rec.Path)
	case ecosystem.PyPI:
		names = pypiRecordNames(rec)
	default:
		names = []string{rec.Name}
	}
	for _, name := range names {
		den, err := deps.MirrorDenier.MirrorDenied(ctx, principal.TenantID, reg.Ecosystem, name, reg.Addressing)
		if err != nil {
			slog.WarnContext(ctx, "mirror deny lookup failed", "ecosystem", reg.Ecosystem, "name", name, "err", err)
			return false, true
		}
		if den.Denied {
			return true, false
		}
	}
	// An RPM whose provides/obsoletes name is reserved shows only in the
	// repository's package listing, not in its file name.
	if reg.Ecosystem == ecosystem.RPM && !strings.HasSuffix(rec.Path, ".drpm") {
		if rpmA, ok := adapter.(*rpmregistry.Adapter); ok {
			locations, err := rpmDenyIndex.deniedLocations(c, deps, principal, reg, rpmA)
			if err != nil {
				slog.WarnContext(ctx, "rpm mirror package listing check failed", "registry_id", reg.ID, "err", err)
				return false, true
			}
			if _, d := locations[rec.Path]; d {
				return true, false
			}
		}
	}
	return false, false
}

// ecosystemFlagsNotBlocks reports whether a hosted serve of eco sets
// OwnBlocklistPolicy — it flags a denied package rather than refusing it, so
// the console's blocklist check must skip it to match the wire. apt and apk
// set it on their package serves; rpm sets it only on its metadata serve, so a
// denied rpm package IS refused on the wire and must be here too.
func ecosystemFlagsNotBlocks(eco string) bool {
	return eco == string(ecosystem.Apt) || eco == string(ecosystem.Apk)
}

// hostedFileChecker is the HostedFileChecker of ecosystem's hosted registries,
// or nil.
func hostedFileChecker(deps Deps, eco string) HostedFileChecker {
	var ext any
	switch ecosystem.Ecosystem(eco) {
	case ecosystem.NPM:
		ext = deps.NpmHosted
	case ecosystem.PyPI:
		ext = deps.PyPIHosted
	case ecosystem.Maven:
		ext = deps.MavenHosted
	case ecosystem.NuGet:
		ext = deps.NuGetHosted
	case ecosystem.Cargo:
		ext = deps.CargoHosted
	case ecosystem.RubyGems:
		ext = deps.RubyGemsHosted
	case ecosystem.Go:
		ext = deps.GoModuleHosted
	case ecosystem.Composer:
		ext = deps.ComposerHosted
	case ecosystem.RPM:
		ext = deps.RPMHosted
	case ecosystem.Apt:
		ext = deps.AptHosted
	case ecosystem.Apk:
		ext = deps.ApkHosted
	case ecosystem.Terraform:
		ext = deps.TerraformHosted
	}
	checker, _ := ext.(HostedFileChecker)
	return checker
}

// lookupCatalogRecord finds the cached artifact a lookup or download names.
// An optional storage_key query parameter picks one file exactly; without it,
// a file two mirrors cached is a 409 asking for one. It writes the error
// response and returns false when there is no single match.
func lookupCatalogRecord(c *gin.Context, deps Deps, tenantID, eco, name, version, path string) (catalog.Record, bool) {
	ctx := c.Request.Context()
	version, path = hostedOCIFile(ctx, deps, tenantID, eco, name, version, path)
	var (
		rec catalog.Record
		err error
	)
	// A Go module is catalogued under its own spelling; the escaped one an
	// older link or row carries is tried second.
	type spelling struct{ name, version string }
	spellings := []spelling{{name, version}}
	if base, _ := catalog.SplitEcosystem(eco); base == string(ecosystem.Go) {
		if cn, cv := gomodpath.Canonical(name), gomodpath.Canonical(version); cn != name || cv != version {
			spellings = []spelling{{cn, cv}, {name, version}}
		}
	}
	if key := c.Query("storage_key"); key != "" {
		kr, ok := deps.Catalog.(catalog.KeyReader)
		if !ok {
			WriteError(c, http.StatusNotFound, CodeNotFound, "artifact not found")
			return catalog.Record{}, false
		}
		rec, err = kr.GetByKey(ctx, tenantID, key)
		if err == nil && (rec.Ecosystem != eco || rec.Path != path || !slices.ContainsFunc(spellings, func(s spelling) bool { return rec.Name == s.name && rec.Version == s.version })) {
			err = catalog.ErrNotFound
		}
	} else {
		for _, s := range spellings {
			if rec, err = deps.Catalog.Get(ctx, tenantID, eco, s.name, s.version, path); !errors.Is(err, catalog.ErrNotFound) {
				break
			}
		}
	}
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		WriteError(c, http.StatusNotFound, CodeNotFound, "artifact not found")
		return catalog.Record{}, false
	case errors.Is(err, catalog.ErrAmbiguous):
		WriteError(c, http.StatusConflict, CodeConflict, "more than one registry cached this artifact; pass storage_key to choose one")
		return catalog.Record{}, false
	case err != nil:
		WriteInternalError(c, err, "get artifact")
		return catalog.Record{}, false
	}
	return rec, true
}

// governanceRefusal reports whether err is a governance gate refusing an
// artifact, with the reason to show.
func governanceRefusal(err error) (string, bool) {
	var blocked *cache.ErrArtifactBlocked
	if errors.As(err, &blocked) {
		if len(blocked.Verdict.Reasons) > 0 {
			return strings.Join(blocked.Verdict.Reasons, "; "), true
		}
		return "this artifact has been isolated or denylisted", true
	}
	var unavailable *cache.ErrBlocklistUnavailable
	if errors.As(err, &unavailable) {
		return governanceUnavailableMessage(unavailable.Artifact), true
	}
	var reputation *cache.ErrReputationBlocked
	if errors.As(err, &reputation) {
		if len(reputation.Verdict.Reasons) > 0 {
			return strings.Join(reputation.Verdict.Reasons, "; "), true
		}
		return "this artifact is blocked by name-reputation policy", true
	}
	var tooNew *cache.ErrAgeBlocked
	if errors.As(err, &tooNew) {
		if tooNew.Verdict.Reason != "" {
			return tooNew.Verdict.Reason, true
		}
		return "this version is below the minimum release age", true
	}
	var unsigned *cache.ErrSignatureBlocked
	if errors.As(err, &unsigned) {
		if unsigned.Verdict.Reason != "" {
			return unsigned.Verdict.Reason, true
		}
		return "the registry signature for this version could not be verified", true
	}
	var unattested *cache.ErrAttestationBlocked
	if errors.As(err, &unattested) {
		if unattested.Verdict.Reason != "" {
			return unattested.Verdict.Reason, true
		}
		return "the build attestation for this version could not be verified", true
	}
	return "", false
}

// attachmentDisposition is a Content-Disposition naming path's last segment,
// so a browser saves the download under the artifact's own file name.
func attachmentDisposition(path string) string {
	name := path
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if name == "" {
		return "attachment"
	}
	return mime.FormatMediaType("attachment", map[string]string{"filename": name})
}
