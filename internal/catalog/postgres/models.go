package postgres

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/catalog"
)

// dbCachedArtifact is the cached_artifacts row model.
type dbCachedArtifact struct {
	bun.BaseModel `bun:"table:cached_artifacts,alias:c"`

	ID             int64     `bun:"id,pk,autoincrement"`
	TenantID       string    `bun:"tenant_id,notnull"`
	StorageKey     string    `bun:"storage_key,notnull"`
	Ecosystem      string    `bun:"ecosystem,notnull"`
	Name           string    `bun:"name,notnull"`
	Version        string    `bun:"version,notnull"`
	Path           string    `bun:"path,notnull"`
	Platform       *string   `bun:"platform"`
	UpstreamID     *string   `bun:"upstream_id"`
	RegistryID     *string   `bun:"registry_id"`
	SizeBytes      int64     `bun:"size_bytes,notnull"`
	SHA256         string    `bun:"sha256,notnull"`
	SHA1           string    `bun:"sha1,notnull"`
	SRI            string    `bun:"sri,notnull"`
	CachedAt       time.Time `bun:"cached_at,notnull,default:now()"`
	LastAccessedAt time.Time `bun:"last_accessed_at,notnull,default:now()"`
	DownloadCount  int64     `bun:"download_count,notnull,default:1"`
	SourceName     string    `bun:"source_name,notnull"`
}

func (r dbCachedArtifact) toDomain() catalog.Record {
	return catalog.Record{
		StorageKey:     r.StorageKey,
		Ecosystem:      r.Ecosystem,
		Name:           r.Name,
		Version:        r.Version,
		Path:           r.Path,
		Platform:       strVal(r.Platform),
		UpstreamID:     strVal(r.UpstreamID),
		RegistryID:     strVal(r.RegistryID),
		SizeBytes:      r.SizeBytes,
		SHA256:         r.SHA256,
		SHA1:           r.SHA1,
		SRI:            r.SRI,
		CachedAt:       r.CachedAt,
		LastAccessedAt: r.LastAccessedAt,
		DownloadCount:  r.DownloadCount,
		SourceName:     r.SourceName,
	}
}

// packageSummaryRow is ListPackages's GROUP BY read — no table of its
// own, same shape as usage/postgres's usageAggregate.
type packageSummaryRow struct {
	Ecosystem      string    `bun:"ecosystem"`
	Name           string    `bun:"name"`
	VersionCount   int64     `bun:"version_count"`
	LastAccessedAt time.Time `bun:"last_accessed_at"`
	DownloadCount  int64     `bun:"download_count"`
}

func (r packageSummaryRow) toDomain() catalog.PackageSummary {
	return catalog.PackageSummary{
		Ecosystem:      r.Ecosystem,
		Name:           r.Name,
		VersionCount:   r.VersionCount,
		LastAccessedAt: r.LastAccessedAt,
		DownloadCount:  r.DownloadCount,
	}
}

// distinctVersionRow is ListDistinctVersions's DISTINCT read — no table
// of its own, same shape as packageSummaryRow above.
type distinctVersionRow struct {
	Name    string `bun:"name"`
	Version string `bun:"version"`
}

// tenantForVersionRow is ListTenantsForVersion's DISTINCT read — no table
// of its own, same shape as distinctVersionRow above.
type tenantForVersionRow struct {
	TenantID string `bun:"tenant_id"`
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func strVal(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// distroVersionRow is ListDistinctDistroVersions's grouped read.
type distroVersionRow struct {
	Name       string   `bun:"name"`
	Version    string   `bun:"version"`
	SourceName string   `bun:"source_name"`
	SamplePath string   `bun:"sample_path"`
	Releases   []string `bun:"releases,array"`
	PathHeads  []string `bun:"path_heads,array"`
}
