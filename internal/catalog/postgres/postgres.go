// Package postgres is the PostgreSQL implementation of catalog.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registry"
)

// defaultListLimit/maxListLimit bound List's page size — see ListFilter's
// doc comment on Limit.
const (
	defaultListLimit = 50
	maxListLimit     = 200
)

// Store implements catalog.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// RecordCache upserts storageKey's row: a first sighting inserts with
// download_count 1 and cached_at now(); a later re-population (the blob
// was evicted from storage and just re-fetched) refreshes the checksums/
// size/last_accessed_at and increments download_count, but leaves the
// original cached_at alone — that field means "first cached," not "last
// re-fetched."
func (s *Store) RecordCache(ctx context.Context, tenantID, projectID, storageKey string, art registry.Artifact, sizeBytes int64, sha256, sha1, sri string) error {
	row := &dbCachedArtifact{
		TenantID:   tenantID,
		ProjectID:  strPtr(projectID),
		StorageKey: storageKey,
		Ecosystem:  art.Ecosystem,
		Name:       art.Name,
		Version:    art.Version,
		Path:       art.Path,
		Platform:   strPtr(art.Platform),
		UpstreamID: strPtr(art.UpstreamID),
		SizeBytes:  sizeBytes,
		SHA256:     sha256,
		SHA1:       sha1,
		SRI:        sri,
	}

	// "c" is the model's bun alias (see dbCachedArtifact's bun.BaseModel
	// tag), not the literal table name — same reasoning as
	// usage/postgres.Store.RecordRequest's ON CONFLICT clause.
	_, err := s.db.NewInsert().
		Model(row).
		On("CONFLICT (storage_key) DO UPDATE").
		Set("size_bytes = EXCLUDED.size_bytes").
		Set("sha256 = EXCLUDED.sha256").
		Set("sha1 = EXCLUDED.sha1").
		Set("sri = EXCLUDED.sri").
		Set("platform = EXCLUDED.platform").
		Set("last_accessed_at = now()").
		Set("download_count = c.download_count + 1").
		Exec(ctx)
	return err
}

func (s *Store) RecordAccess(ctx context.Context, storageKey string) error {
	_, err := s.db.NewUpdate().
		Model((*dbCachedArtifact)(nil)).
		Set("last_accessed_at = now()").
		Set("download_count = download_count + 1").
		Where("storage_key = ?", storageKey).
		Exec(ctx)
	return err
}

// List keyset-paginates by (name, id) — id as the tiebreaker since name
// alone isn't unique (multiple versions/paths share a name). filter.Cursor,
// when set, is the opaque cursor a prior Page.NextCursor returned.
func (s *Store) List(ctx context.Context, tenantID string, filter catalog.ListFilter) (catalog.Page, error) {
	limit := boundLimit(filter.Limit)

	q := s.db.NewSelect().Model((*dbCachedArtifact)(nil)).Where("tenant_id = ?", tenantID)
	if filter.Ecosystem != "" {
		q = q.Where("ecosystem = ?", filter.Ecosystem)
	}
	if filter.Name != "" {
		q = q.Where("name ILIKE ?", "%"+filter.Name+"%")
	}
	if filter.Cursor != "" {
		name, id, err := decodeCursor(filter.Cursor)
		if err != nil {
			return catalog.Page{}, fmt.Errorf("catalog: %w", err)
		}
		q = q.Where("(name, id) > (?, ?)", name, id)
	}

	var rows []dbCachedArtifact
	// Fetch one extra row to learn whether there's a next page without a
	// separate COUNT query.
	if err := q.OrderExpr("name ASC, id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return catalog.Page{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := catalog.Page{Records: make([]catalog.Record, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = encodeCursor(last.Name, last.ID)
	}
	return page, nil
}

// ListPackages groups cached_artifacts by (ecosystem, name), one row per
// package regardless of how many versions it has cached — the browse
// page's search result, as opposed to List's per-version rows. filter's
// tenant_id/ecosystem/name/cursor WHERE clauses are applied before
// GROUP BY; that's equivalent to filtering the resulting groups since
// ecosystem/name never vary within a single group.
func (s *Store) ListPackages(ctx context.Context, tenantID string, filter catalog.ListFilter) (catalog.PackagePage, error) {
	limit := boundLimit(filter.Limit)

	q := s.db.NewSelect().
		Model((*dbCachedArtifact)(nil)).
		ColumnExpr("ecosystem").
		ColumnExpr("name").
		// DISTINCT, not count(*): a version cached under more than one
		// platform (Terraform's provider archives — see
		// registry.Artifact.Platform's doc) is still one version, not one
		// row per platform.
		ColumnExpr("count(DISTINCT version) AS version_count").
		ColumnExpr("max(last_accessed_at) AS last_accessed_at").
		ColumnExpr("sum(download_count) AS download_count").
		Where("tenant_id = ?", tenantID).
		GroupExpr("ecosystem, name")
	if filter.Ecosystem != "" {
		q = q.Where("ecosystem = ?", filter.Ecosystem)
	}
	if filter.Name != "" {
		q = q.Where("name ILIKE ?", "%"+filter.Name+"%")
	}
	if filter.Cursor != "" {
		name, ecosystem, err := decodePairCursor(filter.Cursor)
		if err != nil {
			return catalog.PackagePage{}, fmt.Errorf("catalog: %w", err)
		}
		q = q.Where("(name, ecosystem) > (?, ?)", name, ecosystem)
	}

	var rows []packageSummaryRow
	// Fetch one extra row to learn whether there's a next page without a
	// separate COUNT query — same trick List uses.
	if err := q.OrderExpr("name ASC, ecosystem ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return catalog.PackagePage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := catalog.PackagePage{Records: make([]catalog.PackageSummary, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = encodePairCursor(last.Name, last.Ecosystem)
	}
	return page, nil
}

// ListVersions keyset-paginates every cached version of one exact
// ecosystem+name pair, most-recently-cached first — a package can have
// thousands of cached versions, so the detail page's version selector
// needs the same cursor-paginated shape List/ListPackages use, not an
// assumption that every version fits on screen at once.
func (s *Store) ListVersions(ctx context.Context, tenantID, ecosystem, name string, filter catalog.ListFilter) (catalog.Page, error) {
	limit := boundLimit(filter.Limit)

	q := s.db.NewSelect().Model((*dbCachedArtifact)(nil)).
		Where("tenant_id = ?", tenantID).
		Where("ecosystem = ?", ecosystem).
		Where("name = ?", name)
	if filter.Cursor != "" {
		cachedAt, id, err := decodeVersionCursor(filter.Cursor)
		if err != nil {
			return catalog.Page{}, fmt.Errorf("catalog: %w", err)
		}
		q = q.Where("(cached_at, id) < (?, ?)", cachedAt, id)
	}

	var rows []dbCachedArtifact
	if err := q.OrderExpr("cached_at DESC, id DESC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return catalog.Page{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := catalog.Page{Records: make([]catalog.Record, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = encodeVersionCursor(last.CachedAt, last.ID)
	}
	return page, nil
}

func (s *Store) Get(ctx context.Context, tenantID, ecosystem, name, version, path string) (catalog.Record, error) {
	row := new(dbCachedArtifact)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("ecosystem = ?", ecosystem).
		Where("name = ?", name).
		Where("version = ?", version).
		Where("path = ?", path).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.Record{}, catalog.ErrNotFound
	}
	if err != nil {
		return catalog.Record{}, err
	}
	return row.toDomain(), nil
}

// boundLimit clamps a caller-supplied page size to
// [1, maxListLimit], defaulting to defaultListLimit when unset —
// shared by every List*/ListPackages implementation in this file.
func boundLimit(limit int) int {
	if limit <= 0 {
		return defaultListLimit
	}
	if limit > maxListLimit {
		return maxListLimit
	}
	return limit
}

// encodePairCursor/decodePairCursor pack ListPackages's keyset cursor —
// the (name, ecosystem) pair a GROUP BY row is uniquely identified by —
// same opaque-base64 shape as encodeCursor/decodeCursor below.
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

// encodeVersionCursor/decodeVersionCursor pack ListVersions's keyset
// cursor — the (cached_at, id) pair its DESC ordering resumes from.
func encodeVersionCursor(cachedAt time.Time, id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(cachedAt.Format(time.RFC3339Nano) + "\x1f" + strconv.FormatInt(id, 10)))
}

func decodeVersionCursor(cursor string) (time.Time, int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("invalid cursor")
	}
	tsStr, idStr, ok := strings.Cut(string(raw), "\x1f")
	if !ok {
		return time.Time{}, 0, fmt.Errorf("invalid cursor")
	}
	ts, err := time.Parse(time.RFC3339Nano, tsStr)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("invalid cursor")
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("invalid cursor")
	}
	return ts, id, nil
}

// encodeCursor/decodeCursor pack a keyset cursor's (name, id) pair into
// the opaque string contributing/api.md's pagination section calls for —
// callers must treat it as opaque, but it's plain base64 underneath, not
// anything requiring a stored side table.
func encodeCursor(name string, id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(name + "\x1f" + strconv.FormatInt(id, 10)))
}

func decodeCursor(cursor string) (string, int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", 0, fmt.Errorf("invalid cursor")
	}
	name, idStr, ok := strings.Cut(string(raw), "\x1f")
	if !ok {
		return "", 0, fmt.Errorf("invalid cursor")
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return "", 0, fmt.Errorf("invalid cursor")
	}
	return name, id, nil
}

var _ catalog.Store = (*Store)(nil)
