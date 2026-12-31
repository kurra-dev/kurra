package postgres_test

import (
	"context"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/minage"
	minagepg "github.com/kurra-dev/kurra/internal/minage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// connect self-skips without KURRA_TEST_DATABASE_URL, like every other
// Postgres-backed test. It returns the store and two real tenants:
// minage_release_times.tenant_id is a foreign key.
func connect(t *testing.T) (store *minagepg.Store, tenantA, tenantB string) {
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

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenants := tenancypg.New(database, rbacpg.New(database))
	slug := strconv.FormatInt(time.Now().UnixNano(), 36)
	a, err := tenants.CreateTenant(ctx, organization.ID, "A", "minage-a-"+slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	b, err := tenants.CreateTenant(ctx, organization.ID, "B", "minage-b-"+slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return minagepg.New(database), a.ID, b.ID
}

func TestStore_PutManyThenGet(t *testing.T) {
	store, tenant, _ := connect(t)
	ctx := context.Background()
	k := minage.Key{TenantID: tenant, RegistryID: "r1", Ecosystem: "npm", Name: "left-pad"}
	released := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	if err := store.PutMany(ctx, k, map[string]time.Time{"1.2.0": released.AddDate(-1, 0, 0), "1.3.0": released}); err != nil {
		t.Fatalf("PutMany: %v", err)
	}
	k.Version = "1.3.0"
	got, ok, err := store.Get(ctx, k)
	if err != nil || !ok || !got.ReleasedAt.Equal(released) {
		t.Fatalf("Get = %v, %v, %v; want %v", got, ok, err, released)
	}
	if time.Since(got.FirstSeen) > time.Minute || got.FirstSeen.After(time.Now().Add(time.Minute)) {
		t.Fatalf("first seen = %v, want about now by the database clock", got.FirstSeen)
	}
	k.Version = "9.9.9"
	if _, ok, err := store.Get(ctx, k); err != nil || ok {
		t.Fatalf("Get of an unknown version = ok %v, err %v", ok, err)
	}
}

func TestStore_PutManyOverwrites(t *testing.T) {
	store, tenant, _ := connect(t)
	ctx := context.Background()
	k := minage.Key{TenantID: tenant, Ecosystem: "npm", Name: "a", Version: "1.0.0"}
	first := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	second := first.AddDate(0, 1, 0)

	for _, at := range []time.Time{first, second} {
		if err := store.PutMany(ctx, k, map[string]time.Time{"1.0.0": at}); err != nil {
			t.Fatalf("PutMany: %v", err)
		}
	}
	if got, _, _ := store.Get(ctx, k); !got.ReleasedAt.Equal(second) {
		t.Fatalf("an upstream correction must overwrite: got %v, want %v", got.ReleasedAt, second)
	}
}

// The first insert decides when a version was first seen; rewriting what the
// upstream states never moves it.
func TestStore_FirstSeenNotMovedByRewrite(t *testing.T) {
	store, tenant, _ := connect(t)
	ctx := context.Background()
	k := minage.Key{TenantID: tenant, RegistryID: "r1", Ecosystem: "go", Name: "example.com/m", Version: "v1.0.0"}
	at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

	if err := store.PutMany(ctx, k, map[string]time.Time{"v1.0.0": at}); err != nil {
		t.Fatal(err)
	}
	first, _, _ := store.Get(ctx, k)
	time.Sleep(20 * time.Millisecond)
	if err := store.PutMany(ctx, k, map[string]time.Time{"v1.0.0": at.AddDate(1, 0, 0)}); err != nil {
		t.Fatal(err)
	}
	second, _, _ := store.Get(ctx, k)
	if !second.FirstSeen.Equal(first.FirstSeen) {
		t.Fatalf("first seen moved from %v to %v", first.FirstSeen, second.FirstSeen)
	}
	if !second.ReleasedAt.Equal(at.AddDate(1, 0, 0)) {
		t.Fatalf("released at = %v, want the rewrite", second.ReleasedAt)
	}
}

// Writers upserting the same set of versions at once neither deadlock nor
// move a row's first-seen time once a later writer has rewritten it.
func TestStore_ConcurrentWritersKeepTheFirstInsert(t *testing.T) {
	store, tenant, _ := connect(t)
	ctx := context.Background()
	k := minage.Key{TenantID: tenant, RegistryID: "r1", Ecosystem: "go", Name: "example.com/race"}
	times := map[string]time.Time{}
	for i := range 50 {
		times["v1.0."+strconv.Itoa(i)] = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := store.PutMany(ctx, k, times); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	before := map[string]time.Time{}
	for v := range times {
		k.Version = v
		got, ok, _ := store.Get(ctx, k)
		if !ok {
			t.Fatalf("%s missing", v)
		}
		before[v] = got.FirstSeen
	}
	time.Sleep(20 * time.Millisecond)
	if err := store.PutMany(ctx, k, times); err != nil {
		t.Fatal(err)
	}
	for v, was := range before {
		k.Version = v
		if got, _, _ := store.Get(ctx, k); !got.FirstSeen.Equal(was) {
			t.Fatalf("%s first seen moved from %v to %v", v, was, got.FirstSeen)
		}
	}
}

func TestStore_LowerFirstSeenOnlyLowers(t *testing.T) {
	store, tenant, _ := connect(t)
	ctx := context.Background()
	k := minage.Key{TenantID: tenant, RegistryID: "r1", Ecosystem: "go", Name: "example.com/m", Version: "v1.0.0"}
	if err := store.PutMany(ctx, k, map[string]time.Time{"v1.0.0": time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	seen, _, _ := store.Get(ctx, k)

	earlier := seen.FirstSeen.Add(-48 * time.Hour)
	if err := store.LowerFirstSeen(ctx, k, earlier); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := store.Get(ctx, k); !got.FirstSeen.Equal(earlier) {
		t.Fatalf("first seen = %v, want it lowered to %v", got.FirstSeen, earlier)
	}
	if err := store.LowerFirstSeen(ctx, k, earlier.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := store.Get(ctx, k); !got.FirstSeen.Equal(earlier) {
		t.Fatalf("first seen = %v, a later time must not raise it", got.FirstSeen)
	}
	other := k
	other.Version = "v9.9.9"
	if err := store.LowerFirstSeen(ctx, other, earlier); err != nil {
		t.Fatalf("lowering a version with no row: %v", err)
	}
	if _, ok, _ := store.Get(ctx, other); ok {
		t.Fatal("lowering must not create a row")
	}
}

func TestStore_ForgetIsScopedToTheRegistry(t *testing.T) {
	store, tenantA, tenantB := connect(t)
	ctx := context.Background()
	at := time.Date(2026, 2, 3, 0, 0, 0, 0, time.UTC)
	keys := map[string]minage.Key{
		"target":           {TenantID: tenantA, RegistryID: "r1", Ecosystem: "go", Name: "a"},
		"another registry": {TenantID: tenantA, RegistryID: "r2", Ecosystem: "go", Name: "a"},
		"another tenant":   {TenantID: tenantB, RegistryID: "r1", Ecosystem: "go", Name: "a"},
	}
	for _, k := range keys {
		if err := store.PutMany(ctx, k, map[string]time.Time{"v1.0.0": at, "v1.1.0": at}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Forget(ctx, tenantA, "r1"); err != nil {
		t.Fatal(err)
	}
	for name, k := range keys {
		k.Version = "v1.1.0"
		_, ok, _ := store.Get(ctx, k)
		if want := name != "target"; ok != want {
			t.Errorf("%s: present = %v, want %v", name, ok, want)
		}
	}
}

func TestStore_IsScopedByTenantAndRegistry(t *testing.T) {
	store, tenantA, tenantB := connect(t)
	ctx := context.Background()
	at := time.Date(2026, 2, 3, 0, 0, 0, 0, time.UTC)
	k := minage.Key{TenantID: tenantA, RegistryID: "r1", Ecosystem: "npm", Name: "a"}
	if err := store.PutMany(ctx, k, map[string]time.Time{"1.0.0": at}); err != nil {
		t.Fatal(err)
	}

	for name, other := range map[string]minage.Key{
		"another tenant":    {TenantID: tenantB, RegistryID: "r1", Ecosystem: "npm", Name: "a", Version: "1.0.0"},
		"another registry":  {TenantID: tenantA, RegistryID: "r2", Ecosystem: "npm", Name: "a", Version: "1.0.0"},
		"another ecosystem": {TenantID: tenantA, RegistryID: "r1", Ecosystem: "pypi", Name: "a", Version: "1.0.0"},
	} {
		if _, ok, _ := store.Get(ctx, other); ok {
			t.Errorf("%s must not see the row", name)
		}
	}
}

func TestStore_PutManyBatches(t *testing.T) {
	store, tenant, _ := connect(t)
	ctx := context.Background()
	times := make(map[string]time.Time, 2500)
	base := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 2500 {
		times["1.0."+strconv.Itoa(i)] = base.Add(time.Duration(i) * time.Hour)
	}
	k := minage.Key{TenantID: tenant, Ecosystem: "npm", Name: "big"}
	if err := store.PutMany(ctx, k, times); err != nil {
		t.Fatalf("PutMany: %v", err)
	}
	k.Version = "1.0.2499"
	if got, ok, _ := store.Get(ctx, k); !ok || !got.ReleasedAt.Equal(times["1.0.2499"]) {
		t.Fatalf("last row of the last batch = %v, %v", got, ok)
	}
}
