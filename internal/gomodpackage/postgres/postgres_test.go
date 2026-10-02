package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	gomodpackagepg "github.com/kurra-dev/kurra/internal/gomodpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// connectAndMigrate opens the test database and applies migrations;
// KURRA_TEST_DATABASE_URL unset self-skips.
func connectAndMigrate(t *testing.T) (*gomodpackagepg.Store, string) {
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
	slug := "gomod-pkg-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return gomodpackagepg.New(database), tenant.ID
}

func testVersion(version string) gomodpackage.Version {
	return gomodpackage.Version{Version: version, GoModContent: "module example.com/acme/foo\n", ContentDigest: "d", SizeBytes: 1}
}

// A failed store releases the claim with nothing committed, so a retry of
// the same version succeeds; a duplicate never calls store.
func TestStore_PutVersion_StoreCallbackIsTheClaim(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	_, _, err := store.PutVersion(ctx, tenantID, "example.com/acme/foo", testVersion("v1.0.0"), func(context.Context) error { return errWrite })
	if !errors.Is(err, errWrite) {
		t.Fatalf("PutVersion with failing store: err = %v, want %v", err, errWrite)
	}
	if _, err := store.GetPackage(ctx, tenantID, "example.com/acme/foo"); !errors.Is(err, gomodpackage.ErrNotFound) {
		t.Fatalf("GetPackage after rolled-back upload: err = %v, want ErrNotFound", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := store.PutVersion(ctx, tenantID, "example.com/acme/foo", testVersion("v1.0.0"), countingStore); err != nil {
		t.Fatalf("retry PutVersion: %v", err)
	}
	if _, _, err := store.PutVersion(ctx, tenantID, "example.com/acme/foo", testVersion("v1.0.0"), countingStore); !errors.Is(err, gomodpackage.ErrVersionExists) {
		t.Fatalf("duplicate PutVersion: err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}
