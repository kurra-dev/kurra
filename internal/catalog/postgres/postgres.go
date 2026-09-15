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
	"github.com/uptrace/bun/dialect/pgdialect"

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
func (s *Store) RecordCache(ctx context.Context, tenantID, storageKey string, art registry.Artifact, sizeBytes int64, sha256, sha1, sri string) error {
	row := &dbCachedArtifact{
		TenantID:   tenantID,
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
	q = applyListFilter(q, tenantID, filter)
	q = applyRowSizeFilter(q, filter)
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
// ecosystem/name never vary within a single group. Size/download bounds
// are the exception — see applyPackageSizeHaving's doc for why those run
// as a post-GROUP-BY HAVING instead.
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
	q = applyListFilter(q, tenantID, filter)
	q = applyPackageSizeHaving(q, filter)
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
	// filter.Ecosystem/Name are ignored here — ecosystem/name above are
	// this call's exact-match required params — but every other qualifier
	// (platform, size/download/date ranges, ...) still narrows which of
	// this one package's versions come back, same as List/ListPackages.
	q = applyListFilter(q, tenantID, catalog.ListFilter{
		Version: filter.Version, NotVersion: filter.NotVersion,
		Platform: filter.Platform, NotPlatform: filter.NotPlatform,
		Path: filter.Path, NotPath: filter.NotPath,
		Upstream: filter.Upstream, NotUpstream: filter.NotUpstream,
		SHA256: filter.SHA256, SHA1: filter.SHA1, SHA: filter.SHA,
		MinSizeBytes: filter.MinSizeBytes, MaxSizeBytes: filter.MaxSizeBytes,
		MinDownloadCount: filter.MinDownloadCount, MaxDownloadCount: filter.MaxDownloadCount,
		CachedAfter: filter.CachedAfter, CachedBefore: filter.CachedBefore,
		AccessedAfter: filter.AccessedAfter, AccessedBefore: filter.AccessedBefore,
	})
	q = applyRowSizeFilter(q, filter)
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

// ListDistinctVersions keyset-paginates the distinct (name, version)
// pairs cached under ecosystem across every tenant — no tenant_id filter,
// by design (see catalog.Store's doc on why). The WHERE/ORDER BY run
// before DISTINCT collapses duplicate tenants' rows, so the keyset
// predicate below still walks the result in the same (name, version)
// order DISTINCT itself produces.
func (s *Store) ListDistinctVersions(ctx context.Context, ecosystem string, filter catalog.DistinctVersionFilter) (catalog.DistinctVersionPage, error) {
	limit := boundLimit(filter.Limit)

	q := s.db.NewSelect().
		Model((*dbCachedArtifact)(nil)).
		ColumnExpr("DISTINCT name, version").
		Where("ecosystem = ?", ecosystem)
	if filter.Cursor != "" {
		name, version, err := decodePairCursor(filter.Cursor)
		if err != nil {
			return catalog.DistinctVersionPage{}, fmt.Errorf("catalog: %w", err)
		}
		q = q.Where("(name, version) > (?, ?)", name, version)
	}

	var rows []distinctVersionRow
	// Fetch one extra row to learn whether there's a next page without a
	// separate COUNT query — same trick List/ListPackages use.
	if err := q.OrderExpr("name ASC, version ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return catalog.DistinctVersionPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := catalog.DistinctVersionPage{Versions: make([]catalog.DistinctVersion, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Versions[i] = catalog.DistinctVersion{Name: r.Name, Version: r.Version}
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = encodePairCursor(last.Name, last.Version)
	}
	return page, nil
}

// ListTenantsForVersion keyset-paginates the distinct tenant IDs that
// currently have exactly (ecosystem, name, version) cached — the mirror
// image of ListDistinctVersions: that method fans an ecosystem out to
// every distinct package/version cached anywhere, this one narrows one
// exact package/version down to the tenants actually caching it, for a
// targeted advisory-quarantine re-evaluation instead of a system-wide
// sweep.
func (s *Store) ListTenantsForVersion(ctx context.Context, ecosystem, name, version string, filter catalog.DistinctVersionFilter) (catalog.TenantsForVersionPage, error) {
	limit := boundLimit(filter.Limit)

	q := s.db.NewSelect().
		Model((*dbCachedArtifact)(nil)).
		ColumnExpr("DISTINCT tenant_id").
		Where("ecosystem = ?", ecosystem).
		Where("name = ?", name).
		Where("version = ?", version)
	if filter.Cursor != "" {
		tenantID, err := decodeSingleCursor(filter.Cursor)
		if err != nil {
			return catalog.TenantsForVersionPage{}, fmt.Errorf("catalog: %w", err)
		}
		q = q.Where("tenant_id > ?", tenantID)
	}

	var rows []tenantForVersionRow
	// Fetch one extra row to learn whether there's a next page without a
	// separate COUNT query — same trick List/ListPackages/ListDistinctVersions
	// use.
	if err := q.OrderExpr("tenant_id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return catalog.TenantsForVersionPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := catalog.TenantsForVersionPage{TenantIDs: make([]string, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.TenantIDs[i] = r.TenantID
	}
	if hasMore {
		page.NextCursor = encodeSingleCursor(rows[len(rows)-1].TenantID)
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

// applyListFilter ANDs every set field of filter onto q except
// size/download bounds — shared by List, ListPackages, and ListVersions so
// the package-browser search qualifiers (web/src/lib/search-query.ts)
// behave identically whichever one the caller is browsing. tenantID scopes
// the Upstream/NotUpstream subquery to the same tenant q is already scoped
// to. Size/download bounds are deliberately not here — applyRowSizeFilter
// (row-level) and applyPackageSizeHaving (group-level, ListPackages only)
// split that off; see the latter's doc for why.
func applyListFilter(q *bun.SelectQuery, tenantID string, filter catalog.ListFilter) *bun.SelectQuery {
	q = applyTextFilter(q, "ecosystem", filter.Ecosystem, filter.NotEcosystem, false)
	q = applyTextFilter(q, "name", filter.Name, filter.NotName, true)
	q = applyTextFilter(q, "version", filter.Version, filter.NotVersion, true)
	q = applyTextFilter(q, "platform", filter.Platform, filter.NotPlatform, false)
	q = applyTextFilter(q, "path", filter.Path, filter.NotPath, true)

	if filter.SHA256 != "" {
		q = q.Where("sha256 = ?", filter.SHA256)
	}
	if filter.SHA1 != "" {
		q = q.Where("sha1 = ?", filter.SHA1)
	}
	if filter.SHA != "" {
		q = q.Where("(sha256 = ? OR sha1 = ? OR sri = ?)", filter.SHA, filter.SHA, filter.SHA)
	}

	if filter.CachedAfter != nil {
		q = q.Where("cached_at >= ?", *filter.CachedAfter)
	}
	if filter.CachedBefore != nil {
		q = q.Where("cached_at <= ?", *filter.CachedBefore)
	}
	if filter.AccessedAfter != nil {
		q = q.Where("last_accessed_at >= ?", *filter.AccessedAfter)
	}
	if filter.AccessedBefore != nil {
		q = q.Where("last_accessed_at <= ?", *filter.AccessedBefore)
	}

	if filter.Upstream != "" {
		q = q.Where("upstream_id IN (SELECT id FROM oci_upstreams WHERE tenant_id = ? AND name ILIKE ANY (?))",
			tenantID, pgdialect.Array(likePatterns(filter.Upstream)))
	}
	if filter.NotUpstream != "" {
		q = q.Where("upstream_id NOT IN (SELECT id FROM oci_upstreams WHERE tenant_id = ? AND name ILIKE ANY (?))",
			tenantID, pgdialect.Array(likePatterns(filter.NotUpstream)))
	}
	return q
}

// applyRowSizeFilter ANDs Min/MaxSizeBytes and Min/MaxDownloadCount onto q
// as plain row-level WHERE clauses — correct for List/ListVersions, which
// return one row per cached artifact. ListPackages must NOT use this: see
// applyPackageSizeHaving.
func applyRowSizeFilter(q *bun.SelectQuery, filter catalog.ListFilter) *bun.SelectQuery {
	if filter.MinSizeBytes != nil {
		q = q.Where("size_bytes >= ?", *filter.MinSizeBytes)
	}
	if filter.MaxSizeBytes != nil {
		q = q.Where("size_bytes <= ?", *filter.MaxSizeBytes)
	}
	if filter.MinDownloadCount != nil {
		q = q.Where("download_count >= ?", *filter.MinDownloadCount)
	}
	if filter.MaxDownloadCount != nil {
		q = q.Where("download_count <= ?", *filter.MaxDownloadCount)
	}
	return q
}

// applyPackageSizeHaving ANDs Min/MaxSizeBytes and Min/MaxDownloadCount
// onto a ListPackages GROUP BY query as HAVING clauses over the same
// aggregates PackageSummary reports — max(size_bytes) as the package's
// characteristic size (its real, largest cached artifact — e.g. a
// Terraform provider's platform archive, not the tiny SHA256SUMS/.sig
// rows cached alongside it) and sum(download_count), matching
// PackageSummary.DownloadCount exactly.
//
// This must NOT be a row-level WHERE applied before GROUP BY the way
// every other filter in applyListFilter is: a package survives a
// pre-GROUP-BY WHERE if ANY of its rows satisfies the bound, so
// "size:<6mb" would keep a 10MB provider archive alive as long as its
// checksum sidecar files (a few hundred bytes) are under 6MB too — which
// they always are, making the filter a no-op for exactly the
// multi-row-per-package ecosystems (Terraform, OCI) where a size bound is
// most useful. HAVING against the post-GROUP-BY aggregate is what
// actually answers "is this package's real artifact under 6MB".
func applyPackageSizeHaving(q *bun.SelectQuery, filter catalog.ListFilter) *bun.SelectQuery {
	if filter.MinSizeBytes != nil {
		q = q.Having("max(size_bytes) >= ?", *filter.MinSizeBytes)
	}
	if filter.MaxSizeBytes != nil {
		q = q.Having("max(size_bytes) <= ?", *filter.MaxSizeBytes)
	}
	if filter.MinDownloadCount != nil {
		q = q.Having("sum(download_count) >= ?", *filter.MinDownloadCount)
	}
	if filter.MaxDownloadCount != nil {
		q = q.Having("sum(download_count) <= ?", *filter.MaxDownloadCount)
	}
	return q
}

// applyTextFilter ANDs one column's include/exclude qualifier onto q.
// include/exclude are catalog.ListFilter's comma-separated value lists —
// include values OR together (the field's repeated-qualifier syntax),
// exclude values AND-NOT together (its "-key:value" syntax). substring
// selects ILIKE-wrapped-in-"%" matching (name/version/path-style free-form
// fields) vs. exact matching (ecosystem/platform-style enum fields).
func applyTextFilter(q *bun.SelectQuery, column, include, exclude string, substring bool) *bun.SelectQuery {
	op := "="
	if substring {
		op = "ILIKE"
	}
	value := func(v string) string {
		if substring {
			return "%" + v + "%"
		}
		return v
	}

	if includeValues := splitCSV(include); len(includeValues) > 0 {
		q = q.WhereGroup(" AND ", func(qq *bun.SelectQuery) *bun.SelectQuery {
			for i, v := range includeValues {
				cond := column + " " + op + " ?"
				if i == 0 {
					qq = qq.Where(cond, value(v))
				} else {
					qq = qq.WhereOr(cond, value(v))
				}
			}
			return qq
		})
	}
	for _, v := range splitCSV(exclude) {
		q = q.Where("NOT ("+column+" "+op+" ?)", value(v))
	}
	return q
}

// splitCSV splits a comma-separated ListFilter value list, dropping empty
// entries (a trailing/leading/doubled comma shouldn't produce a
// spuriously-matching-everything "" pattern).
func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// likePatterns wraps every value in a ListFilter comma-list with "%" for
// an ILIKE ANY(...) match — used by the Upstream/NotUpstream subqueries,
// which (unlike applyTextFilter's single-column OR) match against a
// subquery's own column rather than q's.
func likePatterns(csv string) []string {
	values := splitCSV(csv)
	patterns := make([]string, len(values))
	for i, v := range values {
		patterns[i] = "%" + v + "%"
	}
	return patterns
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

// encodePairCursor/decodePairCursor pack a two-string keyset cursor —
// ListPackages's (name, ecosystem) GROUP BY row and ListDistinctVersions's
// (name, version) DISTINCT row are both uniquely identified by a pair —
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

// encodeSingleCursor/decodeSingleCursor pack a one-string keyset cursor —
// ListTenantsForVersion's DISTINCT tenant_id row is uniquely identified by
// that single column alone (ecosystem/name/version are already pinned to
// one exact value by the call, not part of the keyset), unlike
// encodePairCursor's two-column rows. Same opaque-base64 shape otherwise.
func encodeSingleCursor(a string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(a))
}

func decodeSingleCursor(cursor string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", fmt.Errorf("invalid cursor")
	}
	return string(raw), nil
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
