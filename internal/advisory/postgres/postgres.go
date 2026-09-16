// Package postgres is the PostgreSQL implementation of advisory.Store,
// built on bun (github.com/uptrace/bun), against the npm_advisory_cache
// table (internal/db/migrations).
package postgres

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/advisory"
)

// defaultListLimit/maxListLimit bound ListForTenant's page size — same
// values internal/catalog/postgres.boundLimit uses, unmeasured but
// consistent with every other keyset-paginated list in this codebase.
const (
	defaultListLimit = 50
	maxListLimit     = 200
)

// dbAdvisoryCache is the npm_advisory_cache row model.
type dbAdvisoryCache struct {
	bun.BaseModel `bun:"table:npm_advisory_cache,alias:a"`

	Ecosystem   string          `bun:"ecosystem,pk"`
	PackageName string          `bun:"package_name,pk"`
	Version     string          `bun:"version,pk"`
	Advisories  json.RawMessage `bun:"advisories,notnull"`
	CheckedAt   time.Time       `bun:"checked_at,notnull,default:now()"`
}

// Store implements advisory.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// Get implements advisory.Store.
func (s *Store) Get(ctx context.Context, ecosystem, name, version string) (advisory.Entry, bool, error) {
	row := new(dbAdvisoryCache)
	err := s.db.NewSelect().Model(row).
		Where("ecosystem = ?", ecosystem).
		Where("package_name = ?", name).
		Where("version = ?", version).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return advisory.Entry{}, false, nil
	}
	if err != nil {
		return advisory.Entry{}, false, err
	}
	return advisory.Entry{Advisories: row.Advisories, CheckedAt: row.CheckedAt}, true, nil
}

// Set implements advisory.Store — an upsert, since a re-check of an
// already-cached (ecosystem, name, version) is the common case (that's
// the whole point of the TTL/sweep freshness model), not a first
// sighting.
func (s *Store) Set(ctx context.Context, ecosystem, name, version string, advisories json.RawMessage, checkedAt time.Time) error {
	row := &dbAdvisoryCache{
		Ecosystem:   ecosystem,
		PackageName: name,
		Version:     version,
		Advisories:  advisories,
		CheckedAt:   checkedAt,
	}
	// "a" is the model's bun alias (see dbAdvisoryCache's bun.BaseModel
	// tag), not the literal table name — same reasoning as
	// catalog/postgres.Store.RecordCache's ON CONFLICT clause.
	_, err := s.db.NewInsert().
		Model(row).
		On("CONFLICT (ecosystem, package_name, version) DO UPDATE").
		Set("advisories = EXCLUDED.advisories").
		Set("checked_at = EXCLUDED.checked_at").
		Exec(ctx)
	return err
}

// ListForTenant implements advisory.Store — see its doc for why this
// reaches into cached_artifacts directly rather than going through
// internal/catalog's own Reader interface. cached_artifacts isn't
// modeled in this package (no dbCachedArtifact type here — see
// internal/catalog/postgres/models.go for the real model); it's
// referenced by literal table/column name in a raw EXISTS subquery,
// exactly the coupling the security advisories UI design's open
// question 1 flags as this option's tradeoff.
func (s *Store) ListForTenant(ctx context.Context, tenantID string, filter advisory.TenantAdvisoryFilter) (advisory.TenantAdvisoryPage, error) {
	limit := boundLimit(filter.Limit)

	q := s.db.NewSelect().
		Model((*dbAdvisoryCache)(nil)).
		Where("jsonb_array_length(a.advisories) > 0").
		// c.version = a.version alone would never match an npm row: npm
		// never sets registry.Artifact.Version on the wire, so
		// cached_artifacts.version is "" for every npm tarball (confirmed
		// against a real cached row) — the real version only lives in
		// c.path's filename (see advisory.VersionFromNPMTarballPath's
		// doc). c.path LIKE '%-<version>.tgz' is that same check's SQL
		// equivalent — safe combined with the exact name match just
		// above (a same-named package's *other* version can share a
		// version-string suffix, e.g. "1.0" inside "21.0", but not the
		// "-1.0.tgz" tail with the hyphen included). Kept alongside the
		// exact match (not instead of it) so a future ecosystem that
		// does set a real version column still matches directly.
		Where(`EXISTS (
			SELECT 1 FROM cached_artifacts c
			WHERE c.tenant_id = ? AND c.ecosystem = a.ecosystem AND c.name = a.package_name
			AND (c.version = a.version OR c.path LIKE '%-' || a.version || '.tgz')
		)`, tenantID)

	if filter.Ecosystem != "" {
		q = q.Where("a.ecosystem = ?", filter.Ecosystem)
	}
	if filter.MinSeverity != "" {
		severities := advisory.SeveritiesAtLeast(filter.MinSeverity)
		q = q.Where(`EXISTS (
			SELECT 1 FROM jsonb_array_elements(a.advisories) elem WHERE elem->>'severity' = ANY(?)
		)`, pgdialect.Array(severities))
	}
	if filter.Cursor != "" {
		name, version, err := decodePairCursor(filter.Cursor)
		if err != nil {
			return advisory.TenantAdvisoryPage{}, fmt.Errorf("advisory: %w", err)
		}
		q = q.Where("(a.package_name, a.version) > (?, ?)", name, version)
	}

	var rows []dbAdvisoryCache
	// Fetch one extra row to learn whether there's a next page without a
	// separate COUNT query — same trick internal/catalog/postgres's
	// List/ListPackages/ListDistinctVersions use.
	if err := q.OrderExpr("a.package_name ASC, a.version ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return advisory.TenantAdvisoryPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := advisory.TenantAdvisoryPage{Rows: make([]advisory.TenantAdvisoryRow, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Rows[i] = advisory.TenantAdvisoryRow{
			Ecosystem: r.Ecosystem,
			Name:      r.PackageName,
			Version:   r.Version,
			Entry:     advisory.Entry{Advisories: r.Advisories, CheckedAt: r.CheckedAt},
		}
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = encodePairCursor(last.PackageName, last.Version)
	}
	return page, nil
}

// boundLimit clamps a caller-supplied page size to [1, maxListLimit],
// defaulting to defaultListLimit when unset.
func boundLimit(limit int) int {
	if limit <= 0 {
		return defaultListLimit
	}
	if limit > maxListLimit {
		return maxListLimit
	}
	return limit
}

// encodePairCursor/decodePairCursor pack ListForTenant's (package_name,
// version) keyset cursor — same opaque-base64, "\x1f"-joined shape as
// internal/catalog/postgres's own encodePairCursor/decodePairCursor
// (duplicated, not shared: both are unexported to their own package, and
// this is the only place advisory/postgres needs one).
func encodePairCursor(a, b string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(a + "\x1f" + b))
}

func decodePairCursor(cursor string) (string, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", "", fmt.Errorf("invalid cursor")
	}
	a, b, ok := strings.Cut(string(raw), "\x1f")
	if !ok {
		return "", "", fmt.Errorf("invalid cursor")
	}
	return a, b, nil
}

var _ advisory.Store = (*Store)(nil)
