package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"iter"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/epss"
)

var (
	d21 = time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	d22 = time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)
	d23 = time.Date(2026, 10, 23, 0, 0, 0, 0, time.UTC)
)

// The generated upsert must qualify the existing row with the model alias:
// Postgres rejects the table name once bun writes INSERT ... AS "s". The
// Postgres-backed tests below self-skip without a database, so this one
// checks the statement text alone.
func TestUpsertQuery_QualifiesWithTheAlias(t *testing.T) {
	database := bun.NewDB(sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN("postgres://u:p@localhost:1/x?sslmode=disable"))), pgdialect.New())
	batch := []dbScore{{CVEID: "CVE-2026-1", Probability: 0.5, Percentile: 0.5, ScoreDate: d22}}
	q := upsertQuery(database, &batch).String()

	if strings.Contains(q, "epss_scores.") || strings.Contains(q, `"epss_scores".`) {
		t.Errorf("statement qualifies with the table name:\n%s", q)
	}
	for _, want := range []string{`INSERT INTO "epss_scores" AS "s"`, "ON CONFLICT (cve_id) DO UPDATE", "WHERE (EXCLUDED.score_date >= s.score_date)", "IS DISTINCT FROM"} {
		if !strings.Contains(q, want) {
			t.Errorf("statement lacks %q:\n%s", want, q)
		}
	}
}

// connect opens a migrated database and empties the EPSS tables: the tests
// own both, and a sync repopulates them.
func connect(t *testing.T) (*Store, *bun.DB) {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	reset(t, database)
	t.Cleanup(func() { reset(t, database) })
	return New(database), database
}

func reset(t *testing.T, database *bun.DB) {
	t.Helper()
	ctx := context.Background()
	if _, err := database.ExecContext(ctx, `TRUNCATE epss_scores`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	if _, err := database.ExecContext(ctx, `UPDATE epss_sync_state SET score_date = NULL, model_version = '', row_count = 0,
		last_success_at = NULL, last_attempt_at = NULL, consecutive_failures = 0, last_error = ''`); err != nil {
		t.Fatalf("reset state: %v", err)
	}
}

func seq(rows ...epss.Row) iter.Seq2[epss.Row, error] {
	return func(yield func(epss.Row, error) bool) {
		for _, r := range rows {
			if !yield(r, nil) {
				return
			}
		}
	}
}

func row(cve string, p, pc float64) epss.Row {
	return epss.Row{CVE: cve, Probability: p, Percentile: pc}
}

func header(d time.Time) epss.Header { return epss.Header{ModelVersion: "v2026.06.15", ScoreDate: d} }

func scoredRows(t *testing.T, database *bun.DB) int {
	t.Helper()
	var n int
	if err := database.NewRaw(`SELECT count(*) FROM epss_scores`).Scan(context.Background(), &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestStore_ApplyThenLookup(t *testing.T) {
	store, _ := connect(t)
	ctx := context.Background()
	res, err := store.Apply(ctx, header(d22), false, seq(row("CVE-2026-1", 0.85, 0.98), row("CVE-2026-2", 0.001, 0.1)))
	if err != nil || res.Rows != 2 || res.Changed != 2 || res.Skipped {
		t.Fatalf("Apply = %+v, %v", res, err)
	}
	got, err := store.Lookup(ctx, []string{"CVE-2026-1", "CVE-2026-2", "CVE-2026-404", "CVE-2026-1"})
	if err != nil || len(got) != 2 {
		t.Fatalf("Lookup = %v, %v", got, err)
	}
	if s := got["CVE-2026-1"]; s.Probability != 0.85 || s.Percentile != 0.98 || !s.ScoreDate.Equal(d22) {
		t.Errorf("score = %+v", s)
	}

	st, err := store.GetState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.ScoreDate.Equal(d22) || st.RowCount != 2 || st.ModelVersion != "v2026.06.15" || st.LastSuccessAt.IsZero() || st.ConsecutiveFailures != 0 {
		t.Errorf("state = %+v", st)
	}
	if n, err := store.ScoredCount(ctx); err != nil || n != 2 {
		t.Errorf("ScoredCount = %d, %v", n, err)
	}
}

func TestStore_UnchangedRowsAreNotRewritten(t *testing.T) {
	store, _ := connect(t)
	ctx := context.Background()
	rows := []epss.Row{row("CVE-2026-1", 0.5, 0.9), row("CVE-2026-2", 0.2, 0.8)}
	if _, err := store.Apply(ctx, header(d22), false, seq(rows...)); err != nil {
		t.Fatal(err)
	}
	// A forced re-run of the same date and values changes nothing.
	res, err := store.Apply(ctx, header(d22), true, seq(rows...))
	if err != nil || res.Changed != 0 || res.Skipped {
		t.Fatalf("same-date rerun = %+v, %v; want zero changed", res, err)
	}
	// Next day: only the row whose values moved is written.
	res, err = store.Apply(ctx, header(d23), false, seq(row("CVE-2026-1", 0.5, 0.9), row("CVE-2026-2", 0.3, 0.85)))
	if err != nil || res.Changed != 2 {
		// Both rows get the new score_date, which is a change.
		t.Fatalf("next-day apply = %+v, %v", res, err)
	}
}

func TestStore_OlderFeedNeverOverwritesNewerRows(t *testing.T) {
	store, _ := connect(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, header(d22), false, seq(row("CVE-2026-1", 0.5, 0.9))); err != nil {
		t.Fatal(err)
	}
	res, err := store.Apply(ctx, header(d21), true, seq(row("CVE-2026-1", 0.9, 0.99), row("CVE-2026-2", 0.1, 0.5)))
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed != 1 {
		t.Errorf("changed = %d, want only the CVE the newer data does not have", res.Changed)
	}
	got, _ := store.Lookup(ctx, []string{"CVE-2026-1", "CVE-2026-2"})
	if got["CVE-2026-1"].Probability != 0.5 || !got["CVE-2026-1"].ScoreDate.Equal(d22) {
		t.Errorf("newer row was overwritten: %+v", got["CVE-2026-1"])
	}
	if st, _ := store.GetState(ctx); !st.ScoreDate.Equal(d22) {
		t.Errorf("state date = %v, want it to stay at the newest applied", st.ScoreDate)
	}
}

func TestStore_RowsMissingFromALaterFeedAreKept(t *testing.T) {
	store, _ := connect(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, header(d22), false, seq(row("CVE-2026-1", 0.5, 0.9), row("CVE-2026-2", 0.2, 0.8))); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Apply(ctx, header(d23), false, seq(row("CVE-2026-1", 0.6, 0.91))); err != nil {
		t.Fatal(err)
	}
	got, _ := store.Lookup(ctx, []string{"CVE-2026-2"})
	if s, ok := got["CVE-2026-2"]; !ok || !s.ScoreDate.Equal(d22) {
		t.Errorf("a CVE missing from the later feed must keep its own date: %+v", got)
	}
}

func TestStore_DuplicateCVEInABatchLastWins(t *testing.T) {
	store, _ := connect(t)
	ctx := context.Background()
	res, err := store.Apply(ctx, header(d22), false, seq(row("CVE-2026-1", 0.1, 0.1), row("CVE-2026-2", 0.2, 0.2), row("CVE-2026-1", 0.9, 0.9)))
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if res.Duplicates != 1 || res.Rows != 3 {
		t.Errorf("result = %+v", res)
	}
	got, _ := store.Lookup(ctx, []string{"CVE-2026-1"})
	if got["CVE-2026-1"].Probability != 0.9 {
		t.Errorf("score = %+v, want the last occurrence", got["CVE-2026-1"])
	}
	if st, _ := store.GetState(ctx); st.RowCount != 2 {
		t.Errorf("row count = %d, want 2 distinct CVEs", st.RowCount)
	}
}

func TestStore_GateUnderTheLock(t *testing.T) {
	store, database := connect(t)
	ctx := context.Background()
	rows := make([]epss.Row, 100)
	for i := range rows {
		rows[i] = row(fmt.Sprintf("CVE-2026-%d", 1000+i), 0.1, 0.1)
	}
	if _, err := store.Apply(ctx, header(d22), false, seq(rows...)); err != nil {
		t.Fatal(err)
	}

	res, err := store.Apply(ctx, header(d22), false, seq(row("CVE-2026-9999", 0.9, 0.9)))
	if err != nil || !res.Skipped || res.LockHeld {
		t.Fatalf("same-date apply = %+v, %v; want skipped by the gate", res, err)
	}
	if scoredRows(t, database) != 100 {
		t.Error("a skipped apply must write nothing")
	}

	// An emptied table refills from a same-date feed.
	if _, err := database.ExecContext(ctx, `TRUNCATE epss_scores`); err != nil {
		t.Fatal(err)
	}
	res, err = store.Apply(ctx, header(d22), false, seq(rows...))
	if err != nil || res.Skipped || scoredRows(t, database) != 100 {
		t.Fatalf("refill = %+v, %v, rows %d", res, err, scoredRows(t, database))
	}
}

// Nothing is committed when the rows fail partway, even after earlier
// batches were written inside the transaction: neither rows nor state move.
func TestStore_FailureMidApplyLeavesNothingBehind(t *testing.T) {
	store, database := connect(t)
	ctx := context.Background()
	if _, err := store.Apply(ctx, header(d21), false, seq(row("CVE-2026-1", 0.5, 0.5))); err != nil {
		t.Fatal(err)
	}

	boom := errors.New("feed read failed")
	failing := func(yield func(epss.Row, error) bool) {
		for i := 0; i < applyBatch+10; i++ {
			if !yield(row(fmt.Sprintf("CVE-2026-%d", 100000+i), 0.1, 0.1), nil) {
				return
			}
		}
		yield(epss.Row{}, boom)
	}
	if _, err := store.Apply(ctx, header(d22), false, failing); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the row error", err)
	}
	if n := scoredRows(t, database); n != 1 {
		t.Errorf("rows = %d, want the original 1: a full batch was written before the failure", n)
	}
	st, _ := store.GetState(ctx)
	if !st.ScoreDate.Equal(d21) || st.RowCount != 1 {
		t.Errorf("state moved: %+v", st)
	}
}

func TestStore_ApplyAcrossBatches(t *testing.T) {
	store, database := connect(t)
	ctx := context.Background()
	n := applyBatch*2 + 17
	rows := make([]epss.Row, n)
	for i := range rows {
		rows[i] = row(fmt.Sprintf("CVE-2026-%d", 100000+i), 0.1, 0.2)
	}
	res, err := store.Apply(ctx, header(d22), false, seq(rows...))
	if err != nil || res.Rows != n || res.Changed != n || scoredRows(t, database) != n {
		t.Fatalf("Apply = %+v, %v, rows %d", res, err, scoredRows(t, database))
	}
}

// The lock loser exits without writing rows or state.
func TestStore_ConcurrentApplyLoserWritesNothing(t *testing.T) {
	store, database := connect(t)
	ctx := context.Background()

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('epss.sync', 0))`); err != nil {
		t.Fatal(err)
	}

	res, err := store.Apply(ctx, header(d22), false, seq(row("CVE-2026-1", 0.5, 0.5)))
	if err != nil || !res.Skipped || !res.LockHeld {
		t.Fatalf("Apply = %+v, %v; want skipped with the lock held", res, err)
	}
	if scoredRows(t, database) != 0 {
		t.Error("the loser wrote rows")
	}
	if st, _ := store.GetState(ctx); !st.ScoreDate.IsZero() {
		t.Errorf("the loser moved state: %+v", st)
	}
}

func TestStore_ConcurrentApplyOnlyOneWins(t *testing.T) {
	store, database := connect(t)
	ctx := context.Background()
	rows := make([]epss.Row, 3000)
	for i := range rows {
		rows[i] = row(fmt.Sprintf("CVE-2026-%d", 100000+i), 0.3, 0.4)
	}
	var wg sync.WaitGroup
	results := make([]epss.ApplyResult, 4)
	errs := make([]error, 4)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = store.Apply(ctx, header(d22), false, seq(rows...))
		}()
	}
	wg.Wait()
	applied := 0
	for i, r := range results {
		if errs[i] != nil {
			t.Fatalf("apply %d: %v", i, errs[i])
		}
		if !r.Skipped {
			applied++
		}
	}
	if applied != 1 || scoredRows(t, database) != 3000 {
		t.Errorf("applied by %d runs, rows %d; want exactly one", applied, scoredRows(t, database))
	}
}

func TestStore_LookupMoreThanOneChunk(t *testing.T) {
	store, _ := connect(t)
	ctx := context.Background()
	n := lookupChunk*2 + 50
	rows := make([]epss.Row, n)
	ids := make([]string, n)
	for i := range rows {
		ids[i] = fmt.Sprintf("CVE-2026-%d", 100000+i)
		rows[i] = row(ids[i], 0.1, 0.2)
	}
	if _, err := store.Apply(ctx, header(d22), false, seq(rows...)); err != nil {
		t.Fatal(err)
	}
	got, err := store.Lookup(ctx, append(ids, "CVE-2026-1"))
	if err != nil || len(got) != n {
		t.Fatalf("Lookup returned %d of %d scores, err %v", len(got), n, err)
	}
	if empty, err := store.Lookup(ctx, nil); err != nil || len(empty) != 0 {
		t.Errorf("Lookup(nil) = %v, %v", empty, err)
	}
}

func TestStore_Bookkeeping(t *testing.T) {
	store, _ := connect(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	if st, err := store.GetState(ctx); err != nil || !st.ScoreDate.IsZero() || !st.LastAttemptAt.IsZero() {
		t.Fatalf("fresh state = %+v, %v", st, err)
	}
	if err := store.RecordAttempt(ctx, now); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("é", 500)
	if err := store.RecordFailure(ctx, now, long); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordFailure(ctx, now, "second"); err != nil {
		t.Fatal(err)
	}
	st, _ := store.GetState(ctx)
	if st.ConsecutiveFailures != 2 || st.LastError != "second" || !st.LastAttemptAt.Equal(now) {
		t.Errorf("state after failures = %+v", st)
	}

	if err := store.RecordFailure(ctx, now, long); err != nil {
		t.Fatalf("a multi-byte message cut mid-rune must still store: %v", err)
	}
	if st, _ := store.GetState(ctx); len(st.LastError) > maxErrorLen {
		t.Errorf("error text is %d bytes, want at most %d", len(st.LastError), maxErrorLen)
	}

	if err := store.RecordNoop(ctx, now); err != nil {
		t.Fatal(err)
	}
	st, _ = store.GetState(ctx)
	if st.ConsecutiveFailures != 0 || st.LastError != "" || !st.LastSuccessAt.Equal(now) {
		t.Errorf("state after no-op = %+v", st)
	}
}
