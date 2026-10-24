// Package postgres is the PostgreSQL implementation of kev.Store, built on bun
// against kev_entries and kev_sync_state (internal/db/migrations).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/kev"
)

const (
	// applyBatch is how many entries one upsert statement carries: 9 columns,
	// so at most 18,000 values, formatted client-side by the driver, which makes
	// statement size and not a bind-parameter count the limit.
	applyBatch = 2000
	// lookupChunk keeps a lookup statement small for the same reason.
	lookupChunk = 1000
	// loggedIDs caps the ids an ApplyResult carries for the log.
	loggedIDs = 20
	// removalFloor and removalShare cap how many stored entries one run may
	// delete: the larger of removalFloor and 1/removalShare of the stored set.
	removalFloor = 25
	removalShare = 20
)

// dbEntry is the kev_entries row model. The alias differs from the table name,
// so bun emits INSERT INTO "kev_entries" AS "s" and the conflict clause must
// qualify with s. due_date is a bun.NullTime, not a *time.Time: bun writes
// DEFAULT for a nil pointer and adds RETURNING, which rewrites the batch slice
// it was given. It is not a sql.NullTime either, which cannot scan the date
// the driver returns as a string. A zero time is NULL.
type dbEntry struct {
	bun.BaseModel `bun:"table:kev_entries,alias:s"`

	CVEID             string       `bun:"cve_id,pk"`
	VendorProject     string       `bun:"vendor_project,notnull"`
	Product           string       `bun:"product,notnull"`
	VulnerabilityName string       `bun:"vulnerability_name,notnull"`
	RequiredAction    string       `bun:"required_action,notnull"`
	DateAdded         time.Time    `bun:"date_added,notnull,type:date"`
	DueDate           bun.NullTime `bun:"due_date,type:date"`
	KnownRansomware   bool         `bun:"known_ransomware,notnull"`
	ReferenceURLs     []string     `bun:"reference_urls,array,notnull"`
}

func (r *dbEntry) toDomain() kev.Entry {
	e := kev.Entry{
		CVE:               r.CVEID,
		VendorProject:     r.VendorProject,
		Product:           r.Product,
		VulnerabilityName: r.VulnerabilityName,
		RequiredAction:    r.RequiredAction,
		DateAdded:         r.DateAdded.UTC(),
		KnownRansomware:   r.KnownRansomware,
		ReferenceURLs:     r.ReferenceURLs,
	}
	if e.ReferenceURLs == nil {
		e.ReferenceURLs = []string{}
	}
	if !r.DueDate.IsZero() {
		d := r.DueDate.UTC()
		e.DueDate = &d
	}
	return e
}

func fromDomain(e kev.Entry) dbEntry {
	r := dbEntry{
		CVEID:             e.CVE,
		VendorProject:     e.VendorProject,
		Product:           e.Product,
		VulnerabilityName: e.VulnerabilityName,
		RequiredAction:    e.RequiredAction,
		DateAdded:         e.DateAdded,
		KnownRansomware:   e.KnownRansomware,
		// A nil slice would write NULL into a NOT NULL column.
		ReferenceURLs: append([]string{}, e.ReferenceURLs...),
	}
	if e.DueDate != nil {
		r.DueDate = bun.NullTime{Time: *e.DueDate}
	}
	return r
}

// dbState is the single kev_sync_state row.
type dbState struct {
	bun.BaseModel `bun:"table:kev_sync_state,alias:st"`

	ID            bool       `bun:"id,pk"`
	DateReleased  *time.Time `bun:"date_released"`
	RowCount      int        `bun:"row_count,notnull"`
	LastSuccessAt *time.Time `bun:"last_success_at"`
	LastAttemptAt *time.Time `bun:"last_attempt_at"`
	LastError     string     `bun:"last_error,notnull"`
}

func (r *dbState) toDomain() kev.State {
	s := kev.State{RowCount: r.RowCount, LastError: r.LastError}
	if r.DateReleased != nil {
		s.DateReleased = r.DateReleased.UTC()
	}
	if r.LastSuccessAt != nil {
		s.LastSuccessAt = r.LastSuccessAt.UTC()
	}
	if r.LastAttemptAt != nil {
		s.LastAttemptAt = r.LastAttemptAt.UTC()
	}
	return s
}

// Store is the bun-backed kev.Store.
type Store struct {
	db *bun.DB
}

var _ kev.Store = (*Store)(nil)

// New returns a Store on database.
func New(database *bun.DB) *Store { return &Store{db: database} }

// changed is the row-change test shared by the upsert: an entry identical to
// the stored one writes nothing.
const changed = `(s.vendor_project, s.product, s.vulnerability_name, s.required_action, s.date_added, s.due_date, s.known_ransomware, s.reference_urls)
 IS DISTINCT FROM
 (EXCLUDED.vendor_project, EXCLUDED.product, EXCLUDED.vulnerability_name, EXCLUDED.required_action, EXCLUDED.date_added, EXCLUDED.due_date, EXCLUDED.known_ransomware, EXCLUDED.reference_urls)`

func upsertQuery(db bun.IDB, batch *[]dbEntry) *bun.InsertQuery {
	return db.NewInsert().Model(batch).
		On("CONFLICT (cve_id) DO UPDATE").
		Set("vendor_project = EXCLUDED.vendor_project").
		Set("product = EXCLUDED.product").
		Set("vulnerability_name = EXCLUDED.vulnerability_name").
		Set("required_action = EXCLUDED.required_action").
		Set("date_added = EXCLUDED.date_added").
		Set("due_date = EXCLUDED.due_date").
		Set("known_ransomware = EXCLUDED.known_ransomware").
		Set("reference_urls = EXCLUDED.reference_urls").
		Where(changed)
}

// Apply writes feed in one transaction:
//
//  1. make sure the state row exists, then lock it, which serialises runs;
//  2. a catalogue older than the applied one is a no-op that records a success;
//  3. read the stored ids and work out what is new and what the feed no longer
//     lists;
//  4. unless an entry was skipped, refuse to delete more than a correction
//     plausibly does;
//  5. upsert the entries in batches;
//  6. unless an entry was skipped, delete the ids the feed no longer lists;
//  7. record the release and the row count.
func (s *Store) Apply(ctx context.Context, feed kev.Feed, now time.Time) (kev.ApplyResult, error) {
	if len(feed.Present) == 0 {
		return kev.ApplyResult{}, kev.ErrEmptyCatalogue
	}
	released := feed.DateReleased.UTC().Truncate(time.Microsecond)
	var res kev.ApplyResult
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewRaw("INSERT INTO kev_sync_state (id) VALUES (true) ON CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return fmt.Errorf("kev: create state row: %w", err)
		}
		var applied sql.NullTime
		if err := tx.NewRaw("SELECT date_released FROM kev_sync_state WHERE id FOR UPDATE").Scan(ctx, &applied); err != nil {
			return fmt.Errorf("kev: lock state row: %w", err)
		}
		if applied.Valid && released.Before(applied.Time) {
			res.OlderCatalogue = true
			if _, err := tx.NewRaw("UPDATE kev_sync_state SET last_success_at = ?, last_error = '' WHERE id", now).Exec(ctx); err != nil {
				return fmt.Errorf("kev: record check: %w", err)
			}
			return nil
		}

		var stored []string
		if err := tx.NewRaw("SELECT cve_id FROM kev_entries").Scan(ctx, &stored); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("kev: read stored ids: %w", err)
		}
		present := make(map[string]struct{}, len(feed.Present))
		for _, id := range feed.Present {
			present[id] = struct{}{}
		}
		storedSet := make(map[string]struct{}, len(stored))
		var absent []string
		for _, id := range stored {
			storedSet[id] = struct{}{}
			if _, ok := present[id]; !ok {
				absent = append(absent, id)
			}
		}
		var added []string
		for _, e := range feed.Entries {
			if _, ok := storedSet[e.CVE]; !ok {
				added = append(added, e.CVE)
			}
		}
		slices.Sort(absent)
		slices.Sort(added)
		res.Added, res.Absent = len(added), len(absent)
		res.AddedIDs, res.AbsentIDs = capIDs(added), capIDs(absent)

		deleting := feed.Skipped == 0
		if limit := max(removalFloor, len(stored)/removalShare); deleting && len(absent) > limit {
			return fmt.Errorf("%w: %d stored entries are absent, limit %d", kev.ErrRemovalCap, len(absent), limit)
		}

		for start := 0; start < len(feed.Entries); start += applyBatch {
			end := min(start+applyBatch, len(feed.Entries))
			batch := make([]dbEntry, 0, end-start)
			for _, e := range feed.Entries[start:end] {
				batch = append(batch, fromDomain(e))
			}
			r, err := upsertQuery(tx, &batch).Exec(ctx)
			if err != nil {
				return fmt.Errorf("kev: upsert entries: %w", err)
			}
			n, _ := r.RowsAffected()
			res.Changed += int(n)
		}

		if deleting && len(absent) > 0 {
			r, err := tx.NewDelete().Model((*dbEntry)(nil)).Where("cve_id <> ALL(?)", pgdialect.Array(feed.Present)).Exec(ctx)
			if err != nil {
				return fmt.Errorf("kev: delete removed entries: %w", err)
			}
			n, _ := r.RowsAffected()
			res.Deleted = int(n)
		}

		if _, err := tx.NewRaw(`UPDATE kev_sync_state
			SET date_released = ?, row_count = (SELECT count(*) FROM kev_entries), last_success_at = ?, last_error = ''
			WHERE id`, released, now).Exec(ctx); err != nil {
			return fmt.Errorf("kev: write state: %w", err)
		}
		return nil
	})
	if err != nil {
		return kev.ApplyResult{}, err
	}
	return res, nil
}

func capIDs(ids []string) []string {
	if len(ids) > loggedIDs {
		return ids[:loggedIDs]
	}
	return ids
}

// Lookup returns the entries of the CVEs among cveIDs that are on the catalogue.
func (s *Store) Lookup(ctx context.Context, cveIDs []string) (map[string]kev.Entry, error) {
	out := make(map[string]kev.Entry)
	for chunk := range slices.Chunk(cveIDs, lookupChunk) {
		var rows []dbEntry
		if err := s.db.NewSelect().Model(&rows).Where("cve_id = ANY(?)", pgdialect.Array(chunk)).Scan(ctx); err != nil {
			return nil, fmt.Errorf("kev: lookup: %w", err)
		}
		for i := range rows {
			out[rows[i].CVEID] = rows[i].toDomain()
		}
	}
	return out, nil
}

// GetState returns the sync state; the zero State when the row is missing.
func (s *Store) GetState(ctx context.Context) (kev.State, error) {
	var row dbState
	err := s.db.NewSelect().Model(&row).Where("id").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return kev.State{}, nil
	}
	if err != nil {
		return kev.State{}, fmt.Errorf("kev: read state: %w", err)
	}
	return row.toDomain(), nil
}

// RecordAttempt stamps last_attempt_at.
func (s *Store) RecordAttempt(ctx context.Context, at time.Time) error {
	_, err := s.db.NewRaw("UPDATE kev_sync_state SET last_attempt_at = ? WHERE id", at).Exec(ctx)
	return err
}

// maxErrorLen bounds the stored error text, which can quote third-party output.
const maxErrorLen = 400

// RecordFailure stamps last_attempt_at and keeps a truncated message. The
// message is made valid UTF-8 without NUL bytes first: Postgres rejects both.
func (s *Store) RecordFailure(ctx context.Context, at time.Time, message string) error {
	message = strings.ToValidUTF8(strings.ReplaceAll(message, "\x00", ""), "")
	_, err := s.db.NewRaw("UPDATE kev_sync_state SET last_attempt_at = ?, last_error = left(?, ?) WHERE id", at, message, maxErrorLen).Exec(ctx)
	return err
}
