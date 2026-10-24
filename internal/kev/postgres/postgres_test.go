package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/kev"
)

var (
	released1 = time.Date(2026, 10, 21, 14, 4, 39, 898_300_000, time.UTC)
	released2 = time.Date(2026, 10, 23, 19, 30, 18, 920_900_000, time.UTC)
	t0        = time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
)

// The statement text is checked without a database, since the Postgres-backed
// tests below self-skip: the conflict clause must qualify with the model alias
// (Postgres rejects the table name once bun writes AS "s"), and a nil due date
// must not make bun add RETURNING, which rewrites the batch it was given.
func TestStatementText_AliasAndNoReturning(t *testing.T) {
	database := bun.NewDB(sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN("postgres://u:p@localhost:1/x?sslmode=disable"))), pgdialect.New())
	batch := []dbEntry{fromDomain(kev.Entry{CVE: "CVE-2026-1", DateAdded: t0})}
	q := upsertQuery(database, &batch).String()

	if strings.Contains(q, "kev_entries.") || strings.Contains(q, `"kev_entries".`) {
		t.Errorf("statement qualifies with the table name:\n%s", q)
	}
	for _, want := range []string{`INSERT INTO "kev_entries" AS "s"`, "ON CONFLICT (cve_id) DO UPDATE", "IS DISTINCT FROM", "s.due_date"} {
		if !strings.Contains(q, want) {
			t.Errorf("statement lacks %q:\n%s", want, q)
		}
	}
	if strings.Contains(q, "RETURNING") {
		t.Errorf("statement has RETURNING:\n%s", q)
	}
}

func TestFromDomain_NeverNilReferences(t *testing.T) {
	if got := fromDomain(kev.Entry{CVE: "CVE-2026-1"}).ReferenceURLs; got == nil {
		t.Error("a nil slice would write NULL into a NOT NULL column")
	}
}

// connect opens a migrated database and empties the KEV tables: the tests own
// both, and a sync repopulates them.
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
	for _, q := range []string{
		"TRUNCATE kev_entries",
		"DELETE FROM kev_sync_state",
		"INSERT INTO kev_sync_state (id) VALUES (true)",
	} {
		if _, err := database.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func id(n int) string { return fmt.Sprintf("CVE-2026-%06d", n) }

// mk builds a feed of n entries numbered from..from+n-1 and released at rel.
func mk(n, from int, rel time.Time) kev.Feed {
	f := kev.Feed{DateReleased: rel}
	for i := range n {
		e := kev.Entry{
			CVE: id(from + i), VendorProject: "V", Product: "P", VulnerabilityName: "name " + id(from+i),
			RequiredAction: "Apply updates.", DateAdded: time.Date(2026, 1, 1+i%28, 0, 0, 0, 0, time.UTC),
			ReferenceURLs: []string{"https://www.cisa.gov/a", "https://nvd.nist.gov/vuln/detail/" + id(from+i)},
		}
		if i%2 == 0 {
			due := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
			e.DueDate = &due
		}
		f.Entries = append(f.Entries, e)
		f.Present = append(f.Present, e.CVE)
	}
	f.Total, f.DeclaredCount = n, n
	return f
}

func count(t *testing.T, database *bun.DB) int {
	t.Helper()
	var n int
	if err := database.NewRaw("SELECT count(*) FROM kev_entries").Scan(context.Background(), &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestApply_FirstLoadInBatches(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	res, err := s.Apply(ctx, mk(4500, 100000, released1), t0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 4500 || res.Changed != 4500 || res.Absent != 0 || res.Deleted != 0 || len(res.AddedIDs) != loggedIDs {
		t.Errorf("result = %+v", res)
	}
	if n := count(t, database); n != 4500 {
		t.Errorf("rows = %d, want 4500", n)
	}
	st, err := s.GetState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.RowCount != 4500 || !st.DateReleased.Equal(released1) || !st.LastSuccessAt.Equal(t0) || st.LastError != "" {
		t.Errorf("state = %+v", st)
	}
}

func TestApply_UnchangedWritesNothing(t *testing.T) {
	s, _ := connect(t)
	ctx := context.Background()
	f := mk(300, 1, released1)
	if _, err := s.Apply(ctx, f, t0); err != nil {
		t.Fatal(err)
	}
	res, err := s.Apply(ctx, f, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed != 0 || res.Added != 0 || res.Absent != 0 || res.OlderCatalogue {
		t.Errorf("an identical re-apply changed things: %+v", res)
	}
	if st, _ := s.GetState(ctx); !st.LastSuccessAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("LastSuccessAt = %s, want the re-apply time", st.LastSuccessAt)
	}
}

func TestApply_OneChangedRow(t *testing.T) {
	s, _ := connect(t)
	ctx := context.Background()
	f := mk(50, 1, released1)
	if _, err := s.Apply(ctx, f, t0); err != nil {
		t.Fatal(err)
	}
	f.Entries[7].RequiredAction = "Different action."
	res, err := s.Apply(ctx, f, t0)
	if err != nil || res.Changed != 1 {
		t.Fatalf("changed = %d, err = %v, want 1", res.Changed, err)
	}
	got, err := s.Lookup(ctx, []string{id(8)})
	if err != nil || got[id(8)].RequiredAction != "Different action." {
		t.Errorf("lookup = %+v, err = %v", got, err)
	}
}

func TestApply_RemovesAbsentEntries(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, mk(1000, 1, released1), t0); err != nil {
		t.Fatal(err)
	}
	// 30 removed (limit max(25, 1000/20 = 50) = 50) and 3 added.
	f := mk(970, 31, released2)
	extra := mk(3, 900000, released2)
	f.Entries = append(f.Entries, extra.Entries...)
	f.Present = append(f.Present, extra.Present...)
	res, err := s.Apply(ctx, f, t0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Absent != 30 || res.Deleted != 30 || res.Added != 3 {
		t.Errorf("result = %+v", res)
	}
	if n := count(t, database); n != 973 {
		t.Errorf("rows = %d, want 973", n)
	}
	got, err := s.Lookup(ctx, []string{id(1), id(31)})
	if err != nil || len(got) != 1 {
		t.Errorf("lookup = %v, err = %v, want only the entry that is still listed", got, err)
	}
}

func TestApply_RemovalCapRejectsAndChangesNothing(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, mk(1000, 1, released1), t0); err != nil {
		t.Fatal(err)
	}
	_, err := s.Apply(ctx, mk(900, 101, released2), t0) // 100 absent, limit 50
	if !errors.Is(err, kev.ErrRemovalCap) {
		t.Fatalf("err = %v, want ErrRemovalCap", err)
	}
	if n := count(t, database); n != 1000 {
		t.Errorf("rows = %d, want 1000 (nothing applied)", n)
	}
	if st, _ := s.GetState(ctx); !st.DateReleased.Equal(released1) {
		t.Errorf("state advanced to %s on a rejected run", st.DateReleased)
	}
}

func TestApply_SkippedEntrySuppressesDeleteAndCap(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, mk(1000, 1, released1), t0); err != nil {
		t.Fatal(err)
	}
	f := mk(900, 101, released2) // 100 absent, over the cap of 50
	f.Skipped = 1
	res, err := s.Apply(ctx, f, t0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Absent != 100 || res.Deleted != 0 {
		t.Errorf("result = %+v, want 100 absent and none deleted", res)
	}
	if n := count(t, database); n != 1000 {
		t.Errorf("rows = %d, want 1000", n)
	}
}

func TestApply_PresentButNotUpsertedIsNotDeleted(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, mk(10, 1, released1), t0); err != nil {
		t.Fatal(err)
	}
	f := mk(9, 2, released2)             // entry 1 is not upserted ...
	f.Present = append(f.Present, id(1)) // ... but its id is still in the catalogue
	if _, err := s.Apply(ctx, f, t0); err != nil {
		t.Fatal(err)
	}
	if n := count(t, database); n != 10 {
		t.Errorf("rows = %d, want 10", n)
	}
}

func TestApply_RefillsATruncatedTable(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	f := mk(200, 1, released1)
	if _, err := s.Apply(ctx, f, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := database.ExecContext(ctx, "TRUNCATE kev_entries"); err != nil {
		t.Fatal(err)
	}
	res, err := s.Apply(ctx, f, t0)
	if err != nil || res.Added != 200 {
		t.Fatalf("added = %d, err = %v, want 200 (no gate to skip it)", res.Added, err)
	}
	if n := count(t, database); n != 200 {
		t.Errorf("rows = %d, want 200", n)
	}
}

func TestApply_EmptyPresentIsRefused(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, mk(10, 1, released1), t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(ctx, kev.Feed{DateReleased: released2, Skipped: 3}, t0); !errors.Is(err, kev.ErrEmptyCatalogue) {
		t.Errorf("err = %v, want ErrEmptyCatalogue", err)
	}
	if n := count(t, database); n != 10 {
		t.Errorf("rows = %d, want 10", n)
	}
}

func TestApply_MissingStateRowIsCreated(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	if _, err := database.ExecContext(ctx, "DELETE FROM kev_sync_state"); err != nil {
		t.Fatal(err)
	}
	if st, err := s.GetState(ctx); err != nil || !st.DateReleased.IsZero() {
		t.Errorf("GetState on a missing row = %+v, %v, want the zero State", st, err)
	}
	if _, err := s.Apply(ctx, mk(5, 1, released1), t0); err != nil {
		t.Fatalf("Apply with no state row: %v", err)
	}
	if st, _ := s.GetState(ctx); st.RowCount != 5 {
		t.Errorf("state = %+v", st)
	}
}

func TestApply_OlderCatalogueRecordsSuccessAndAppliesNothing(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, mk(20, 1, released2), t0); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordFailure(ctx, t0, "boom"); err != nil {
		t.Fatal(err)
	}
	later := t0.Add(2 * time.Hour)
	res, err := s.Apply(ctx, mk(5, 1000, released1), later)
	if err != nil || !res.OlderCatalogue {
		t.Fatalf("result = %+v, err = %v, want OlderCatalogue", res, err)
	}
	st, _ := s.GetState(ctx)
	if st.LastError != "" || !st.LastSuccessAt.Equal(later) || !st.DateReleased.Equal(released2) {
		t.Errorf("state = %+v, want the error cleared, success advanced, release unchanged", st)
	}
	if n := count(t, database); n != 20 {
		t.Errorf("rows = %d, want 20", n)
	}
}

func TestApply_EqualReleaseIsApplied(t *testing.T) {
	s, _ := connect(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, mk(10, 1, released1), t0); err != nil {
		t.Fatal(err)
	}
	f := mk(10, 1, released1)
	f.Entries[0].Product = "Changed"
	res, err := s.Apply(ctx, f, t0)
	if err != nil || res.OlderCatalogue || res.Changed != 1 {
		t.Errorf("result = %+v, err = %v, want the equal release applied", res, err)
	}
}

// A failure in the second batch must undo the first batch and the state.
func TestApply_RollbackLeavesNothing(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, mk(10, 1, released1), t0); err != nil {
		t.Fatal(err)
	}
	f := mk(2600, 500000, released2)
	f.Skipped = 1                                  // bypass the cap and delete
	f.Entries = append(f.Entries, f.Entries[2100]) // a duplicate id inside the second batch
	if _, err := s.Apply(ctx, f, t0); err == nil {
		t.Fatal("a duplicate id in one batch was accepted")
	}
	if n := count(t, database); n != 10 {
		t.Errorf("rows = %d, want 10: the first batch was not rolled back", n)
	}
	if st, _ := s.GetState(ctx); !st.DateReleased.Equal(released1) {
		t.Errorf("state advanced to %s on a failed run", st.DateReleased)
	}
}

func TestApply_ConcurrentRunsSerialise(t *testing.T) {
	s, database := connect(t)
	ctx := context.Background()
	f := mk(1500, 1, released1)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() { _, errs[i] = s.Apply(ctx, f, t0) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("run %d: %v", i, err)
		}
	}
	if n := count(t, database); n != 1500 {
		t.Errorf("rows = %d, want 1500", n)
	}
}

func TestRoundTrip_NullDueDateAndEmptyReferences(t *testing.T) {
	s, _ := connect(t)
	ctx := context.Background()
	f := kev.Feed{DateReleased: released1, Present: []string{id(1), id(2)}, Entries: []kev.Entry{
		{CVE: id(1), DateAdded: t0}, // nil due date, nil references
		{CVE: id(2), DateAdded: t0, KnownRansomware: true, ReferenceURLs: []string{"https://a.example/x"}},
	}}
	if _, err := s.Apply(ctx, f, t0); err != nil {
		t.Fatal(err)
	}
	got, err := s.Lookup(ctx, []string{id(1), id(2)})
	if err != nil {
		t.Fatal(err)
	}
	a, b := got[id(1)], got[id(2)]
	if a.DueDate != nil || a.ReferenceURLs == nil || len(a.ReferenceURLs) != 0 || a.KnownRansomware {
		t.Errorf("entry 1 = %+v", a)
	}
	if !b.KnownRansomware || !slices.Equal(b.ReferenceURLs, []string{"https://a.example/x"}) || !b.DateAdded.Equal(time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("entry 2 = %+v", b)
	}
}

func TestLookup_ManyIDs(t *testing.T) {
	s, _ := connect(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, mk(50, 1, released1), t0); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, 2600)
	for i := range 2500 {
		ids = append(ids, id(800000+i))
	}
	ids = append(ids, id(1), id(50))
	got, err := s.Lookup(ctx, ids)
	if err != nil || len(got) != 2 {
		t.Errorf("found %d, err = %v, want 2 across three chunks", len(got), err)
	}
	if got, err := s.Lookup(ctx, nil); err != nil || len(got) != 0 {
		t.Errorf("lookup of nothing = %v, %v", got, err)
	}
}

func TestRecordAttemptAndFailure(t *testing.T) {
	s, _ := connect(t)
	ctx := context.Background()
	if err := s.RecordAttempt(ctx, t0); err != nil {
		t.Fatal(err)
	}
	// Invalid UTF-8, a NUL and more than 400 characters: Postgres rejects the
	// first two and the third is truncated.
	msg := "bad\x00bytes \xff " + strings.Repeat("é", 500)
	if err := s.RecordFailure(ctx, t0.Add(time.Minute), msg); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	st, _ := s.GetState(ctx)
	if !st.LastAttemptAt.Equal(t0.Add(time.Minute)) || len([]rune(st.LastError)) != maxErrorLen || strings.ContainsRune(st.LastError, 0) {
		t.Errorf("state = attempt %s, error of %d runes", st.LastAttemptAt, len([]rune(st.LastError)))
	}
}
