package postgres_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	telemetrypg "github.com/kurra-dev/kurra/internal/telemetry/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/uptrace/bun"
)

// connect mirrors every other internal/*/postgres package's own helper
// of the same shape — KURRA_TEST_DATABASE_URL unset self-skips.
func connect(t *testing.T) *bun.DB {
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
	return database
}

func TestStore_GetOrCreate_PersistsAcrossCalls(t *testing.T) {
	database := connect(t)
	store := telemetrypg.New(database)

	first, err := store.GetOrCreate(t.Context())
	if err != nil {
		t.Fatalf("GetOrCreate (1st): %v", err)
	}
	if first.InstanceID == "" {
		t.Fatal("expected a non-empty InstanceID")
	}

	second, err := store.GetOrCreate(t.Context())
	if err != nil {
		t.Fatalf("GetOrCreate (2nd): %v", err)
	}
	if second.InstanceID != first.InstanceID {
		t.Fatalf("expected the same InstanceID across calls (simulating HA replicas sharing one row), got %q then %q", first.InstanceID, second.InstanceID)
	}
}

func TestStore_RecordCheckIn_Persists(t *testing.T) {
	database := connect(t)
	store := telemetrypg.New(database)

	if _, err := store.GetOrCreate(t.Context()); err != nil {
		t.Fatalf("GetOrCreate: %v", err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	if err := store.RecordCheckIn(t.Context(), at); err != nil {
		t.Fatalf("RecordCheckIn: %v", err)
	}
	got, err := store.GetOrCreate(t.Context())
	if err != nil {
		t.Fatalf("GetOrCreate after RecordCheckIn: %v", err)
	}
	if !got.LastCheckInAt.Equal(at) {
		t.Fatalf("LastCheckInAt = %v, want %v", got.LastCheckInAt, at)
	}
}

// TestStore_GetOrCreate_ConcurrentCallsAgree is the actual HA race this
// table exists to resolve: N "replicas" calling GetOrCreate at once must
// all converge on one InstanceID, not each mint their own.
func TestStore_GetOrCreate_ConcurrentCallsAgree(t *testing.T) {
	database := connect(t)
	store := telemetrypg.New(database)

	const n = 10
	results := make(chan string, n)
	for range n {
		go func() {
			state, err := store.GetOrCreate(t.Context())
			if err != nil {
				t.Error(err)
				results <- ""
				return
			}
			results <- state.InstanceID
		}()
	}

	first := <-results
	for range n - 1 {
		id := <-results
		if id != first {
			t.Fatalf("expected every concurrent GetOrCreate to agree on one InstanceID, got %q and %q", first, id)
		}
	}
}

func TestCountsSource_Counts(t *testing.T) {
	database := connect(t)
	rbacStore := rbacpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	orgStore := orgpg.New(database)
	source := telemetrypg.NewCountsSource(database, tenancyStore)

	before, err := source.Counts(t.Context())
	if err != nil {
		t.Fatalf("Counts (before): %v", err)
	}

	organization, err := orgStore.CreateOrganization(t.Context(), "Telemetry Counts Test")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(t.Context(), organization.ID, "Telemetry Counts Tenant", uniqueSlug(t)+"-tenant")
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	if _, err := registriespg.New(database, "").Create(t.Context(), registries.Registry{
		TenantID: tenant.ID, Ecosystem: ecosystem.NPM, Kind: registries.KindMirror,
		Slug: "counted", DisplayName: "counted", UpstreamURL: "https://registry.example.test",
	}); err != nil {
		t.Fatalf("Create mirror registry: %v", err)
	}

	after, err := source.Counts(t.Context())
	if err != nil {
		t.Fatalf("Counts (after): %v", err)
	}

	// Other packages create rows in the shared database concurrently, so the
	// counts can only be asserted to have grown by at least what this test added.
	if after.OrganizationCount < before.OrganizationCount+1 {
		t.Errorf("OrganizationCount = %d, want at least %d", after.OrganizationCount, before.OrganizationCount+1)
	}
	if after.TenantCount < before.TenantCount+1 {
		t.Errorf("TenantCount = %d, want at least %d", after.TenantCount, before.TenantCount+1)
	}
	if after.UpstreamCount < before.UpstreamCount+1 {
		t.Errorf("UpstreamCount = %d, want at least %d", after.UpstreamCount, before.UpstreamCount+1)
	}
}

func uniqueSlug(t *testing.T) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("read random bytes: %v", err)
	}
	// A fixed t.Name()-based slug collides with organizations_slug_active_key
	// on a second run against a dev-db that never resets between runs —
	// random suffix avoids that instead of relying on cleanup ordering.
	return "telemetry-counts-test-" + hex.EncodeToString(b)
}
