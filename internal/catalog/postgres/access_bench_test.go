package postgres_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/catalog"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// hotRow connects to the test database and caches one artifact, returning the
// store and that artifact's storage key.
func hotRow(b *testing.B) (*catalogpg.Store, string) {
	b.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		b.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		b.Fatal(err)
	}
	store := catalogpg.New(database)
	org, err := orgpg.New(database).CreateOrganization(ctx, "Bench")
	if err != nil {
		b.Fatal(err)
	}
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, org.ID, "Bench", uniqueSlug("bench"))
	if err != nil {
		b.Fatal(err)
	}
	key := tenant.ID + "/npm/popular/1.0.0"
	art := registry.Artifact{Ecosystem: "npm", Name: "popular", Version: "1.0.0", Path: "popular-1.0.0.tgz"}
	if err := store.RecordCache(ctx, tenant.ID, key, art, 1, "a", "b", "c"); err != nil {
		b.Fatal(err)
	}
	return store, key
}

// What a cache hit used to cost: one UPDATE of the artifact's row, waited for,
// by every concurrent download of it.
func BenchmarkRecordAccess_UpdatePerHit(b *testing.B) {
	store, key := hotRow(b)
	ctx := context.Background()
	b.SetParallelism(8)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := store.RecordAccess(ctx, key); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

// What it costs now: a counter bump in memory, written with the rest every
// few seconds.
func BenchmarkRecordAccess_Batched(b *testing.B) {
	store, key := hotRow(b)
	ctx := context.Background()
	batcher := catalog.NewAccessBatcher(store, 100*time.Millisecond)
	batcher.Start()
	b.SetParallelism(8)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := batcher.RecordAccess(ctx, key); err != nil {
				b.Error(err)
				return
			}
		}
	})
	b.StopTimer()
	batcher.Close(context.Background())
}
