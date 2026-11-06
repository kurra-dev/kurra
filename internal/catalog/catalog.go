// Package catalog records per-tenant metadata about what's actually
// cached — checksums, size, and access stats — so it can be searched and
// inspected. storage.Store itself only knows opaque blobs; nothing else
// tracks what's in them.
package catalog

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registry"
)

// ErrNotFound is returned by Reader.Get when no cached artifact matches.
var ErrNotFound = errors.New("catalog: not found")

// ErrAmbiguous is returned by Reader.Get when more than one cached artifact
// matches, as when two mirrors of one ecosystem cached the same file; the
// caller looks it up by storage key instead (KeyReader).
var ErrAmbiguous = errors.New("catalog: more than one cached artifact matches")

// HostedEcosystemSuffix is what a hosted registry's files add to their
// ecosystem's id in the catalog ("npm" becomes "npm-published"). It is how the
// catalog tells them from the files a mirror cached; the API never shows it.
const HostedEcosystemSuffix = "-published"

// HostedEcosystem is the catalog ecosystem of the files a hosted registry of
// ecosystem publishes. An id that already has the suffix is returned as is.
func HostedEcosystem(ecosystem string) string {
	if strings.HasSuffix(ecosystem, HostedEcosystemSuffix) {
		return ecosystem
	}
	return ecosystem + HostedEcosystemSuffix
}

// SplitEcosystem splits a catalog ecosystem into the ecosystem it belongs to and
// whether its files were published to a hosted registry.
func SplitEcosystem(catalogEcosystem string) (ecosystem string, hosted bool) {
	if base, ok := strings.CutSuffix(catalogEcosystem, HostedEcosystemSuffix); ok && base != "" {
		return base, true
	}
	return catalogEcosystem, false
}

// ErrHostedSuffix is returned by AddressedEcosystem for an ecosystem that
// already carries HostedEcosystemSuffix.
var ErrHostedSuffix = errors.New(`name the ecosystem, and set hosted to true for a package published to a hosted registry`)

// AddressedEcosystem is the catalog ecosystem of the package an API request
// names by its ecosystem and hosted. The request names the ecosystem itself,
// so one given with the suffix is refused.
func AddressedEcosystem(ecosystem string, hosted bool) (string, error) {
	if _, ok := SplitEcosystem(ecosystem); ok {
		return "", ErrHostedSuffix
	}
	if hosted && ecosystem != "" {
		return HostedEcosystem(ecosystem), nil
	}
	return ecosystem, nil
}

// FilterEcosystems is the catalog ecosystems a list filter of ecosystems and
// hosted covers: each ecosystem's mirrors' and hosted packages, or only the
// hosted (hosted true) or the mirrors' (hosted false). With no ecosystems,
// hosted alone covers every ecosystem's, and nil hosted filters nothing.
func FilterEcosystems(ecosystems []string, hosted *bool) ([]string, error) {
	if len(ecosystems) == 0 {
		if hosted == nil {
			return nil, nil
		}
		ecosystems = ecosystem.Names()
	}
	out := make([]string, 0, 2*len(ecosystems))
	for _, e := range ecosystems {
		if _, ok := SplitEcosystem(e); ok {
			return nil, ErrHostedSuffix
		}
		if hosted == nil || !*hosted {
			out = append(out, e)
		}
		if hosted == nil || *hosted {
			out = append(out, HostedEcosystem(e))
		}
	}
	return out, nil
}

// KeyReader finds a cached artifact by its storage key, which is unique.
type KeyReader interface {
	GetByKey(ctx context.Context, tenantID, storageKey string) (Record, error)
}

// Record is one cached artifact's catalog entry.
type Record struct {
	// StorageKey is the object's key in the tenant's bucket.
	StorageKey string
	Ecosystem  string
	Name       string
	Version    string
	Path       string
	// Platform is a human-readable OS/arch label ("linux_amd64") — see
	// registry.Artifact.Platform's doc. Empty for every ecosystem but
	// Terraform's provider archives and Homebrew's bottles; when non-empty,
	// it's the real
	// dimension distinguishing rows that otherwise share Ecosystem/Name/
	// Version, not something derived from Path.
	Platform   string
	UpstreamID string
	// RegistryID is the mirror registry that fetched the file; empty for a
	// hosted registry's file and for rows cached before it was recorded.
	RegistryID     string
	SizeBytes      int64
	SHA256         string
	SHA1           string
	SRI            string
	CachedAt       time.Time
	LastAccessedAt time.Time
	DownloadCount  int64
	// SourceName is the source package a binary package was built from, when
	// its file says; empty otherwise.
	SourceName string
}

// MirrorID is the id of the mirror registry that fetched the file: the one
// recorded for it, which docker and helm rows have always carried as their
// upstream. Empty when no mirror is known.
func (r Record) MirrorID() string {
	if r.RegistryID != "" {
		return r.RegistryID
	}
	return r.UpstreamID
}

// ListFilter narrows List's results. Limit <= 0 means the default page
// size — see the postgres implementation.
//
// Every text field below follows the same include/exclude shape: the
// field itself is a comma-separated list of values OR'd together
// ("ecosystem=npm,pypi" matches either), and the matching NotX field is a
// comma-separated list AND-NOT'd in ("not_ecosystem=docker" excludes it).
// This is what backs the package browser's "-key:value" negation and
// repeated-qualifier OR syntax (see web/src/app/lib/search-query.ts) while
// keeping the wire contract one plain param per field, not an opaque
// filter DSL.
//
// Version/Platform/Path/Upstream/Name/Ecosystem are all row-level: for
// ListPackages, which groups by (ecosystem, name), these WHERE clauses
// apply before the GROUP BY. Ecosystem/Name never vary within a group, so
// filtering on those is equivalent to filtering the resulting groups —
// but Version/Platform/Path do vary across a package's cached versions,
// so filtering on those narrows which versions count toward
// PackageSummary.VersionCount/DownloadCount too: "version:1.2.3" returns
// only packages with a matching version cached, and reports a count of 1
// even if more versions are cached, not the package's true total.
type ListFilter struct {
	Ecosystem    string
	NotEcosystem string
	Name         string
	NotName      string
	Cursor       string
	Limit        int

	// Hosted keeps only the files published to a hosted registry (true) or
	// only the files a mirror cached (false); nil keeps both. A hosted
	// registry's files carry their ecosystem's id with HostedEcosystemSuffix
	// added.
	Hosted *bool

	// Version/NotVersion, Path/NotPath match by substring (ILIKE), same as
	// Name. Platform/NotPlatform and Upstream/NotUpstream match exactly —
	// both are enum-like values (an OS/arch label, an upstream's name).
	Version     string
	NotVersion  string
	Platform    string
	NotPlatform string
	Path        string
	NotPath     string
	// Upstream matches by the display name of the tenant's mirror registry
	// (internal/registries.Registry.DisplayName), not upstream_id
	// directly. Only docker/helm rows carry a real upstream_id (the id of
	// their mirror registry) — this filter is a no-op elsewhere until that
	// changes.
	Upstream    string
	NotUpstream string

	// SHA256/SHA1 match their respective column exactly. SHA matches
	// whichever of sha256/sha1/sri equals it — the generic "sha:" qualifier
	// when the caller doesn't know which digest they have.
	SHA256 string
	SHA1   string
	SHA    string

	// MinSizeBytes/MaxSizeBytes/MinDownloadCount/MaxDownloadCount bound
	// size_bytes/download_count inclusively. CachedAfter/CachedBefore and
	// AccessedAfter/AccessedBefore bound cached_at/last_accessed_at
	// inclusively. nil means unbounded on that side.
	//
	// For ListPackages, which groups multiple rows into one PackageSummary,
	// size/download bounds apply to the aggregate PackageSummary itself
	// reports (max(size_bytes), sum(download_count)) — not to each
	// underlying row — precisely so a Terraform provider's tiny
	// SHA256SUMS/.sig sidecar rows can't make its real (much larger)
	// platform archive slip under a MaxSizeBytes bound. See the postgres
	// implementation's applyPackageSizeHaving.
	MinSizeBytes     *int64
	MaxSizeBytes     *int64
	MinDownloadCount *int64
	MaxDownloadCount *int64
	CachedAfter      *time.Time
	CachedBefore     *time.Time
	AccessedAfter    *time.Time
	AccessedBefore   *time.Time
}

// Page is one page of List's results.
type Page struct {
	Records    []Record
	NextCursor string
	HasMore    bool
}

// PackageSummary aggregates every cached version of one (ecosystem, name)
// into a single row — the browse page groups by package, not by version,
// so a package with thousands of cached versions still shows one row
// (see ListVersions for the exploded per-version list a detail page's
// version selector needs).
type PackageSummary struct {
	Ecosystem      string
	Name           string
	VersionCount   int64
	LastAccessedAt time.Time
	DownloadCount  int64
}

// PackagePage is one page of ListPackages's results.
type PackagePage struct {
	Records    []PackageSummary
	NextCursor string
	HasMore    bool
}

// DistinctVersion is one distinct (package name, version) pair found in
// ListDistinctVersions — see that method's doc.
type DistinctVersion struct {
	Name    string
	Version string
}

// DistinctVersionFilter narrows ListDistinctVersions's results. It's
// deliberately smaller than ListFilter: cross-tenant/cross-ecosystem
// qualifiers (Upstream, SHA, size/download bounds, ...) don't make sense
// against a DISTINCT-collapsed, single-ecosystem result set. Limit <= 0
// means the default page size — see the postgres implementation.
type DistinctVersionFilter struct {
	Cursor string
	Limit  int
}

// DistinctVersionPage is one page of ListDistinctVersions's results.
type DistinctVersionPage struct {
	Versions   []DistinctVersion
	NextCursor string
	HasMore    bool
}

// DistroVersion is a distinct (binary package name, version) of a distro
// ecosystem, with what its advisories are filed against.
type DistroVersion struct {
	Name    string
	Version string
	// SourceName is the source package a cached file stated; SamplePath is one
	// cached file's path, to recover it from when none did (see
	// advisory.SourceName).
	SourceName string
	SamplePath string
	// Releases are the OSV releases ("Debian:12") of the mirrors caching it;
	// none when no such mirror has one set.
	Releases []string
	// PathHeads are the first path segments of the files cached for it, which
	// name the branch of a distro whose paths do (Alpine's v3.20).
	PathHeads []string
}

// DistroVersionPage is one page of ListDistinctDistroVersions's results.
type DistroVersionPage struct {
	Versions   []DistroVersion
	NextCursor string
	HasMore    bool
}

// DistroVersionLister is implemented by a Reader that can list a distro
// ecosystem's cached versions with their source package and releases.
type DistroVersionLister interface {
	ListDistinctDistroVersions(ctx context.Context, ecosystem string, filter DistinctVersionFilter) (DistroVersionPage, error)
}

// TenantsForVersionPage is one page of TenantIDs for a given (ecosystem,
// name, version) — see Reader.ListTenantsForVersion.
type TenantsForVersionPage struct {
	TenantIDs  []string
	NextCursor string
	HasMore    bool
}

// Recorder records cache-population and cache-access events.
// Gateway.Catalog is nil by default (see internal/cache) — every call
// site treats recording as best-effort, so a Recorder failing never
// fails the fetch it's recording.
type Recorder interface {
	// RecordCache upserts storageKey's catalog row after art has been
	// freshly populated into storage — sizeBytes/sha256/sha1/sri are of
	// the bytes just written. A row that already exists (storageKey was
	// evicted from storage and just re-fetched) has its checksums/size
	// refreshed and download_count incremented, rather than being
	// treated as a new download.
	RecordCache(ctx context.Context, tenantID, storageKey string, art registry.Artifact, sizeBytes int64, sha256, sha1, sri string) error
	// RecordAccess bumps storageKey's last_accessed_at and
	// download_count on a cache hit.
	RecordAccess(ctx context.Context, storageKey string) error
}

// DigestReader is an optional Recorder extension: it reads back the SHA-256
// the catalog holds for a stored object, from before its last population.
type DigestReader interface {
	// StoredDigest returns storageKey's recorded SHA-256; found is false when
	// the catalog has no row for it.
	StoredDigest(ctx context.Context, storageKey string) (sha256 string, found bool, err error)
}

// FirstCachedQuery names a package version in one registry. PathPrefix, when
// set, narrows the match to files whose path starts with it, for an ecosystem
// whose publish time is keyed finer than the version.
type FirstCachedQuery struct {
	RegistryID, Ecosystem, Name, Version, PathPrefix string
}

// FirstCachedReader is an optional Reader extension: it says when a
// registry first cached any file of a package version.
type FirstCachedReader interface {
	// FirstCachedAt returns the earliest cached_at of the files q names;
	// found is false when none is cached. A query with no RegistryID matches
	// only files cached outside any registry.
	FirstCachedAt(ctx context.Context, tenantID string, q FirstCachedQuery) (at time.Time, found bool, err error)
}

// Reader reads back the catalog for search/inspect.
type Reader interface {
	// List searches individual cached versions — kept for Get's sibling
	// use elsewhere in this package; the search/browse API route now
	// calls ListPackages instead (see internal/api/artifacts.go).
	List(ctx context.Context, tenantID string, filter ListFilter) (Page, error)
	// ListPackages searches grouped by (ecosystem, name) — one row per
	// package regardless of how many versions are cached under it.
	// filter.Name matches by substring, same as List.
	ListPackages(ctx context.Context, tenantID string, filter ListFilter) (PackagePage, error)
	// ListVersions keyset-paginates every cached version of one exact
	// ecosystem+name pair, most-recently-cached first — this backs a
	// package detail page's version selector, which can't assume there
	// are only a handful of versions to choose from.
	ListVersions(ctx context.Context, tenantID, ecosystem, name string, filter ListFilter) (Page, error)
	// ListDistinctVersions keyset-paginates the distinct (name, version)
	// pairs cached for ecosystem across every tenant, collapsing the same
	// package/version cached under two different tenants into one row. It
	// exists for a proactive security sweep that re-checks advisories for
	// everything kurra has ever cached: that sweep needs each
	// package/version examined once, not once per tenant that happened to
	// cache it. Unlike ListVersions, there's no (tenant, name) to scope
	// to — the result can span the whole ecosystem — hence the same
	// keyset-paginated shape. Rows with no version (ecosystems such as PyPI
	// and docker that record none) are skipped: there is no version to check.
	ListDistinctVersions(ctx context.Context, ecosystem string, filter DistinctVersionFilter) (DistinctVersionPage, error)
	// ListTenantsForVersion keyset-paginates the distinct tenant IDs that
	// currently have exactly (ecosystem, name, version) cached. It exists
	// for the mirror image of ListDistinctVersions's sweep: once a
	// package/version's advisories change, only the tenants actually
	// caching that exact version need their automatic block verdict
	// re-evaluated, not every tenant in the system. A single popular
	// package/version could plausibly be cached by a large number of
	// tenants, hence the same keyset-paginated shape as everything else
	// in this file rather than an unbounded slice. filter reuses
	// DistinctVersionFilter — its Cursor/Limit are all this needs; the
	// (ecosystem, name, version) triple is exact-match, same as Get.
	ListTenantsForVersion(ctx context.Context, ecosystem, name, version string, filter DistinctVersionFilter) (TenantsForVersionPage, error)
	Get(ctx context.Context, tenantID, ecosystem, name, version, path string) (Record, error)
}

// PrefixChecker answers whether the tenant has any cached object whose
// storage key starts with prefix. A mirror registry keeps everything it
// cached under its own key prefix, so it tells whether that mirror ever
// fetched a package.
type PrefixChecker interface {
	HasPrefix(ctx context.Context, tenantID, prefix string) (bool, error)
}

// PrefixForgetter drops the catalog rows of every object whose storage key
// starts with prefix, for a registry whose cached content was deleted.
type PrefixForgetter interface {
	ForgetPrefix(ctx context.Context, tenantID, prefix string) (int, error)
}

// FileForgetter drops the catalog row of a hosted registry's file that was
// removed, found by what the file is rather than by its storage key, which a
// removal can no longer look up. keyPrefix is the registry's storage prefix.
// Forgetting a file with no row is not an error.
type FileForgetter interface {
	ForgetFile(ctx context.Context, tenantID, keyPrefix string, art registry.Artifact) error
	// ForgetFilesExcept drops the rows of the package ecosystem/name under
	// keyPrefix whose version is not in keepVersions.
	ForgetFilesExcept(ctx context.Context, tenantID, keyPrefix, ecosystem, name string, keepVersions []string) error
	// ForgetKey drops the row of the object stored at storageKey, for an
	// object that was deleted.
	ForgetKey(ctx context.Context, tenantID, storageKey string) error
}

// ContentChecker answers whether the tenant has anything in storage: a
// mirror's cached object or a hosted registry's published one, both of which
// are catalogued when written.
type ContentChecker interface {
	HasAny(ctx context.Context, tenantID string) (bool, error)
}

// IdleFilter selects cached files of mirror registries that nobody has fetched
// since IdleBefore, for the job that evicts them.
type IdleFilter struct {
	// TenantID, when set, limits the selection to one tenant.
	TenantID string
	// Ecosystem is required.
	Ecosystem string
	// IdleBefore selects files last accessed before this time.
	IdleBefore time.Time
	// PathContains and PathExcludes narrow by the file's repository path:
	// when set, the path must (not) contain the text.
	PathContains, PathExcludes string
	// AfterKey is where a page starts: files whose storage key sorts after
	// it. Pass the last key of the previous page.
	AfterKey string
	// Limit bounds the page; the implementation's default when <= 0.
	Limit int
}

// IdleEntry is one cached file selected by IdleFilter.
type IdleEntry struct {
	TenantID   string
	StorageKey string
}

// Pruner lists and forgets cached files that have gone unused. Only files of
// mirror registries are listed: a hosted registry's files are its content, not
// a cache.
type Pruner interface {
	// ListIdle returns a page of files matching f, ordered by storage key.
	ListIdle(ctx context.Context, f IdleFilter) ([]IdleEntry, error)
	// ForgetIdle removes the catalog row of storageKey unless the file was
	// accessed at or after idleBefore in the meantime.
	ForgetIdle(ctx context.Context, storageKey string, idleBefore time.Time) error
}

// Store combines Recorder and Reader.
type Store interface {
	Recorder
	Reader
}
