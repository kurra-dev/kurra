package postgres_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/usage"
)

type dayRow struct {
	Day      string `bun:"day"`
	Requests int64  `bun:"request_count"`
	Served   int64  `bun:"bytes_served"`
}

func rowsByDay(t *testing.T, database *bun.DB, tenantID, ecosystem string) map[string]dayRow {
	t.Helper()
	var rows []dayRow
	err := database.NewRaw(`SELECT day::text AS day, request_count, bytes_served FROM usage_daily_counters
		WHERE tenant_id = ? AND ecosystem = ?`, tenantID, ecosystem).Scan(context.Background(), &rows)
	if err != nil {
		t.Fatalf("read rows: %v", err)
	}
	out := map[string]dayRow{}
	for _, r := range rows {
		out[r.Day] = r
	}
	return out
}

// dayOf is the day the database files instant under: its session time zone's.
func dayOf(t *testing.T, database *bun.DB, instant time.Time) string {
	t.Helper()
	var day string
	if err := database.NewRaw("SELECT (?::timestamptz)::date::text", instant).Scan(context.Background(), &day); err != nil {
		t.Fatalf("day of %v: %v", instant, err)
	}
	return day
}

// Each count lands on the day its period starts on in the database's time
// zone, as current_date would have filed a record made then; periods of one
// day are summed into its one row. The zones include offsets of a half and
// three quarters of an hour.
func TestRecordBatch_FilesEachPeriodUnderItsDay(t *testing.T) {
	for _, zone := range []string{"", "UTC", "America/St_Johns", "Asia/Kathmandu", "Pacific/Chatham"} {
		t.Run("zone="+zone, func(t *testing.T) { testFilesEachPeriodUnderItsDay(t, zone) })
	}
}

func testFilesEachPeriodUnderItsDay(t *testing.T, zone string) {
	database, store, tenantID := newDBStoreAndTenantIn(t, zone)
	ctx := context.Background()
	if zone != "" {
		var got string
		if err := database.NewRaw("SELECT current_setting('TimeZone')").Scan(ctx, &got); err != nil || got != zone {
			t.Fatalf("session time zone = %q (%v), want %q", got, err, zone)
		}
	}

	// Today's midnight in the session's time zone.
	var midnight time.Time
	if err := database.NewRaw("SELECT date_trunc('day', now())").Scan(ctx, &midnight); err != nil {
		t.Fatal(err)
	}
	before, after := midnight.Add(-usage.Period), midnight
	batch := []usage.Count{
		{TenantID: tenantID, Ecosystem: "npm", At: before.Add(-usage.Period), Requests: 1, BytesServed: 10},
		{TenantID: tenantID, Ecosystem: "npm", At: before, Requests: 2, BytesServed: 20},
		{TenantID: tenantID, Ecosystem: "npm", At: after, Requests: 4, BytesServed: 40},
	}
	if err := store.RecordBatch(ctx, batch); err != nil {
		t.Fatalf("RecordBatch: %v", err)
	}
	rows := rowsByDay(t, database, tenantID, "npm")
	dayBefore, dayAfter := dayOf(t, database, before), dayOf(t, database, after)
	if dayBefore == dayAfter {
		t.Fatalf("%v and %v fell on one day, %s", before, after, dayBefore)
	}
	if len(rows) != 2 || rows[dayBefore].Requests != 3 || rows[dayBefore].Served != 30 || rows[dayAfter].Requests != 4 {
		t.Fatalf("rows = %+v, want 3 requests on %s and 4 on %s", rows, dayBefore, dayAfter)
	}

	// A second batch adds to the rows.
	if err := store.RecordBatch(ctx, batch[2:]); err != nil {
		t.Fatal(err)
	}
	if got := rowsByDay(t, database, tenantID, "npm")[dayAfter].Requests; got != 8 {
		t.Fatalf("requests on %s = %d after a second batch, want 8", dayAfter, got)
	}
}

// A count recorded now lands on the row a per-request record makes today.
func TestRecordBatch_TodayIsCurrentDate(t *testing.T) {
	database, store, tenantID := newDBStoreAndTenant(t)
	ctx := context.Background()
	if err := store.RecordRequest(ctx, tenantID, "go", 1, false); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordBatch(ctx, []usage.Count{{TenantID: tenantID, Ecosystem: "go", At: time.Now().Truncate(usage.Period), Requests: 1}}); err != nil {
		t.Fatal(err)
	}
	rows := rowsByDay(t, database, tenantID, "go")
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want one row for today", rows)
	}
}

// Counts that no row can hold, of a tenant that is gone or an id that is not a
// UUID, are dropped without failing the rest of the batch.
func TestRecordBatch_UnstorableCountsDoNotFailTheBatch(t *testing.T) {
	_, store, tenantID := newDBStoreAndTenant(t)
	ctx := context.Background()
	now := time.Now().Truncate(usage.Period)
	err := store.RecordBatch(ctx, []usage.Count{
		{TenantID: uuid.NewString(), Ecosystem: "npm", At: now, Requests: 1},
		{TenantID: "not-a-uuid", Ecosystem: "npm", At: now, Requests: 1},
		{TenantID: tenantID, Ecosystem: "npm", At: now, Requests: 1, CacheHits: 1, BytesServed: 5, BytesRedirected: 6},
	})
	if err != nil {
		t.Fatalf("RecordBatch: %v", err)
	}
	want := usage.Counters{Ecosystem: "npm", RequestCount: 1, CacheHitCount: 1, BytesServed: 5, BytesRedirected: 6}
	if got := countersFor(t, store, tenantID, "npm"); got != want {
		t.Fatalf("counters = %+v, want %+v", got, want)
	}
}

// Through the batcher, concurrent records reach Postgres exactly once each.
func TestBatcher_AgainstPostgres(t *testing.T) {
	_, store, tenantID := newDBStoreAndTenant(t)
	b := usage.NewBatcher(store, 10*time.Millisecond)
	b.Start()
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 50 {
				_ = b.RecordRequest(ctx, tenantID, "cargo", 2, true)
				time.Sleep(100 * time.Microsecond)
			}
		})
	}
	wg.Wait()
	b.Close(ctx)
	want := usage.Counters{Ecosystem: "cargo", RequestCount: 800, CacheHitCount: 800, BytesServed: 1600}
	if got := countersFor(t, store, tenantID, "cargo"); got != want {
		t.Fatalf("counters = %+v, want %+v", got, want)
	}
}
