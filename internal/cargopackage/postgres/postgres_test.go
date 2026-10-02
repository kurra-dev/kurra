package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	cargopackagepg "github.com/kurra-dev/kurra/internal/cargopackage/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// connectAndMigrate connects and migrates; KURRA_TEST_DATABASE_URL unset
// self-skips.
func connectAndMigrate(t *testing.T) (*cargopackagepg.Store, string) {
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
	slug := "cargo-pkg-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return cargopackagepg.New(database), tenant.ID
}

func testVersion(version string) cargopackage.Version {
	return cargopackage.Version{Version: version, Metadata: map[string]any{}, ContentDigest: "d", SizeBytes: 1}
}

// A failed store releases the claim with nothing committed, so a retry of
// the same version succeeds; a duplicate never calls store.
func TestStore_PublishVersion_StoreCallbackIsTheClaim(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	_, _, err := store.PublishVersion(ctx, tenantID, "left-pad", testVersion("1.0.0"), func(context.Context) error { return errWrite })
	if !errors.Is(err, errWrite) {
		t.Fatalf("PublishVersion with failing store: err = %v, want %v", err, errWrite)
	}
	if _, err := store.GetPackage(ctx, tenantID, "left-pad"); !errors.Is(err, cargopackage.ErrNotFound) {
		t.Fatalf("GetPackage after rolled-back publish: err = %v, want ErrNotFound", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := store.PublishVersion(ctx, tenantID, "left-pad", testVersion("1.0.0"), countingStore); err != nil {
		t.Fatalf("retry PublishVersion: %v", err)
	}
	if _, _, err := store.PublishVersion(ctx, tenantID, "left-pad", testVersion("1.0.0"), countingStore); !errors.Is(err, cargopackage.ErrVersionExists) {
		t.Fatalf("duplicate PublishVersion: err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}
