package postgres_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/osv"
	osvpg "github.com/kurra-dev/kurra/internal/osv/postgres"
)

// runSuffix disambiguates test data across repeated runs against the
// same persistent dev-db (unlike a throwaway CI database, a local
// dev-db's rows survive between `go test` invocations) — t.Name() alone
// (uniqueID's approach elsewhere in this file) is enough to avoid
// collisions *within* one run, but TestStore_SyncState specifically
// asserts a miss before any write, which a leftover row from a prior run
// would falsify.
var runSuffix = fmt.Sprintf("%d", time.Now().UnixNano())

// connectAndMigrate mirrors internal/advisory/postgres's helper of the
// same name — KURRA_TEST_DATABASE_URL unset self-skips, matching every
// other internal/*/postgres package's Postgres-backed tests.
func connectAndMigrate(t *testing.T) *osvpg.Store {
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

	return osvpg.New(database)
}

// uniqueID gives each test its own vulnerability id so parallel/repeated
// runs against a shared dev-db never collide on osv_vulnerabilities'
// primary key.
func uniqueID(t *testing.T) string {
	t.Helper()
	return "GHSA-test-" + t.Name()
}

func TestStore_UpsertThenFindAffecting(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	id := uniqueID(t)
	pkgName := "left-pad-" + t.Name()

	v := osv.Vulnerability{
		ID:            id,
		SchemaVersion: "1.6.0",
		Summary:       "Prototype pollution",
		Modified:      time.Now().Truncate(time.Microsecond),
		Severity:      []osv.Severity{{Type: "CVSS_V3", Score: "AV:N/AC:L"}},
		Affected: []osv.Affected{{
			Package:  osv.Package{Ecosystem: "npm", Name: pkgName, Purl: "pkg:npm/" + pkgName},
			Versions: []string{"1.0.0", "1.1.0"},
		}},
		Raw: []byte(`{"id":"` + id + `"}`),
	}

	if err := store.Upsert(ctx, v); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	records, err := store.FindAffecting(ctx, "npm", pkgName)
	if err != nil {
		t.Fatalf("FindAffecting: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}
	if records[0].VulnerabilityID != id {
		t.Errorf("VulnerabilityID = %q, want %q", records[0].VulnerabilityID, id)
	}
	if len(records[0].Severity) != 1 || records[0].Severity[0].Score != "AV:N/AC:L" {
		t.Errorf("Severity = %+v", records[0].Severity)
	}
	if len(records[0].Affected.Versions) != 2 {
		t.Errorf("Versions = %v", records[0].Affected.Versions)
	}

	// A different ecosystem/package must never match.
	if none, err := store.FindAffecting(ctx, "pypi", pkgName); err != nil || len(none) != 0 {
		t.Errorf("FindAffecting(pypi, ...) = %v, %v; want empty, nil", none, err)
	}
}

func TestStore_UpsertReplacesAffected(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	id := uniqueID(t)
	pkgA := "pkg-a-" + t.Name()
	pkgB := "pkg-b-" + t.Name()

	v1 := osv.Vulnerability{
		ID: id, Modified: time.Now(),
		Affected: []osv.Affected{{Package: osv.Package{Ecosystem: "npm", Name: pkgA}}},
		Raw:      []byte(`{}`),
	}
	if err := store.Upsert(ctx, v1); err != nil {
		t.Fatalf("Upsert v1: %v", err)
	}

	// Re-upsert the same id with a different affected package — the old
	// one must be gone, not just supplemented (see Upsert's doc: OSV
	// records are corrected in place, not accumulated).
	v2 := osv.Vulnerability{
		ID: id, Modified: time.Now(),
		Affected: []osv.Affected{{Package: osv.Package{Ecosystem: "npm", Name: pkgB}}},
		Raw:      []byte(`{}`),
	}
	if err := store.Upsert(ctx, v2); err != nil {
		t.Fatalf("Upsert v2: %v", err)
	}

	if records, err := store.FindAffecting(ctx, "npm", pkgA); err != nil || len(records) != 0 {
		t.Errorf("expected pkgA no longer affected, got %v, %v", records, err)
	}
	if records, err := store.FindAffecting(ctx, "npm", pkgB); err != nil || len(records) != 1 {
		t.Errorf("expected pkgB affected exactly once, got %v, %v", records, err)
	}
}

func TestStore_FindAffecting_ExcludesWithdrawn(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	id := uniqueID(t)
	pkgName := "withdrawn-pkg-" + t.Name()

	v := osv.Vulnerability{
		ID:        id,
		Modified:  time.Now(),
		Withdrawn: time.Now(),
		Affected:  []osv.Affected{{Package: osv.Package{Ecosystem: "npm", Name: pkgName}}},
		Raw:       []byte(`{}`),
	}
	if err := store.Upsert(ctx, v); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	records, err := store.FindAffecting(ctx, "npm", pkgName)
	if err != nil {
		t.Fatalf("FindAffecting: %v", err)
	}
	if len(records) != 0 {
		t.Errorf("expected a withdrawn vulnerability to never be returned, got %v", records)
	}
}

func TestStore_SyncState(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	ecosystem := "npm-" + t.Name() + "-" + runSuffix

	if _, ok, err := store.GetSyncState(ctx, ecosystem); err != nil || ok {
		t.Fatalf("expected a miss before any SetSyncState, got ok=%v err=%v", ok, err)
	}

	cursor := time.Now().Truncate(time.Microsecond)
	state := osv.SyncState{
		Enabled:        true,
		KurraEcosystem: "npm",
		ModifiedCursor: cursor,
	}
	if err := store.SetSyncState(ctx, ecosystem, state); err != nil {
		t.Fatalf("SetSyncState: %v", err)
	}

	got, ok, err := store.GetSyncState(ctx, ecosystem)
	if err != nil || !ok {
		t.Fatalf("GetSyncState: ok=%v err=%v", ok, err)
	}
	if !got.Enabled || got.KurraEcosystem != "npm" || !got.ModifiedCursor.Equal(cursor) {
		t.Errorf("GetSyncState = %+v", got)
	}

	enabled, err := store.ListEnabledEcosystems(ctx)
	if err != nil {
		t.Fatalf("ListEnabledEcosystems: %v", err)
	}
	if !slices.Contains(enabled, ecosystem) {
		t.Errorf("ListEnabledEcosystems = %v, want it to contain %q", enabled, ecosystem)
	}

	// Disabling must be reflected in ListEnabledEcosystems, and
	// SetSyncState overwrites in full per its doc — carry the rest
	// through explicitly.
	got.Enabled = false
	if err := store.SetSyncState(ctx, ecosystem, got); err != nil {
		t.Fatalf("SetSyncState (disable): %v", err)
	}
	enabled, err = store.ListEnabledEcosystems(ctx)
	if err != nil {
		t.Fatalf("ListEnabledEcosystems: %v", err)
	}
	if slices.Contains(enabled, ecosystem) {
		t.Errorf("ListEnabledEcosystems = %v, want it to no longer contain %q", enabled, ecosystem)
	}
}
