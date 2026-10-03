package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	rpmpackagepg "github.com/kurra-dev/kurra/internal/rpmpackage/postgres"
	"github.com/kurra-dev/kurra/internal/rpmupstream"
	rpmupstreampg "github.com/kurra-dev/kurra/internal/rpmupstream/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// connectAndMigrate mirrors composerpackage/postgres's helper of the same
// name, plus a published RPM upstream to scope packages to.
// KURRA_TEST_DATABASE_URL unset self-skips.
func connectAndMigrate(t *testing.T) (store *rpmpackagepg.Store, tenantID, upstreamID string) {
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
	slug := "rpm-pkg-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	up, err := rpmupstreampg.New(database).CreateUpstream(ctx, tenant.ID, "Self-hosted", slug, "https://example.invalid", rpmupstream.KindPublished)
	if err != nil {
		t.Fatalf("CreateUpstream: %v", err)
	}
	return rpmpackagepg.New(database), tenant.ID, up.ID
}

func testPackage(epoch int) rpmpackage.Package {
	return rpmpackage.Package{Name: "kurra-test", Epoch: epoch, Version: "1.0.0", Release: "1", Arch: "noarch", ContentDigest: "d", SizeBytes: 1}
}

// A failed store releases the claim with nothing committed, so a retry of
// the same NEVRA succeeds; a duplicate, also one differing only in epoch
// (same .rpm path and blob key), never calls store.
func TestStore_PutPackage_StoreCallbackIsTheClaim(t *testing.T) {
	store, tenantID, upstreamID := connectAndMigrate(t)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	if _, err := store.PutPackage(ctx, tenantID, upstreamID, testPackage(0), func(context.Context) error { return errWrite }); !errors.Is(err, errWrite) {
		t.Fatalf("PutPackage with failing store: err = %v, want %v", err, errWrite)
	}
	if _, err := store.GetPackage(ctx, tenantID, upstreamID, "kurra-test", "1.0.0", "1", "noarch"); !errors.Is(err, rpmpackage.ErrNotFound) {
		t.Fatalf("GetPackage after rolled-back upload: err = %v, want ErrNotFound", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, err := store.PutPackage(ctx, tenantID, upstreamID, testPackage(0), countingStore); err != nil {
		t.Fatalf("retry PutPackage: %v", err)
	}
	for _, epoch := range []int{0, 1} {
		if _, err := store.PutPackage(ctx, tenantID, upstreamID, testPackage(epoch), countingStore); !errors.Is(err, rpmpackage.ErrPackageExists) {
			t.Fatalf("duplicate PutPackage (epoch %d): err = %v, want ErrPackageExists", epoch, err)
		}
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (a duplicate must not reach store)", calls)
	}
}

// Concurrent uploads that differ only in epoch pass the NEVRA unique
// constraint but share a blob key: exactly one may reach store.
func TestStore_PutPackage_ConcurrentEpochVariants_OneClaim(t *testing.T) {
	store, tenantID, upstreamID := connectAndMigrate(t)
	ctx := context.Background()
	const n = 8

	var calls atomic.Int32
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = store.PutPackage(ctx, tenantID, upstreamID, testPackage(i), func(context.Context) error {
				calls.Add(1)
				time.Sleep(10 * time.Millisecond)
				return nil
			})
		}()
	}
	close(start)
	wg.Wait()

	ok := 0
	for i, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, rpmpackage.ErrPackageExists):
		default:
			t.Fatalf("upload %d: err = %v, want nil or ErrPackageExists", i, err)
		}
	}
	if ok != 1 || calls.Load() != 1 {
		t.Fatalf("succeeded = %d, store calls = %d, want 1 and 1", ok, calls.Load())
	}
}
