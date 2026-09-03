// Package catalog records per-tenant metadata about what's actually
// cached — checksums, size, and access stats — so it can be searched and
// inspected. storage.Store itself only knows opaque blobs; nothing else
// tracks what's in them. See the architecture doc.
package catalog

import (
	"context"
	"errors"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// ErrNotFound is returned by Reader.Get when no cached artifact matches.
var ErrNotFound = errors.New("catalog: not found")

// Record is one cached artifact's catalog entry.
type Record struct {
	Ecosystem string
	Name      string
	Version   string
	Path      string
	// Platform is a human-readable OS/arch label ("linux_amd64") — see
	// registry.Artifact.Platform's doc. Empty for every ecosystem but
	// Terraform's provider archives; when non-empty, it's the real
	// dimension distinguishing rows that otherwise share Ecosystem/Name/
	// Version, not something derived from Path.
	Platform       string
	UpstreamID     string
	SizeBytes      int64
	SHA256         string
	SHA1           string
	SRI            string
	CachedAt       time.Time
	LastAccessedAt time.Time
	DownloadCount  int64
}

// ListFilter narrows List's results. Limit <= 0 means the default page
// size — see the postgres implementation.
type ListFilter struct {
	Ecosystem string
	Name      string
	Cursor    string
	Limit     int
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
	RecordCache(ctx context.Context, tenantID, projectID, storageKey string, art registry.Artifact, sizeBytes int64, sha256, sha1, sri string) error
	// RecordAccess bumps storageKey's last_accessed_at and
	// download_count on a cache hit.
	RecordAccess(ctx context.Context, storageKey string) error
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
	Get(ctx context.Context, tenantID, ecosystem, name, version, path string) (Record, error)
}

// Store combines Recorder and Reader.
type Store interface {
	Recorder
	Reader
}
