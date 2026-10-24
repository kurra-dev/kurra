package postgres_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/osv"
	osvpg "github.com/kurra-dev/kurra/internal/osv/postgres"
)

// connectDB is connectAndMigrate for tests that also need the pool itself.
func connectDB(t *testing.T) (*osvpg.Store, *bun.DB) {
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
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return osvpg.New(database), database
}

// batchVuln builds a vulnerability with one affected npm package.
func batchVuln(id, pkg string, modified time.Time, aliases ...string) osv.Vulnerability {
	return osv.Vulnerability{
		ID:            id,
		SchemaVersion: "1.6.0",
		Summary:       "summary " + id,
		Aliases:       aliases,
		Modified:      modified,
		Affected: []osv.Affected{{
			Package:  osv.Package{Ecosystem: "npm", Name: pkg},
			Versions: []string{"1.0.0"},
		}},
		Raw: []byte(`{"id":"` + id + `"}`),
	}
}

func idsOf(recs []osv.AffectedRecord) []string {
	var out []string
	for _, r := range recs {
		out = append(out, r.VulnerabilityID)
	}
	slices.Sort(out)
	return out
}

func TestStore_AliasesByID(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	prefix := "GHSA-alias-" + runSuffix
	now := time.Now().Truncate(time.Microsecond)

	live := batchVuln(prefix+"-live", "p", now, "CVE-2026-0001", "CVE-2026-0002")
	gone := batchVuln(prefix+"-gone", "p", now, "CVE-2026-0003")
	gone.Withdrawn = now
	bare := batchVuln(prefix+"-bare", "p", now)
	if err := store.UpsertBatch(ctx, []osv.Vulnerability{live, gone, bare}); err != nil {
		t.Fatalf("UpsertBatch: %v", err)
	}

	got, err := store.AliasesByID(ctx, []string{live.ID, gone.ID, bare.ID, prefix + "-unknown", "", live.ID})
	if err != nil {
		t.Fatalf("AliasesByID: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %v, want live and bare only", got)
	}
	if !slices.Equal(got[live.ID], []string{"CVE-2026-0001", "CVE-2026-0002"}) {
		t.Errorf("live aliases = %v", got[live.ID])
	}
	if a, ok := got[bare.ID]; !ok || len(a) != 0 {
		t.Errorf("bare aliases = %v, ok=%v", a, ok)
	}

	if got, err := store.AliasesByID(ctx, nil); err != nil || len(got) != 0 {
		t.Errorf("nil ids: got %v, %v", got, err)
	}
}

func TestStore_AliasesByID_MoreThanOneChunk(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	prefix := "GHSA-many-" + runSuffix
	now := time.Now().Truncate(time.Microsecond)

	const n = 2300
	vs := make([]osv.Vulnerability, n)
	ids := make([]string, n)
	for i := range vs {
		ids[i] = fmt.Sprintf("%s-%05d", prefix, i)
		vs[i] = batchVuln(ids[i], "many", now, fmt.Sprintf("CVE-2026-%05d", i))
	}
	if err := store.UpsertBatch(ctx, vs); err != nil {
		t.Fatalf("UpsertBatch: %v", err)
	}
	got, err := store.AliasesByID(ctx, ids)
	if err != nil {
		t.Fatalf("AliasesByID: %v", err)
	}
	if len(got) != n {
		t.Fatalf("got %d results, want %d", len(got), n)
	}
	if want := fmt.Sprintf("CVE-2026-%05d", 2250); got[ids[2250]][0] != want {
		t.Errorf("alias = %v, want %s", got[ids[2250]], want)
	}
}

func TestStore_UpsertBatch_MatchesUpsert(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	pkg := "batch-eq-" + runSuffix
	now := time.Now().Truncate(time.Microsecond)

	single := batchVuln("GHSA-eq-single-"+runSuffix, pkg, now, "CVE-1")
	batched := batchVuln("GHSA-eq-batch-"+runSuffix, pkg, now, "CVE-1")
	if err := store.Upsert(ctx, single); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertBatch(ctx, []osv.Vulnerability{batched}); err != nil {
		t.Fatal(err)
	}
	recs, err := store.FindAffecting(ctx, "npm", pkg)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("got %d records, want 2", len(recs))
	}
	a, b := recs[0], recs[1]
	if a.VulnerabilityID != single.ID {
		a, b = b, a
	}
	b.VulnerabilityID = a.VulnerabilityID
	if a.Summary == "" || a.Summary == osv.NoSummary ||
		!slices.Equal(a.Aliases, b.Aliases) || !a.Modified.Equal(b.Modified) ||
		a.Affected.Package != b.Affected.Package || !slices.Equal(a.Affected.Versions, b.Affected.Versions) {
		t.Errorf("Upsert and UpsertBatch differ: %+v vs %+v", a, b)
	}

	// Replace semantics: a rewrite drops affected rows the new record lacks.
	rewritten := batchVuln(batched.ID, pkg+"-moved", now.Add(time.Second))
	if err := store.UpsertBatch(ctx, []osv.Vulnerability{rewritten}); err != nil {
		t.Fatal(err)
	}
	recs, _ = store.FindAffecting(ctx, "npm", pkg)
	if !slices.Equal(idsOf(recs), []string{single.ID}) {
		t.Errorf("old affected rows survived the rewrite: %v", idsOf(recs))
	}
	recs, _ = store.FindAffecting(ctx, "npm", pkg+"-moved")
	if !slices.Equal(idsOf(recs), []string{batched.ID}) {
		t.Errorf("new affected rows missing: %v", idsOf(recs))
	}
}

func TestStore_UpsertBatch_IdempotentAndDuplicates(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	pkg := "batch-dup-" + runSuffix
	id := "GHSA-dup-" + runSuffix
	other := "GHSA-dup2-" + runSuffix
	now := time.Now().Truncate(time.Microsecond)

	older := batchVuln(id, pkg+"-old", now)
	newer := batchVuln(id, pkg, now.Add(time.Minute))
	batch := []osv.Vulnerability{newer, batchVuln(other, pkg, now), older}

	for i := 0; i < 2; i++ {
		if err := store.UpsertBatch(ctx, batch); err != nil {
			t.Fatalf("UpsertBatch run %d: %v", i, err)
		}
	}
	recs, err := store.FindAffecting(ctx, "npm", pkg)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{id, other}
	slices.Sort(want)
	if !slices.Equal(idsOf(recs), want) {
		t.Errorf("got %v, want %v (no duplicated affected rows)", idsOf(recs), want)
	}
	if recs, _ := store.FindAffecting(ctx, "npm", pkg+"-old"); len(recs) != 0 {
		t.Errorf("the older duplicate won: %v", idsOf(recs))
	}

	if err := store.UpsertBatch(ctx, nil); err != nil {
		t.Errorf("empty batch: %v", err)
	}
}

func TestStore_UpsertBatch_SplitsLargeInput(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	pkg := "batch-split-" + runSuffix
	now := time.Now().Truncate(time.Microsecond)

	// Exceeds both the record cap and, with the padding, the byte cap.
	pad := make([]byte, 20_000)
	for i := range pad {
		pad[i] = 'x'
	}
	vs := make([]osv.Vulnerability, 700)
	for i := range vs {
		vs[i] = batchVuln(fmt.Sprintf("GHSA-split-%s-%04d", runSuffix, i), pkg, now)
		vs[i].Raw = []byte(`{"pad":"` + string(pad) + `"}`)
	}
	if err := store.UpsertBatch(ctx, vs); err != nil {
		t.Fatalf("UpsertBatch: %v", err)
	}
	recs, err := store.FindAffecting(ctx, "npm", pkg)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != len(vs) {
		t.Fatalf("got %d records, want %d", len(recs), len(vs))
	}
}

func TestStore_UpsertBatch_ConcurrentOverlapDoesNotDeadlock(t *testing.T) {
	store := connectAndMigrate(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	now := time.Now().Truncate(time.Microsecond)

	const n = 200
	build := func(reverse bool) []osv.Vulnerability {
		vs := make([]osv.Vulnerability, n)
		for i := range vs {
			vs[i] = batchVuln(fmt.Sprintf("GHSA-conc-%s-%04d", runSuffix, i), "conc-"+runSuffix, now)
		}
		if reverse {
			slices.Reverse(vs)
		}
		return vs
	}

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(reverse bool) {
			defer wg.Done()
			for round := 0; round < 5; round++ {
				if err := store.UpsertBatch(ctx, build(reverse)); err != nil {
					errs <- err
					return
				}
			}
		}(w%2 == 1)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent UpsertBatch: %v", err)
	}
	recs, err := store.FindAffecting(ctx, "npm", "conc-"+runSuffix)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != n {
		t.Errorf("got %d records, want %d (no duplicated affected rows)", len(recs), n)
	}
}

func TestStore_UpsertBatch_SingleConnectionPool(t *testing.T) {
	_, database := connectDB(t)
	database.SetMaxOpenConns(1)
	store := osvpg.New(database)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := time.Now().Truncate(time.Microsecond)

	vs := make([]osv.Vulnerability, 50)
	for i := range vs {
		vs[i] = batchVuln(fmt.Sprintf("GHSA-one-%s-%03d", runSuffix, i), "one-"+runSuffix, now)
	}
	if err := store.UpsertBatch(ctx, vs); err != nil {
		t.Fatalf("UpsertBatch on a one-connection pool: %v", err)
	}
	if recs, err := store.FindAffecting(ctx, "npm", "one-"+runSuffix); err != nil || len(recs) != len(vs) {
		t.Fatalf("got %d records, err %v", len(recs), err)
	}
}

func TestStore_EnableEcosystem(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	eco := "npm-enable-" + runSuffix

	changed, err := store.EnableEcosystem(ctx, eco, "npm")
	if err != nil || !changed {
		t.Fatalf("first enable: changed=%v err=%v", changed, err)
	}
	// A freshly inserted row must be readable (its cursor is not -infinity).
	state, ok, err := store.GetSyncState(ctx, eco)
	if err != nil || !ok {
		t.Fatalf("GetSyncState after enable: ok=%v err=%v", ok, err)
	}
	if !state.Enabled || state.KurraEcosystem != "npm" || !state.ModifiedCursor.IsZero() ||
		state.BootstrapFailures != 0 || !state.LastCheckedAt.IsZero() {
		t.Errorf("fresh state = %+v", state)
	}

	cursor := time.Now().Add(-time.Hour).Truncate(time.Microsecond)
	if err := store.RecordSync(ctx, eco, osv.SyncProgress{ModifiedCursor: &cursor}); err != nil {
		t.Fatal(err)
	}
	changed, err = store.EnableEcosystem(ctx, eco, "npm")
	if err != nil || changed {
		t.Fatalf("second enable: changed=%v err=%v", changed, err)
	}
	state, _, _ = store.GetSyncState(ctx, eco)
	if !state.ModifiedCursor.Equal(cursor) {
		t.Errorf("cursor = %v, want %v untouched", state.ModifiedCursor, cursor)
	}

	// Re-enabling a disabled ecosystem is a change and keeps the cursor.
	if changed, err := store.DisableEcosystem(ctx, eco); err != nil || !changed {
		t.Fatalf("disable: changed=%v err=%v", changed, err)
	}
	if changed, err := store.EnableEcosystem(ctx, eco, "npm"); err != nil || !changed {
		t.Fatalf("re-enable: changed=%v err=%v", changed, err)
	}
	state, _, _ = store.GetSyncState(ctx, eco)
	if !state.Enabled || !state.ModifiedCursor.Equal(cursor) {
		t.Errorf("after re-enable = %+v", state)
	}
}

func TestStore_EnableEcosystem_ConcurrentCallersSeeOneChange(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	eco := "npm-enable-conc-" + runSuffix

	var changes atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			changed, err := store.EnableEcosystem(ctx, eco, "npm")
			if err != nil {
				t.Errorf("EnableEcosystem: %v", err)
			}
			if changed {
				changes.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := changes.Load(); got != 1 {
		t.Errorf("%d callers saw a change, want exactly 1", got)
	}
}

func TestStore_DisableAndRecordSync_TouchOnlyTheirFields(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	eco := "npm-fields-" + runSuffix
	base := time.Now().Add(-48 * time.Hour).Truncate(time.Microsecond)

	if changed, err := store.DisableEcosystem(ctx, eco); err != nil || changed {
		t.Fatalf("disable of an unknown ecosystem: changed=%v err=%v", changed, err)
	}
	if err := store.RecordSync(ctx, eco, osv.SyncProgress{LastFullSyncAt: &base}); err == nil {
		t.Fatal("RecordSync on an unknown ecosystem succeeded")
	}
	if err := store.RecordSync(ctx, eco, osv.SyncProgress{}); err != nil {
		t.Fatalf("empty RecordSync: %v", err)
	}

	if _, err := store.EnableEcosystem(ctx, eco, "npm"); err != nil {
		t.Fatal(err)
	}
	failures := 3
	attempted := base.Add(time.Minute)
	err := store.RecordSync(ctx, eco, osv.SyncProgress{
		LastFullSyncAt:       &base,
		LastDeltaSyncAt:      &base,
		ModifiedCursor:       &base,
		LastCheckedAt:        &base,
		BootstrapAttemptedAt: &attempted,
		BootstrapFailures:    &failures,
	})
	if err != nil {
		t.Fatal(err)
	}

	if changed, err := store.DisableEcosystem(ctx, eco); err != nil || !changed {
		t.Fatalf("disable: changed=%v err=%v", changed, err)
	}
	state, _, _ := store.GetSyncState(ctx, eco)
	if state.Enabled || state.KurraEcosystem != "npm" || !state.LastFullSyncAt.Equal(base) ||
		!state.ModifiedCursor.Equal(base) || state.BootstrapFailures != 3 ||
		!state.BootstrapAttemptedAt.Equal(attempted) {
		t.Errorf("disable touched other fields: %+v", state)
	}
	if changed, _ := store.DisableEcosystem(ctx, eco); changed {
		t.Error("second disable reported a change")
	}

	// A RecordSync racing a disable must not bring the ecosystem back.
	later := base.Add(time.Hour)
	if err := store.RecordSync(ctx, eco, osv.SyncProgress{LastDeltaSyncAt: &later}); err != nil {
		t.Fatal(err)
	}
	state, _, _ = store.GetSyncState(ctx, eco)
	if state.Enabled {
		t.Error("RecordSync resurrected a disabled ecosystem")
	}
	if !state.LastDeltaSyncAt.Equal(later) || !state.LastFullSyncAt.Equal(base) {
		t.Errorf("RecordSync touched the wrong fields: %+v", state)
	}
}

func TestStore_RecordSync_Monotonic(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	eco := "npm-mono-" + runSuffix
	hi := time.Now().Truncate(time.Microsecond)
	lo := hi.Add(-time.Hour)

	if _, err := store.EnableEcosystem(ctx, eco, "npm"); err != nil {
		t.Fatal(err)
	}
	all := func(t time.Time) osv.SyncProgress {
		return osv.SyncProgress{LastFullSyncAt: &t, LastDeltaSyncAt: &t, ModifiedCursor: &t, LastCheckedAt: &t}
	}
	if err := store.RecordSync(ctx, eco, all(hi)); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordSync(ctx, eco, all(lo)); err != nil {
		t.Fatal(err)
	}
	state, _, _ := store.GetSyncState(ctx, eco)
	for name, got := range map[string]time.Time{
		"full": state.LastFullSyncAt, "delta": state.LastDeltaSyncAt,
		"cursor": state.ModifiedCursor, "checked": state.LastCheckedAt,
	} {
		if !got.Equal(hi) {
			t.Errorf("%s moved backwards: %v, want %v", name, got, hi)
		}
	}

	// A success resets the bootstrap bookkeeping explicitly.
	failures, attempted := 4, hi
	if err := store.RecordSync(ctx, eco, osv.SyncProgress{BootstrapFailures: &failures, BootstrapAttemptedAt: &attempted}); err != nil {
		t.Fatal(err)
	}
	zero, none := 0, time.Time{}
	if err := store.RecordSync(ctx, eco, osv.SyncProgress{BootstrapFailures: &zero, BootstrapAttemptedAt: &none}); err != nil {
		t.Fatal(err)
	}
	state, _, _ = store.GetSyncState(ctx, eco)
	if state.BootstrapFailures != 0 || !state.BootstrapAttemptedAt.IsZero() {
		t.Errorf("bootstrap bookkeeping not reset: %+v", state)
	}
}

func TestStore_SetSyncState_RoundTripsProgressFields(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	eco := "npm-roundtrip-" + runSuffix
	now := time.Now().Truncate(time.Microsecond)

	want := osv.SyncState{
		Enabled: true, KurraEcosystem: "npm", ModifiedCursor: now,
		LastCheckedAt: now, BootstrapAttemptedAt: now, BootstrapFailures: 2,
	}
	if err := store.SetSyncState(ctx, eco, want); err != nil {
		t.Fatal(err)
	}
	got, _, err := store.GetSyncState(ctx, eco)
	if err != nil {
		t.Fatal(err)
	}
	if !got.LastCheckedAt.Equal(now) || !got.BootstrapAttemptedAt.Equal(now) || got.BootstrapFailures != 2 {
		t.Errorf("got %+v", got)
	}
}
