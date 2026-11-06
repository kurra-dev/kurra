// Package postgres is the PostgreSQL implementation of homebrewpackage.Store,
// against the homebrew_* tables (internal/db/migrations).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/homebrewpackage"
)

// chunk is how many rows one statement carries.
const chunk = 1000

// Store implements homebrewpackage.Store.
type Store struct{ db bun.IDB }

// New returns a Store on db.
func New(db bun.IDB) *Store { return &Store{db: db} }

var _ homebrewpackage.Store = (*Store)(nil)

type stored struct {
	Digest        string         `bun:"digest"`
	Repository    string         `bun:"repository"`
	Formula       string         `bun:"formula"`
	Version       string         `bun:"version"`
	License       sql.NullString `bun:"license"`
	VersionScheme sql.NullInt64  `bun:"version_scheme"`
}

func (s stored) identity() string { return s.Repository + " " + s.Formula + "@" + s.Version }

const insertBottles = `
INSERT INTO homebrew_bottles (digest, repository, formula, version, revision, rebuild, version_scheme, license, source)
SELECT v.digest, v.repository, v.formula, v.version, v.revision, v.rebuild, NULLIF(v.scheme, -1), NULLIF(v.license, ''), v.source
FROM unnest(?::text[], ?::text[], ?::text[], ?::text[], ?::int[], ?::int[], ?::int[], ?::text[], ?::text[])
	AS v(digest, repository, formula, version, revision, rebuild, scheme, license, source)
ON CONFLICT (digest) DO NOTHING
RETURNING digest`

const fillBottles = `
UPDATE homebrew_bottles b
SET license = COALESCE(b.license, NULLIF(v.license, '')),
	version_scheme = COALESCE(b.version_scheme, NULLIF(v.scheme, -1))
FROM unnest(?::text[], ?::text[], ?::int[]) AS v(digest, license, scheme)
WHERE b.digest = v.digest
	AND ((b.license IS NULL AND v.license <> '') OR (b.version_scheme IS NULL AND v.scheme <> -1))`

const insertTags = `
INSERT INTO homebrew_bottle_tags (digest, bottle_tag)
SELECT * FROM unnest(?::text[], ?::text[])
ON CONFLICT DO NOTHING`

const insertConflicts = `
INSERT INTO homebrew_bottle_conflicts (digest, existing, attempted)
SELECT * FROM unnest(?::text[], ?::text[], ?::text[])
ON CONFLICT DO NOTHING`

// PutBottles implements homebrewpackage.Store. A batch inserts the digests it
// does not find; one another writer inserted in the meantime is read back and
// judged like any other it found, so the first identity wins however the
// writes interleave.
func (s *Store) PutBottles(ctx context.Context, rows []homebrewpackage.BottleRow) (homebrewpackage.PutResult, error) {
	var res homebrewpackage.PutResult
	for start := 0; start < len(rows); start += chunk {
		batch, within := dedupe(rows[start:min(start+chunk, len(rows))])
		res.Conflicts = append(res.Conflicts, within...)
		have, err := s.lookup(ctx, digestsOf(batch))
		if err != nil {
			return res, err
		}
		var missing []homebrewpackage.BottleRow
		for _, r := range batch {
			if _, ok := have[r.Digest]; !ok {
				missing = append(missing, r)
			}
		}
		inserted, err := s.insert(ctx, missing)
		if err != nil {
			return res, err
		}
		res.Inserted += len(inserted)
		var raced []string
		for _, r := range missing {
			if !inserted[r.Digest] {
				raced = append(raced, r.Digest)
			}
		}
		if len(raced) > 0 {
			again, err := s.lookup(ctx, raced)
			if err != nil {
				return res, err
			}
			for d, row := range again {
				have[d] = row
			}
		}
		var fill, tagged []homebrewpackage.BottleRow
		for _, r := range batch {
			if inserted[r.Digest] {
				tagged = append(tagged, r)
				continue
			}
			prev := have[r.Digest]
			if prev.identity() != r.Identity() {
				res.Conflicts = append(res.Conflicts, homebrewpackage.Conflict{Digest: r.Digest, Existing: prev.identity(), Attempted: r.Identity()})
				continue
			}
			tagged = append(tagged, r)
			if (!prev.License.Valid && r.License != "") || (!prev.VersionScheme.Valid && r.VersionScheme != nil) {
				fill = append(fill, r)
			}
		}
		n, err := s.fill(ctx, fill)
		if err != nil {
			return res, err
		}
		res.Filled += n
		if err := s.tag(ctx, tagged); err != nil {
			return res, err
		}
	}
	if err := s.recordConflicts(ctx, res.Conflicts); err != nil {
		return res, err
	}
	return res, nil
}

// dedupe keeps the first row of each digest in batch, so one statement never
// writes a digest twice. A later row of the same digest with another identity
// is a conflict.
func dedupe(batch []homebrewpackage.BottleRow) ([]homebrewpackage.BottleRow, []homebrewpackage.Conflict) {
	first := make(map[string]homebrewpackage.BottleRow, len(batch))
	out := make([]homebrewpackage.BottleRow, 0, len(batch))
	var conflicts []homebrewpackage.Conflict
	for _, r := range batch {
		prev, ok := first[r.Digest]
		switch {
		case !ok:
			first[r.Digest] = r
			out = append(out, r)
		case prev.Identity() != r.Identity():
			conflicts = append(conflicts, homebrewpackage.Conflict{Digest: r.Digest, Existing: prev.Identity(), Attempted: r.Identity()})
		}
	}
	return out, conflicts
}

func digestsOf(rows []homebrewpackage.BottleRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Digest
	}
	return out
}

func (s *Store) lookup(ctx context.Context, digests []string) (map[string]stored, error) {
	out := make(map[string]stored, len(digests))
	if len(digests) == 0 {
		return out, nil
	}
	var rows []stored
	err := s.db.NewRaw(`SELECT digest, repository, formula, version, license, version_scheme
		FROM homebrew_bottles WHERE digest = ANY(?::text[])`, pgdialect.Array(digests)).Scan(ctx, &rows)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("homebrew: look up bottles: %w", err)
	}
	for _, r := range rows {
		out[r.Digest] = r
	}
	return out, nil
}

func (s *Store) insert(ctx context.Context, rows []homebrewpackage.BottleRow) (map[string]bool, error) {
	out := map[string]bool{}
	if len(rows) == 0 {
		return out, nil
	}
	n := len(rows)
	digest, repo, formula, version, license, source := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	revision, rebuild, scheme := make([]int, n), make([]int, n), make([]int, n)
	for i, r := range rows {
		digest[i], repo[i], formula[i], version[i], license[i], source[i] = r.Digest, r.Repository, r.Formula, r.Version, r.License, r.Source
		revision[i], rebuild[i], scheme[i] = r.Revision(), r.Rebuild, schemeOrUnknown(r.VersionScheme)
	}
	var got []string
	err := s.db.NewRaw(insertBottles,
		pgdialect.Array(digest), pgdialect.Array(repo), pgdialect.Array(formula), pgdialect.Array(version),
		pgdialect.Array(revision), pgdialect.Array(rebuild), pgdialect.Array(scheme), pgdialect.Array(license), pgdialect.Array(source),
	).Scan(ctx, &got)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("homebrew: insert bottles: %w", err)
	}
	for _, d := range got {
		out[d] = true
	}
	return out, nil
}

func schemeOrUnknown(s *int) int {
	if s == nil || *s < 0 {
		return -1
	}
	return *s
}

func (s *Store) fill(ctx context.Context, rows []homebrewpackage.BottleRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	digest, license, scheme := make([]string, len(rows)), make([]string, len(rows)), make([]int, len(rows))
	for i, r := range rows {
		digest[i], license[i], scheme[i] = r.Digest, r.License, schemeOrUnknown(r.VersionScheme)
	}
	res, err := s.db.NewRaw(fillBottles, pgdialect.Array(digest), pgdialect.Array(license), pgdialect.Array(scheme)).Exec(ctx)
	if err != nil {
		return 0, fmt.Errorf("homebrew: fill bottles: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *Store) tag(ctx context.Context, rows []homebrewpackage.BottleRow) error {
	var digest, tag []string
	for _, r := range rows {
		for _, t := range r.Tags {
			digest, tag = append(digest, r.Digest), append(tag, t)
		}
	}
	if len(digest) == 0 {
		return nil
	}
	if _, err := s.db.NewRaw(insertTags, pgdialect.Array(digest), pgdialect.Array(tag)).Exec(ctx); err != nil {
		return fmt.Errorf("homebrew: insert bottle tags: %w", err)
	}
	return nil
}

func (s *Store) recordConflicts(ctx context.Context, conflicts []homebrewpackage.Conflict) error {
	if len(conflicts) == 0 {
		return nil
	}
	digest, existing, attempted := make([]string, len(conflicts)), make([]string, len(conflicts)), make([]string, len(conflicts))
	for i, c := range conflicts {
		digest[i], existing[i], attempted[i] = c.Digest, c.Existing, c.Attempted
	}
	if _, err := s.db.NewRaw(insertConflicts, pgdialect.Array(digest), pgdialect.Array(existing), pgdialect.Array(attempted)).Exec(ctx); err != nil {
		return fmt.Errorf("homebrew: record conflicts: %w", err)
	}
	return nil
}

const upsertFormulae = `
INSERT INTO homebrew_formulae AS f (repository, formula, current_tag)
SELECT * FROM unnest(?::text[], ?::text[], ?::text[])
ON CONFLICT (repository) DO UPDATE SET
	formula = EXCLUDED.formula, current_tag = EXCLUDED.current_tag, updated_at = now()
WHERE f.formula IS DISTINCT FROM EXCLUDED.formula OR f.current_tag IS DISTINCT FROM EXCLUDED.current_tag`

// PutFormulae implements homebrewpackage.Store. Only rows that changed are
// written.
func (s *Store) PutFormulae(ctx context.Context, formulae []homebrewpackage.Formula) error {
	for start := 0; start < len(formulae); start += chunk {
		batch := formulae[start:min(start+chunk, len(formulae))]
		repo, name, tag := make([]string, len(batch)), make([]string, len(batch)), make([]string, len(batch))
		for i, f := range batch {
			repo[i], name[i], tag[i] = f.Repository(), f.Name, f.Tag()
		}
		if _, err := s.db.NewRaw(upsertFormulae, pgdialect.Array(repo), pgdialect.Array(name), pgdialect.Array(tag)).Exec(ctx); err != nil {
			return fmt.Errorf("homebrew: upsert formulae: %w", err)
		}
	}
	return nil
}

type generationRow struct {
	ContentDigest string       `bun:"content_digest"`
	ETag          string       `bun:"etag"`
	LastModified  bun.NullTime `bun:"last_modified"`
	VerifiedAt    time.Time    `bun:"verified_at"`
}

// Generation implements homebrewpackage.Store.
func (s *Store) Generation(ctx context.Context, file string) (homebrewpackage.Generation, bool, error) {
	var row generationRow
	err := s.db.NewRaw(`SELECT content_digest, etag, last_modified, verified_at FROM homebrew_metadata_generation WHERE file = ?`, file).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return homebrewpackage.Generation{}, false, nil
	}
	if err != nil {
		return homebrewpackage.Generation{}, false, fmt.Errorf("homebrew: read generation: %w", err)
	}
	return homebrewpackage.Generation{
		ContentDigest: row.ContentDigest, ETag: row.ETag, LastModified: row.LastModified.Time, VerifiedAt: row.VerifiedAt,
	}, true, nil
}

// PublishGeneration implements homebrewpackage.Store.
func (s *Store) PublishGeneration(ctx context.Context, file string, g homebrewpackage.Generation) error {
	var lastModified any
	if !g.LastModified.IsZero() {
		lastModified = g.LastModified
	}
	_, err := s.db.NewRaw(`INSERT INTO homebrew_metadata_generation (file, content_digest, etag, last_modified, verified_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (file) DO UPDATE SET content_digest = EXCLUDED.content_digest, etag = EXCLUDED.etag,
			last_modified = EXCLUDED.last_modified, verified_at = EXCLUDED.verified_at`,
		file, g.ContentDigest, g.ETag, lastModified, g.VerifiedAt).Exec(ctx)
	if err != nil {
		return fmt.Errorf("homebrew: publish generation: %w", err)
	}
	return nil
}

// NoteMetadataRequest implements homebrewpackage.MetadataRequests. Only a
// later time moves requested_at.
func (s *Store) NoteMetadataRequest(ctx context.Context, file string, at time.Time) error {
	_, err := s.db.NewRaw(`INSERT INTO homebrew_metadata_requests (file, requested_at) VALUES (?, ?)
		ON CONFLICT (file) DO UPDATE SET requested_at = GREATEST(homebrew_metadata_requests.requested_at, EXCLUDED.requested_at)`,
		file, at.UTC()).Exec(ctx)
	if err != nil {
		return fmt.Errorf("homebrew: note metadata request: %w", err)
	}
	return nil
}

// RequestedMetadata implements homebrewpackage.MetadataRequests.
func (s *Store) RequestedMetadata(ctx context.Context, since time.Time, limit int) ([]string, error) {
	var files []string
	err := s.db.NewRaw(`SELECT file FROM homebrew_metadata_requests WHERE requested_at >= ?
		ORDER BY requested_at DESC, file LIMIT ?`, since.UTC(), limit).Scan(ctx, &files)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("homebrew: requested metadata: %w", err)
	}
	return files, nil
}

type bottleRead struct {
	Repository    string         `bun:"repository"`
	Formula       string         `bun:"formula"`
	Version       string         `bun:"version"`
	Rebuild       int            `bun:"rebuild"`
	VersionScheme sql.NullInt64  `bun:"version_scheme"`
	License       sql.NullString `bun:"license"`
	Source        string         `bun:"source"`
	Conflicted    bool           `bun:"conflicted"`
	Tags          []string       `bun:"tags,array"`
}

// Bottle implements homebrewpackage.Lookup.
func (s *Store) Bottle(ctx context.Context, digest string) (homebrewpackage.BottleRow, bool, error) {
	var r bottleRead
	err := s.db.NewRaw(`SELECT b.repository, b.formula, b.version, b.rebuild, b.version_scheme, b.license, b.source,
			EXISTS (SELECT 1 FROM homebrew_bottle_conflicts c WHERE c.digest = b.digest) AS conflicted,
			ARRAY(SELECT t.bottle_tag FROM homebrew_bottle_tags t WHERE t.digest = b.digest ORDER BY t.bottle_tag) AS tags
		FROM homebrew_bottles b WHERE b.digest = ?`, digest).Scan(ctx, &r)
	if errors.Is(err, sql.ErrNoRows) {
		return homebrewpackage.BottleRow{}, false, nil
	}
	if err != nil {
		return homebrewpackage.BottleRow{}, false, fmt.Errorf("homebrew: read bottle: %w", err)
	}
	if r.Conflicted {
		return homebrewpackage.BottleRow{}, false, homebrewpackage.ErrConflicted
	}
	row := homebrewpackage.BottleRow{
		Digest: digest, Repository: r.Repository, Formula: r.Formula, Version: r.Version, Rebuild: r.Rebuild,
		License: r.License.String, Source: r.Source, Tags: r.Tags,
	}
	if r.VersionScheme.Valid {
		v := int(r.VersionScheme.Int64)
		row.VersionScheme = &v
	}
	return row, true, nil
}

// BottleTags implements homebrewpackage.Lookup.
func (s *Store) BottleTags(ctx context.Context) ([]string, error) {
	var tags []string
	if err := s.db.NewRaw(`SELECT DISTINCT bottle_tag FROM homebrew_bottle_tags ORDER BY bottle_tag`).Scan(ctx, &tags); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("homebrew: list bottle tags: %w", err)
	}
	return tags, nil
}

// License implements homebrewpackage.Lookup. A conflicted digest's row names
// nothing.
func (s *Store) License(ctx context.Context, formula, version string) (string, bool, error) {
	var licenses []string
	err := s.db.NewRaw(`SELECT b.license FROM homebrew_bottles AS b
		WHERE b.formula = ? AND b.version = ? AND b.license IS NOT NULL AND b.license <> ''
		  AND NOT EXISTS (SELECT 1 FROM homebrew_bottle_conflicts AS c WHERE c.digest = b.digest)
		ORDER BY b.source = 'signed_metadata' DESC LIMIT 1`, formula, version).Scan(ctx, &licenses)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", false, fmt.Errorf("homebrew: license of %s %s: %w", formula, version, err)
	}
	if len(licenses) == 0 {
		return "", false, nil
	}
	return licenses[0], true, nil
}

// Formula implements homebrewpackage.Lookup.
func (s *Store) Formula(ctx context.Context, repository string) (string, string, bool, error) {
	var row struct {
		Formula    string `bun:"formula"`
		CurrentTag string `bun:"current_tag"`
	}
	err := s.db.NewRaw(`SELECT formula, current_tag FROM homebrew_formulae WHERE repository = ?`, repository).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("homebrew: read formula: %w", err)
	}
	return row.Formula, row.CurrentTag, true, nil
}

type storedIndexRow struct {
	Digest     string    `bun:"digest"`
	Body       []byte    `bun:"body"`
	ETag       string    `bun:"etag"`
	FetchedAt  time.Time `bun:"fetched_at"`
	VerifiedAt time.Time `bun:"verified_at"`
}

// StoredIndex implements homebrewpackage.Indexes.
func (s *Store) StoredIndex(ctx context.Context, registryID, repository, tag string) (homebrewpackage.StoredIndex, bool, error) {
	var r storedIndexRow
	err := s.db.NewRaw(`SELECT t.digest, b.body, t.etag, t.fetched_at, t.verified_at
		FROM homebrew_index_tags t JOIN homebrew_index_bodies b ON b.digest = t.digest
		WHERE t.registry_id = ? AND t.repository = ? AND t.tag = ?`, registryID, repository, tag).Scan(ctx, &r)
	if errors.Is(err, sql.ErrNoRows) {
		return homebrewpackage.StoredIndex{}, false, nil
	}
	if err != nil {
		return homebrewpackage.StoredIndex{}, false, fmt.Errorf("homebrew: read stored index: %w", err)
	}
	return homebrewpackage.StoredIndex{Digest: r.Digest, Body: r.Body, ETag: r.ETag, FetchedAt: r.FetchedAt, VerifiedAt: r.VerifiedAt}, true, nil
}

// PutIndex implements homebrewpackage.Indexes. The body and the tag are
// written in one transaction. The body's upsert updates created_at rather
// than doing nothing, so its row lock makes a concurrent sweep wait and then
// see the body is named again.
func (s *Store) PutIndex(ctx context.Context, tenantID, registryID, repository, tag string, ix homebrewpackage.StoredIndex) error {
	return runInTx(ctx, s.db, func(ctx context.Context, tx bun.IDB) error {
		if _, err := tx.NewRaw(`INSERT INTO homebrew_index_bodies (digest, body) VALUES (?, ?)
			ON CONFLICT (digest) DO UPDATE SET created_at = now()`, ix.Digest, ix.Body).Exec(ctx); err != nil {
			return fmt.Errorf("homebrew: store index body: %w", err)
		}
		if _, err := tx.NewRaw(`INSERT INTO homebrew_index_tags AS t
				(tenant_id, registry_id, repository, tag, digest, etag, fetched_at, verified_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (registry_id, repository, tag) DO UPDATE SET
				digest = EXCLUDED.digest, etag = EXCLUDED.etag, fetched_at = EXCLUDED.fetched_at,
				verified_at = GREATEST(t.verified_at, EXCLUDED.verified_at)
			WHERE t.fetched_at <= EXCLUDED.fetched_at`,
			tenantID, registryID, repository, tag, ix.Digest, ix.ETag, ix.FetchedAt, ix.VerifiedAt).Exec(ctx); err != nil {
			return fmt.Errorf("homebrew: store index tag: %w", err)
		}
		return nil
	})
}

// VerifyIndex implements homebrewpackage.Indexes. It only moves verified_at
// forward, and only while the tag still names digest.
func (s *Store) VerifyIndex(ctx context.Context, registryID, repository, tag, digest string, at time.Time) error {
	if _, err := s.db.NewRaw(`UPDATE homebrew_index_tags SET verified_at = ?
		WHERE registry_id = ? AND repository = ? AND tag = ? AND digest = ? AND verified_at < ?`,
		at, registryID, repository, tag, digest, at).Exec(ctx); err != nil {
		return fmt.Errorf("homebrew: verify index: %w", err)
	}
	return nil
}

// ForgetRegistry deletes the indexes registryID was served, for a purged
// registry. The bodies and the digest map are deployment-wide and stay; the
// sweep removes bodies no registry names any more.
func (s *Store) ForgetRegistry(ctx context.Context, registryID string) error {
	if _, err := s.db.NewRaw(`DELETE FROM homebrew_index_tags WHERE registry_id = ?`, registryID).Exec(ctx); err != nil {
		return fmt.Errorf("homebrew: forget registry: %w", err)
	}
	return nil
}

// runInTx runs fn in a transaction on db, or in the one db already is.
func runInTx(ctx context.Context, db bun.IDB, fn func(ctx context.Context, tx bun.IDB) error) error {
	return db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error { return fn(ctx, tx) })
}

// InUse implements homebrewpackage.Store.
func (s *Store) InUse(ctx context.Context) (bool, error) {
	var in bool
	if err := s.db.NewRaw(`SELECT EXISTS (SELECT 1 FROM registries WHERE ecosystem = 'homebrew' AND deleted_at IS NULL)`).Scan(ctx, &in); err != nil {
		return false, fmt.Errorf("homebrew: look for registries: %w", err)
	}
	return in, nil
}

// ConflictCount implements homebrewpackage.Store.
func (s *Store) ConflictCount(ctx context.Context) (int64, error) {
	var n int64
	if err := s.db.NewRaw(`SELECT count(*) FROM homebrew_bottle_conflicts`).Scan(ctx, &n); err != nil {
		return 0, fmt.Errorf("homebrew: count conflicts: %w", err)
	}
	return n, nil
}

// SweepIndexBodies implements homebrewpackage.Store. A body stored after
// cutoff is kept even if nothing names it yet: its tag row may be on its way.
func (s *Store) SweepIndexBodies(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.NewRaw(`DELETE FROM homebrew_index_bodies b
		WHERE b.created_at < ? AND NOT EXISTS (SELECT 1 FROM homebrew_index_tags t WHERE t.digest = b.digest)`, cutoff).Exec(ctx)
	if err != nil {
		return 0, fmt.Errorf("homebrew: sweep index bodies: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}
