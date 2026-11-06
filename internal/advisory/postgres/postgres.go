// Package postgres is the PostgreSQL implementation of advisory.Store,
// built on bun (github.com/uptrace/bun), against the advisory_cache
// table (internal/db/migrations).
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/advisory"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/pagination"
)

// dbAdvisoryCache is the advisory_cache row model.
type dbAdvisoryCache struct {
	bun.BaseModel `bun:"table:advisory_cache,alias:a"`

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

func (s *Store) Delete(ctx context.Context, ecosystem, name string, versions []string) error {
	if len(versions) == 0 {
		return nil
	}
	_, err := s.db.NewDelete().
		Model((*dbAdvisoryCache)(nil)).
		Where("ecosystem = ?", ecosystem).
		Where("package_name = ?", name).
		Where("version IN (?)", bun.List(versions)).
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
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.tenantQuery(tenantID, filter)
	if filter.Cursor != "" {
		fields, err := pagination.Decode(filter.Cursor, 2)
		if err != nil {
			return advisory.TenantAdvisoryPage{}, fmt.Errorf("advisory: %w", err)
		}
		q = q.Where("(a.package_name, a.version) > (?, ?)", fields[0], fields[1])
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
		page.NextCursor = pagination.Encode(last.PackageName, last.Version)
	}
	if filter.WithTotal {
		n, err := s.tenantQuery(tenantID, filter).Count(ctx)
		if err != nil {
			return advisory.TenantAdvisoryPage{}, err
		}
		page.Total = &n
	}
	return page, nil
}

// tenantQuery is the tenant-scoped, ecosystem/severity-filtered base
// select shared by the page read and the total count (no cursor, order
// or limit).
func (s *Store) tenantQuery(tenantID string, filter advisory.TenantAdvisoryFilter) *bun.SelectQuery {
	q := s.db.NewSelect().
		Model((*dbAdvisoryCache)(nil)).
		Where("jsonb_array_length(a.advisories) > 0").
		// c.version = a.version matches npm rows the catalog recorded with
		// their version filled in from the tarball path. c.path LIKE
		// '%-<version>.tgz' still matches a row recorded without one (see
		// fileversion.NPM's doc) — safe combined with
		// the exact name match just above (a same-named package's *other*
		// version can share a version-string suffix, e.g. "1.0" inside
		// "21.0", but not the "-1.0.tgz" tail with the hyphen included).
		Where(`EXISTS (
			SELECT 1 FROM cached_artifacts c
			WHERE c.tenant_id = ? AND c.ecosystem = a.ecosystem AND c.name = a.package_name
			AND (c.version = a.version OR c.path LIKE '%-' || a.version || '.tgz')
			AND `+catalogpg.LiveRegistryRow+`
		)`, tenantID, tenantID)

	switch {
	case len(filter.Ecosystems) > 0:
		q = q.Where("a.ecosystem IN (?)", bun.List(filter.Ecosystems))
	case filter.Ecosystem != "":
		q = q.Where("a.ecosystem = ?", filter.Ecosystem)
	}
	if filter.MinSeverity != "" {
		severities := advisory.SeveritiesAtLeast(filter.MinSeverity)
		q = q.Where(`EXISTS (
			SELECT 1 FROM jsonb_array_elements(a.advisories) elem WHERE elem->>'severity' = ANY(?)
		)`, pgdialect.Array(severities))
	}
	return q
}

var _ advisory.Store = (*Store)(nil)
