// Package ociimage records OCI-protocol structure kurra's byte-cache
// (internal/catalog) has no concept of: which tag currently points at
// which manifest digest, and what a manifest is made of (config/layers,
// or per-platform child manifests for a multi-arch index).
//
// This is deliberately separate from internal/catalog: catalog only
// knows opaque cached bytes, keyed by ecosystem/name/version/path, and a
// tag-addressed manifest pull is always live-proxied and never cached
// (see internal/api/oci.go's ociProxyGetAuthenticated) — most real pulls
// (`docker pull foo:latest`) leave no cached_artifacts row for the
// manifest at all, only for the blobs it references. Store is the
// authoritative source for "what does this tag point at" and "what is
// this manifest made of" regardless of whether the manifest's own bytes
// were ever durably cached.
package ociimage

import (
	"context"
	"regexp"
	"time"
)

// digestPattern is the OCI/Docker content-addressed digest grammar this
// codebase actually accepts: sha256 only, exactly 64 lowercase hex
// characters. Shared between internal/api (which records a manifest's
// structure off an upstream-supplied response — see oci_manifest_parse.go)
// and enterprise/sbom (which later turns a recorded digest into a
// filesystem path — see ocilayout.go's fetchOrGetBlob) so a malformed or
// path-traversal-shaped digest never reaches either RecordManifest or
// os.WriteFile. Anchored (^...$), unlike internal/api's
// OCIManifestDigestPattern, which deliberately scans for occurrences
// inside a larger JSON body rather than validating one already-extracted
// string.
var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ValidDigest reports whether digest is a well-formed sha256 content
// digest — the only shape kurra's own storage/cache-key/filesystem-path
// construction ever safely handles. A manifest/index descriptor's
// "digest" field is attacker-controlled (it comes straight off an
// upstream registry's response, or, for a mirror registry,
// potentially a tenant-hostile one — see internal/registries), so this must
// be checked before the value is trusted for anything beyond opaque
// storage/comparison.
func ValidDigest(digest string) bool {
	return digestPattern.MatchString(digest)
}

// Role distinguishes what a ManifestEntry's digest points at.
type Role string

const (
	// RoleConfig is a manifest's single config blob — always position 0.
	RoleConfig Role = "config"
	// RoleLayer is one filesystem layer blob.
	RoleLayer Role = "layer"
	// RoleManifest is one child manifest of a multi-arch index/manifest
	// list — Platform is set, SizeBytes/MediaType describe the child
	// manifest itself, not a layer.
	RoleManifest Role = "manifest"
)

// Tag is a repo's tag currently pointing at ManifestDigest — mutable, a
// tag can be repointed by a later push/pull.
type Tag struct {
	Tag            string
	ManifestDigest string
	MediaType      string
	ResolvedAt     time.Time
}

// TagListFilter narrows ListTags's results. Unlike the other List*
// stores this backs, a repo's tag count is genuinely unbounded (not
// entitlement-bounded), which is why this is the one store in that set
// that also needed a new supporting index. Limit <= 0 means the default
// page size (internal/pagination.DefaultLimit).
type TagListFilter struct {
	Cursor string
	Limit  int
}

// TagPage is one page of ListTags's results.
type TagPage struct {
	Records    []Tag
	NextCursor string
	HasMore    bool
}

// ManifestEntry is one descriptor a manifest/index references. A
// manifest's structure is immutable once recorded — digest-addressed
// content can't legitimately change — so entries are write-once per
// (ecosystem, name, manifest digest).
type ManifestEntry struct {
	Role      Role
	Position  int // index within its own JSON array; RoleConfig is always 0
	Digest    string
	MediaType string
	SizeBytes int64
	Platform  string // set only for RoleManifest
	// RefDigest is, for an index's attestation manifest, the digest of the
	// platform manifest it describes; empty otherwise.
	RefDigest string
}

// HistoryEntry is one entry of an image config blob's "history" array —
// the per-layer record of what build instruction produced it. EmptyLayer
// is true for an instruction that produced no filesystem layer at all
// (ENV, CMD, LABEL, ...) — such an entry has no corresponding
// RoleLayer ManifestEntry; the non-empty entries, in order, line up
// 1:1 with a manifest's RoleLayer entries, also in order (the
// distribution spec guarantees this: len(non-empty history) ==
// len(rootfs.diff_ids) == len(manifest.layers)). Left for a caller to
// zip together rather than baked in here, matching how ManifestEntry
// stores what the wire format actually said rather than a derived view
// of it.
type HistoryEntry struct {
	Position   int // index within the config's own "history" JSON array
	Created    string
	CreatedBy  string
	Author     string
	Comment    string
	EmptyLayer bool
}

// HelmConfigMediaType is a manifest's config blob media type for a Helm
// OCI chart, per the Helm OCI Support spec — the one reliable signal for
// "is this actually a Helm chart," independent of which ecosystem label
// the upstream serving it was configured with. A single upstream (e.g.
// ghcr.io) can serve both container images and Helm charts under
// different repo paths on the same hostname, so the upstream/tenant's
// static Ecosystem ("docker"/"helm") is
// only ever a routing/rate-limit/storage-partition label, never proof of
// what a specific manifest's config blob actually contains. See
// maybeRecordOCIConfigMetadata, the one place this decides anything.
const HelmConfigMediaType = "application/vnd.cncf.helm.config.v1+json"

// ChartMaintainer is one Helm chart maintainer, straight off Chart.yaml's
// maintainers array.
type ChartMaintainer struct {
	Name  string
	Email string
}

// ChartDependency is one Helm chart dependency, straight off Chart.yaml's
// dependencies array — just the fields worth showing on a package detail
// page, not Helm's full chart.Dependency shape (condition/tags/alias/
// import-values/enabled).
type ChartDependency struct {
	Name       string
	Version    string
	Repository string
}

// ChartMetadata is a Helm chart's Chart.yaml-derived fields, decoded from
// its manifest's config blob — see internal/api/oci_helm_chart_metadata.go
// for where these bytes actually get parsed.
type ChartMetadata struct {
	Version      string
	AppVersion   string
	Description  string
	Maintainers  []ChartMaintainer
	Dependencies []ChartDependency
}

// Store records and reads back tag/manifest-structure bookkeeping for
// one tenant's OCI-family repos (docker, helm, or any other
// distribution-spec mirror).
type Store interface {
	// RecordTag upserts name's current tag->digest pointer.
	RecordTag(ctx context.Context, tenantID, upstreamID, ecosystem, name, tag, digest, mediaType string) error
	// RecordManifest persists digest's structure. A no-op if digest is
	// already recorded — manifests are content-addressed, so an existing
	// row's entries never need updating, only a cheap existence check.
	RecordManifest(ctx context.Context, tenantID, upstreamID, ecosystem, name, digest string, entries []ManifestEntry) error
	// RecordImageHistory persists configDigest's build history — same
	// content-addressed, write-once posture as RecordManifest, since a
	// config blob's bytes (and therefore its history) can never
	// legitimately change once digest-addressed.
	RecordImageHistory(ctx context.Context, tenantID, upstreamID, ecosystem, name, configDigest string, entries []HistoryEntry) error
	// ConfigDigestSize reports whether digest is already known to be a
	// manifest's config blob for (ecosystem, name) — recorded by an
	// earlier RecordManifest call's RoleConfig entry — and its declared
	// size and media type. ok is false for a digest kurra has never
	// recorded as a config (an ordinary layer blob, or a config blob
	// whose manifest was never itself recorded) — the signal a
	// first-time blob download uses to decide whether it's looking at a
	// config worth parsing at all; mediaType is what then decides
	// *which* parser (see HelmConfigMediaType).
	ConfigDigestSize(ctx context.Context, tenantID, upstreamID, ecosystem, name, digest string) (sizeBytes int64, mediaType string, ok bool, err error)
	// ListTags returns one repo's known tags, most-recently resolved
	// first, keyset-paginated per filter.
	ListTags(ctx context.Context, tenantID, ecosystem, name string, filter TagListFilter) (TagPage, error)
	// GetManifest returns digest's recorded structure, ordered by role
	// then position. Returns an empty, nil-error slice if nothing has
	// been recorded for it yet (a manifest kurra has never actually seen
	// the bytes of) — there's no real distinction between "digest
	// unknown" and "digest known but has no entries," so unlike
	// catalog.Get this has no ErrNotFound of its own.
	GetManifest(ctx context.Context, tenantID, ecosystem, name, digest string) ([]ManifestEntry, error)
	// GetImageHistory returns configDigest's recorded history, ordered by
	// position. Same empty-not-error posture as GetManifest for a config
	// digest kurra has never actually parsed.
	GetImageHistory(ctx context.Context, tenantID, ecosystem, name, configDigest string) ([]HistoryEntry, error)
	// RecordChartMetadata persists configDigest's parsed Chart.yaml
	// fields — same content-addressed, write-once posture as
	// RecordImageHistory, since a config blob's bytes (and therefore its
	// metadata) can never legitimately change once digest-addressed.
	RecordChartMetadata(ctx context.Context, tenantID, upstreamID, ecosystem, name, configDigest string, meta ChartMetadata) error
	// GetChartMetadata returns configDigest's recorded Chart.yaml fields.
	// found is false for a config digest kurra has never parsed — a
	// chart pulled before this existed, one whose config blob was too
	// large to buffer, or any non-Helm ecosystem, which never records
	// this at all.
	GetChartMetadata(ctx context.Context, tenantID, ecosystem, name, configDigest string) (meta ChartMetadata, found bool, err error)
	// ResolveEcosystem reports which ecosystem digest was actually
	// recorded under for (tenant, upstream, name) — the value an earlier
	// RecordManifest call resolved to, which can differ from ecosystem
	// (the upstream's own static label, tried first as the fast,
	// common-case path) since a registry like ghcr.io can serve both
	// container images and Helm charts under the same hostname/upstream
	// — see HelmConfigMediaType's doc. ok is false only when digest has
	// never been recorded under any ecosystem for this (tenant,
	// upstream, name) at all, in which case ecosystem itself is the only
	// signal a caller has left. A blob GET must resolve through this
	// before building its own cache key (registry.Artifact.Ecosystem) —
	// otherwise it would read/write a different partition than whatever
	// RecordManifest actually filed the digest's structure under,
	// breaking caching for the mislabeled repo entirely.
	ResolveEcosystem(ctx context.Context, tenantID, upstreamID, ecosystem, name, digest string) (resolved string, ok bool, err error)
}
