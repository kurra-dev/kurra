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
	Ecosystem      string
	Name           string
	Version        string
	Path           string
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
	List(ctx context.Context, tenantID string, filter ListFilter) (Page, error)
	Get(ctx context.Context, tenantID, ecosystem, name, version, path string) (Record, error)
}

// Store combines Recorder and Reader.
type Store interface {
	Recorder
	Reader
}
