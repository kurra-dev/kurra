// Package postgres is the PostgreSQL implementation of epss.Store, built on
// bun against epss_scores and epss_sync_state (internal/db/migrations).
package postgres

import (
	"context"
	"fmt"
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/epss"
)

const (
	// applyBatch is how many rows one upsert statement carries. The driver
	// formats arguments client-side, so statement size (~400 KB here), not the
	// bind-parameter count, is the limit.
	applyBatch = 5000
	// lookupChunk keeps a lookup statement small for the same reason.
	lookupChunk = 1000
	// maxErrorLen bounds the stored error text, which can quote third-party output.
	maxErrorLen = 400
)

// dbScore is the epss_scores row model. The alias differs from the table name,
// so bun emits INSERT INTO "epss_scores" AS "s" and the conflict clause must
// qualify with s.
type dbScore struct {
	bun.BaseModel `bun:"table:epss_scores,alias:s"`

	CVEID       string    `bun:"cve_id,pk"`
	Probability float64   `bun:"probability,notnull"`
	Percentile  float64   `bun:"percentile,notnull"`
	ScoreDate   time.Time `bun:"score_date,notnull,type:date"`
}

// dbState is the single epss_sync_state row.
type dbState struct {
	bun.BaseModel `bun:"table:epss_sync_state,alias:st"`

	ID                  bool       `bun:"id,pk"`
	ScoreDate           *time.Time `bun:"score_date,type:date"`
	ModelVersion        string     `bun:"model_version,notnull"`
	RowCount            int        `bun:"row_count,notnull"`
	LastSuccessAt       *time.Time `bun:"last_success_at"`
	LastAttemptAt       *time.Time `bun:"last_attempt_at"`
	ConsecutiveFailures int        `bun:"consecutive_failures,notnull"`
	LastError           string     `bun:"last_error,notnull"`
}

func (r *dbState) toDomain() epss.State {
	s := epss.State{
		ModelVersion:        r.ModelVersion,
		RowCount:            r.RowCount,
		ConsecutiveFailures: r.ConsecutiveFailures,
		LastError:           r.LastError,
	}
	if r.ScoreDate != nil {
		s.ScoreDate = *r.ScoreDate
	}
	if r.LastSuccessAt != nil {
		s.LastSuccessAt = *r.LastSuccessAt
	}
	if r.LastAttemptAt != nil {
		s.LastAttemptAt = *r.LastAttemptAt
	}
	return s
}

// Store implements epss.Store.
type Store struct {
	db *bun.DB
}

var _ epss.Store = (*Store)(nil)

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// upsertQuery builds the batch upsert. The WHERE keeps an older feed from
// overwriting newer rows and skips rows whose values did not change.
func upsertQuery(db bun.IDB, batch *[]dbScore) *bun.InsertQuery {
	return db.NewInsert().Model(batch).
		On("CONFLICT (cve_id) DO UPDATE").
		Set("probability = EXCLUDED.probability").
		Set("percentile = EXCLUDED.percentile").
		Set("score_date = EXCLUDED.score_date").
		Where("EXCLUDED.score_date >= s.score_date").
		Where("(s.probability, s.percentile, s.score_date) IS DISTINCT FROM (EXCLUDED.probability, EXCLUDED.percentile, EXCLUDED.score_date)")
}

// Apply implements epss.Store.
func (s *Store) Apply(ctx context.Context, feed epss.Header, force bool, rows iter.Seq2[epss.Row, error]) (epss.ApplyResult, error) {
	var res epss.ApplyResult
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var got bool
		if err := tx.NewRaw(`SELECT pg_try_advisory_xact_lock(hashtextextended('epss.sync', 0))`).Scan(ctx, &got); err != nil {
			return fmt.Errorf("epss: take apply lock: %w", err)
		}
		if !got {
			res.Skipped, res.LockHeld = true, true
			return nil
		}

		var st dbState
		if err := tx.NewSelect().Model(&st).Where("st.id").For("UPDATE").Scan(ctx); err != nil {
			return fmt.Errorf("epss: lock sync state: %w", err)
		}
		proceed, err := epss.Gate(st.toDomain(), feed.ScoreDate, force, func() (int, error) {
			return count(ctx, tx)
		})
		if err != nil {
			return fmt.Errorf("epss: check gate: %w", err)
		}
		if !proceed {
			res.Skipped = true
			return nil
		}

		res, err = applyRows(ctx, tx, feed, rows)
		if err != nil {
			return err
		}
		_, err = tx.NewUpdate().Model((*dbState)(nil)).
			// A forced run of an older feed leaves rows that carry newer dates;
			// the state keeps naming the newest.
			Set("score_date = GREATEST(score_date, ?::date)", feed.ScoreDate).
			Set("model_version = ?", feed.ModelVersion).
			Set("row_count = ?", res.Rows-res.Duplicates).
			Set("last_success_at = now()").
			Set("consecutive_failures = 0").
			Set("last_error = ''").
			Where("id").
			Exec(ctx)
		if err != nil {
			return fmt.Errorf("epss: write sync state: %w", err)
		}
		return nil
	})
	if err != nil {
		return epss.ApplyResult{}, err
	}
	return res, nil
}

// applyRows upserts rows in batches, collapsing a CVE repeated within a batch
// to its last occurrence (Postgres rejects one statement touching a row twice).
func applyRows(ctx context.Context, tx bun.Tx, feed epss.Header, rows iter.Seq2[epss.Row, error]) (epss.ApplyResult, error) {
	var res epss.ApplyResult
	batch := make([]dbScore, 0, applyBatch)
	at := make(map[string]int, applyBatch)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		out, err := upsertQuery(tx, &batch).Exec(ctx)
		if err != nil {
			return fmt.Errorf("epss: upsert scores: %w", err)
		}
		n, err := out.RowsAffected()
		if err != nil {
			return err
		}
		res.Changed += int(n)
		batch = batch[:0]
		clear(at)
		return nil
	}
	for row, err := range rows {
		if err != nil {
			return res, err
		}
		res.Rows++
		score := dbScore{CVEID: row.CVE, Probability: row.Probability, Percentile: row.Percentile, ScoreDate: feed.ScoreDate}
		if i, dup := at[row.CVE]; dup {
			batch[i] = score
			res.Duplicates++
			continue
		}
		at[row.CVE] = len(batch)
		batch = append(batch, score)
		if len(batch) == applyBatch {
			if err := flush(); err != nil {
				return res, err
			}
		}
	}
	return res, flush()
}

func count(ctx context.Context, db bun.IDB) (int, error) {
	n, err := db.NewSelect().Model((*dbScore)(nil)).Count(ctx)
	return n, err
}

// ScoredCount implements epss.Store.
func (s *Store) ScoredCount(ctx context.Context) (int, error) {
	return count(ctx, s.db)
}

// Lookup implements epss.Store.
func (s *Store) Lookup(ctx context.Context, cveIDs []string) (map[string]epss.Score, error) {
	out := make(map[string]epss.Score, len(cveIDs))
	for chunk := range slices.Chunk(slices.Compact(slices.Sorted(slices.Values(cveIDs))), lookupChunk) {
		var rows []dbScore
		if err := s.db.NewSelect().Model(&rows).
			Where("s.cve_id = ANY(?)", pgdialect.Array(chunk)).
			Scan(ctx); err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.CVEID] = epss.Score{CVE: r.CVEID, Probability: r.Probability, Percentile: r.Percentile, ScoreDate: r.ScoreDate}
		}
	}
	return out, nil
}

// GetState implements epss.Store.
func (s *Store) GetState(ctx context.Context) (epss.State, error) {
	var st dbState
	if err := s.db.NewSelect().Model(&st).Where("st.id").Scan(ctx); err != nil {
		return epss.State{}, err
	}
	return st.toDomain(), nil
}

// RecordAttempt implements epss.Store.
func (s *Store) RecordAttempt(ctx context.Context, at time.Time) error {
	_, err := s.db.NewUpdate().Model((*dbState)(nil)).Set("last_attempt_at = ?", at).Where("id").Exec(ctx)
	return err
}

// RecordNoop implements epss.Store.
func (s *Store) RecordNoop(ctx context.Context, at time.Time) error {
	_, err := s.db.NewUpdate().Model((*dbState)(nil)).
		Set("last_success_at = ?", at).
		Set("consecutive_failures = 0").
		Set("last_error = ''").
		Where("id").Exec(ctx)
	return err
}

// RecordFailure implements epss.Store.
func (s *Store) RecordFailure(ctx context.Context, at time.Time, message string) error {
	if len(message) > maxErrorLen {
		message = message[:maxErrorLen]
	}
	// Cutting mid-rune would leave text Postgres refuses to store.
	message = strings.ToValidUTF8(message, "")
	_, err := s.db.NewUpdate().Model((*dbState)(nil)).
		Set("last_attempt_at = ?", at).
		Set("consecutive_failures = consecutive_failures + 1").
		Set("last_error = ?", message).
		Where("id").Exec(ctx)
	return err
}
