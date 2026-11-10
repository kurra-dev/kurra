package postgres_test

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"testing"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/audit"
	auditpg "github.com/kurra-dev/kurra/internal/audit/postgres"
	"github.com/kurra-dev/kurra/internal/db"
)

// connectAndMigrate is this file's own shared setup — same connect/
// migrate boilerplate every other test in this package repeats, factored
// out here since the hash-chain tests need it several times over.
func connectAndMigrate(t *testing.T) *bun.DB {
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
	return database
}

// TestLoggerRecord_StructuredMetadataVerifies: metadata holding a struct,
// ints, a typed list and a request origin, written through the Logger,
// still verifies after its jsonb read-back.
func TestLoggerRecord_StructuredMetadataVerifies(t *testing.T) {
	database := connectAndMigrate(t)
	store := auditpg.New(database)
	logger := audit.NewLogger(slog.New(slog.DiscardHandler), store)
	ctx := audit.WithRequestOrigin(context.Background(), "203.0.113.7", "curl/8.0")
	tenantID := uniqueID("tenant")

	type rateLimit struct {
		RPS   float64 `json:"requests_per_second"`
		Burst int     `json:"burst"`
	}
	ch := audit.Changes{}
	ch.Set("upstream_rate_limit", nil, rateLimit{RPS: 2.5, Burst: 10})
	ch.Set("retention_days", 30, 7)
	meta := ch.Apply(map[string]any{"versions": []string{"1.0.0", "1.1.0"}, "count": int64(1) << 40})
	if err := logger.Record(ctx, audit.Event{TenantID: tenantID, Actor: "user-1", Action: "walk.meta", Metadata: meta}); err != nil {
		t.Fatalf("Record: %v", err)
	}

	result, err := store.VerifyChain(context.Background(), tenantID, "")
	if err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	if !result.OK() || result.RowsChecked != 1 {
		t.Fatalf("chain did not verify clean: %+v", result)
	}
}

// TestStoreRecord_HashChain_LinksSequentialRows proves the basic
// write-path contract: sequential Records for the same tenant chain
// prev_hash -> hash correctly, VerifyChain reports the chain OK, and
// every row is counted as chained (none unchained/legacy).
func TestStoreRecord_HashChain_LinksSequentialRows(t *testing.T) {
	database := connectAndMigrate(t)
	store := auditpg.New(database)
	ctx := context.Background()
	tenantID := uniqueID("tenant")

	for i := range 3 {
		e := audit.Event{TenantID: tenantID, Actor: "user-1", Action: "walk.seq", Detail: uniqueID("row")}
		if err := store.Record(ctx, e); err != nil {
			t.Fatalf("Record %d: %v", i, err)
		}
	}

	result, err := store.VerifyChain(ctx, tenantID, "")
	if err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	if !result.OK() {
		t.Fatalf("chain did not verify clean: %+v", result)
	}
	if result.RowsChecked != 3 {
		t.Fatalf("RowsChecked = %d, want 3: %+v", result.RowsChecked, result)
	}
	if result.RowsUnchained != 0 {
		t.Fatalf("RowsUnchained = %d, want 0 (every row here is freshly chained): %+v", result.RowsUnchained, result)
	}
}

// TestStoreRecord_HashChain_SeparateChains proves tenant-scoped,
// organization-scoped, and system-level (neither set) events each start
// their own independent chain — none of the three should see the
// others' rows, and each chain's first row has prev_hash "".
func TestStoreRecord_HashChain_SeparateChains(t *testing.T) {
	database := connectAndMigrate(t)
	store := auditpg.New(database)
	ctx := context.Background()
	tenantID := uniqueID("tenant")
	orgID := uniqueID("org")

	if err := store.Record(ctx, audit.Event{TenantID: tenantID, Actor: "u1", Action: "chain.tenant"}); err != nil {
		t.Fatalf("Record tenant event: %v", err)
	}
	if err := store.Record(ctx, audit.Event{OrganizationID: orgID, Actor: "u2", Action: "chain.org"}); err != nil {
		t.Fatalf("Record org event: %v", err)
	}
	if err := store.Record(ctx, audit.Event{Actor: "system", Action: uniqueID("chain.system")}); err != nil {
		t.Fatalf("Record system event: %v", err)
	}

	tenantResult, err := store.VerifyChain(ctx, tenantID, "")
	if err != nil || !tenantResult.OK() || tenantResult.RowsChecked != 1 {
		t.Fatalf("tenant chain = %+v, err = %v, want exactly 1 clean row", tenantResult, err)
	}
	orgResult, err := store.VerifyChain(ctx, "", orgID)
	if err != nil || !orgResult.OK() || orgResult.RowsChecked != 1 {
		t.Fatalf("org chain = %+v, err = %v, want exactly 1 clean row", orgResult, err)
	}
	// The system chain (tenant_id="" AND organization_id="") is shared
	// across every system-level event ever recorded against this dev
	// database by any test — assert it's at least non-empty and clean,
	// not an exact count.
	systemResult, err := store.VerifyChain(ctx, "", "")
	if err != nil || !systemResult.OK() || systemResult.RowsChecked < 1 {
		t.Fatalf("system chain = %+v, err = %v, want at least 1 clean row", systemResult, err)
	}
}

// TestStoreRecord_HashChain_ConcurrentWritesSameChain_NoFork is the
// actual proof for the concurrency protocol Record's own doc argues
// for: a naive "SELECT ... FOR UPDATE on the current last row" can't
// block a concurrent transaction about to INSERT a brand-new row (there
// is nothing yet to lock), letting two writers fork the chain. The
// transaction-scoped advisory lock this store actually uses has no such
// gap. Fire many concurrent Records at the exact same tenant chain and
// confirm the result is still one single, unbroken, correctly-ordered
// chain — not just that every write individually succeeded.
func TestStoreRecord_HashChain_ConcurrentWritesSameChain_NoFork(t *testing.T) {
	database := connectAndMigrate(t)
	store := auditpg.New(database)
	ctx := context.Background()
	tenantID := uniqueID("tenant")

	const n = 20
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = store.Record(ctx, audit.Event{TenantID: tenantID, Actor: "concurrent", Action: "chain.concurrent", Detail: uniqueID("row")})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Record %d: %v", i, err)
		}
	}

	result, err := store.VerifyChain(ctx, tenantID, "")
	if err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	if !result.OK() {
		t.Fatalf("chain forked or was otherwise corrupted under concurrent writers: %+v", result)
	}
	if result.RowsChecked != n {
		t.Fatalf("RowsChecked = %d, want %d", result.RowsChecked, n)
	}
}

// TestVerifyChain_DetectsDirectInsertTamper simulates a write that
// bypassed Store.Record entirely (e.g. direct DB access) rather than
// going through the app's own hashing — inserting a row with a
// plausible-looking but wrong hash. VerifyChain must catch it.
func TestVerifyChain_DetectsDirectInsertTamper(t *testing.T) {
	database := connectAndMigrate(t)
	store := auditpg.New(database)
	ctx := context.Background()
	tenantID := uniqueID("tenant")

	if err := store.Record(ctx, audit.Event{TenantID: tenantID, Actor: "u1", Action: "chain.legit"}); err != nil {
		t.Fatalf("Record: %v", err)
	}

	// A row that claims to chain correctly (right prev_hash) but whose
	// hash doesn't actually match its own content — exactly what a
	// direct INSERT bypassing Record's own hashing would produce.
	_, err := database.ExecContext(ctx,
		`INSERT INTO audit_events (tenant_id, actor, action, seq, prev_hash, hash)
		 SELECT tenant_id, 'attacker', 'chain.forged', nextval('audit_events_seq_seq'), hash, 'not-a-real-hash'
		 FROM audit_events WHERE tenant_id = ? ORDER BY seq DESC LIMIT 1`, tenantID)
	if err != nil {
		t.Fatalf("simulate direct-insert tamper: %v", err)
	}

	result, err := store.VerifyChain(ctx, tenantID, "")
	if err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	if result.OK() {
		t.Fatal("expected VerifyChain to catch the forged row, got a clean result")
	}
}

// TestVerifyChain_DetectsUpdateTamper goes further than a forged
// INSERT: it proves VerifyChain also catches a genuine UPDATE of an
// existing, previously-legitimate row's content — the actual threat
// audit_events' insert-only trigger exists to make hard, not just
// inconvenient. Getting past the trigger at all requires disabling it
// first (ALTER TABLE ... DISABLE TRIGGER), which needs table-owner
// privileges — this test uses that same escape hatch deliberately, to
// prove the hash chain still catches tampering even by someone who
// already has that level of access, which the trigger alone doesn't
// defend against.
func TestVerifyChain_DetectsUpdateTamper(t *testing.T) {
	database := connectAndMigrate(t)
	store := auditpg.New(database)
	ctx := context.Background()
	tenantID := uniqueID("tenant")

	if err := store.Record(ctx, audit.Event{TenantID: tenantID, Actor: "u1", Action: "chain.original", Detail: "original detail"}); err != nil {
		t.Fatalf("Record: %v", err)
	}

	if _, err := database.ExecContext(ctx, "ALTER TABLE audit_events DISABLE TRIGGER audit_events_immutable"); err != nil {
		t.Fatalf("disable trigger: %v", err)
	}
	defer func() {
		if _, err := database.ExecContext(ctx, "ALTER TABLE audit_events ENABLE TRIGGER audit_events_immutable"); err != nil {
			t.Fatalf("re-enable trigger: %v", err)
		}
	}()
	if _, err := database.ExecContext(ctx,
		"UPDATE audit_events SET detail = 'tampered detail' WHERE tenant_id = ?", tenantID); err != nil {
		t.Fatalf("simulate update tamper: %v", err)
	}

	result, err := store.VerifyChain(ctx, tenantID, "")
	if err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	if result.OK() {
		t.Fatal("expected VerifyChain to catch the tampered detail, got a clean result")
	}
}
