package postgres_test

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
	advisorypg "github.com/kurra-dev/kurra/internal/advisory/postgres"
	"github.com/kurra-dev/kurra/internal/db"
)

// jsonEqual compares two JSON documents structurally — a jsonb column
// re-serializes on round-trip (whitespace, key order), so byte-for-byte
// comparison against what was written isn't meaningful here.
func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var av, bv any
	if err := json.Unmarshal(a, &av); err != nil {
		t.Fatalf("unmarshal a: %v", err)
	}
	if err := json.Unmarshal(b, &bv); err != nil {
		t.Fatalf("unmarshal b: %v", err)
	}
	return reflect.DeepEqual(av, bv)
}

// connectAndMigrate mirrors internal/catalog/postgres's helper of the
// same name — KURRA_TEST_DATABASE_URL unset self-skips, matching every
// other internal/*/postgres package's Postgres-backed tests.
func connectAndMigrate(t *testing.T) *advisorypg.Store {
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

	return advisorypg.New(database)
}

// uniqueName gives each test its own package name so parallel/repeated
// runs against a shared dev-db never collide on npm_advisory_cache's
// primary key.
func uniqueName(t *testing.T) string {
	t.Helper()
	return "kurra-test-pkg-" + t.Name()
}

func TestStore_GetMiss(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()

	_, ok, err := store.Get(ctx, advisory.EcosystemNPM, uniqueName(t), "1.0.0")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if ok {
		t.Fatalf("expected a miss for a never-cached package")
	}
}

func TestStore_SetThenGet(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	name := uniqueName(t)

	checkedAt := time.Now().Truncate(time.Microsecond)
	advisories := json.RawMessage(`[{"id":1,"severity":"high"}]`)

	if err := store.Set(ctx, advisory.EcosystemNPM, name, "1.0.0", advisories, checkedAt); err != nil {
		t.Fatalf("Set: %v", err)
	}

	entry, ok, err := store.Get(ctx, advisory.EcosystemNPM, name, "1.0.0")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatalf("expected a hit after Set")
	}
	if !jsonEqual(t, entry.Advisories, advisories) {
		t.Errorf("Advisories = %s, want %s", entry.Advisories, advisories)
	}
	if !entry.CheckedAt.Equal(checkedAt) {
		t.Errorf("CheckedAt = %v, want %v", entry.CheckedAt, checkedAt)
	}
}

func TestStore_SetUpserts(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	name := uniqueName(t)

	first := time.Now().Add(-time.Hour).Truncate(time.Microsecond)
	if err := store.Set(ctx, advisory.EcosystemNPM, name, "1.0.0", json.RawMessage(`[]`), first); err != nil {
		t.Fatalf("Set (1st): %v", err)
	}

	second := time.Now().Truncate(time.Microsecond)
	advisories := json.RawMessage(`[{"id":99,"severity":"critical"}]`)
	if err := store.Set(ctx, advisory.EcosystemNPM, name, "1.0.0", advisories, second); err != nil {
		t.Fatalf("Set (2nd): %v", err)
	}

	entry, ok, err := store.Get(ctx, advisory.EcosystemNPM, name, "1.0.0")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatalf("expected a hit")
	}
	if !jsonEqual(t, entry.Advisories, advisories) {
		t.Errorf("Advisories = %s, want %s (upsert should overwrite)", entry.Advisories, advisories)
	}
	if !entry.CheckedAt.Equal(second) {
		t.Errorf("CheckedAt = %v, want %v (upsert should refresh checked_at)", entry.CheckedAt, second)
	}
}

func TestStore_DistinctVersionsDoNotCollide(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	name := uniqueName(t)

	if err := store.Set(ctx, advisory.EcosystemNPM, name, "1.0.0", json.RawMessage(`[{"id":1}]`), time.Now()); err != nil {
		t.Fatalf("Set v1: %v", err)
	}
	if err := store.Set(ctx, advisory.EcosystemNPM, name, "2.0.0", json.RawMessage(`[{"id":2}]`), time.Now()); err != nil {
		t.Fatalf("Set v2: %v", err)
	}

	v1, ok, err := store.Get(ctx, advisory.EcosystemNPM, name, "1.0.0")
	if err != nil || !ok {
		t.Fatalf("Get v1: ok=%v err=%v", ok, err)
	}
	v2, ok, err := store.Get(ctx, advisory.EcosystemNPM, name, "2.0.0")
	if err != nil || !ok {
		t.Fatalf("Get v2: ok=%v err=%v", ok, err)
	}
	if string(v1.Advisories) == string(v2.Advisories) {
		t.Fatalf("expected distinct versions to hold distinct rows, both got %s", v1.Advisories)
	}
}
