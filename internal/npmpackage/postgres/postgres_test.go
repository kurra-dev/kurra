package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	npmpackagepg "github.com/kurra-dev/kurra/internal/npmpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// connectAndMigrate mirrors provenance/postgres's helper of the same name —
// KURRA_TEST_DATABASE_URL unset self-skips.
func connectAndMigrate(t *testing.T) (*npmpackagepg.Store, string) {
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
	slug := "npm-pkg-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return npmpackagepg.New(database), tenant.ID
}

func testVersion(version string) npmpackage.Version {
	return npmpackage.Version{Version: version, Manifest: map[string]any{}, ContentDigest: "d", Shasum: "s", Integrity: "i", SizeBytes: 1}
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
	if _, err := store.GetPackage(ctx, tenantID, "left-pad"); !errors.Is(err, npmpackage.ErrNotFound) {
		t.Fatalf("GetPackage after rolled-back publish: err = %v, want ErrNotFound", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := store.PublishVersion(ctx, tenantID, "left-pad", testVersion("1.0.0"), countingStore); err != nil {
		t.Fatalf("retry PublishVersion: %v", err)
	}
	if _, _, err := store.PublishVersion(ctx, tenantID, "left-pad", testVersion("1.0.0"), countingStore); !errors.Is(err, npmpackage.ErrVersionExists) {
		t.Fatalf("duplicate PublishVersion: err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}

// HostedNames reports only this tenant's own package rows.
func TestStore_HostedNames(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()

	noop := func(context.Context) error { return nil }
	if _, _, err := store.PublishVersion(ctx, tenantID, "@acme/secret", testVersion("1.0.0"), noop); err != nil {
		t.Fatalf("PublishVersion: %v", err)
	}

	got, err := store.HostedNames(ctx, tenantID, []string{"@acme/secret", "lodash"})
	if err != nil {
		t.Fatalf("HostedNames: %v", err)
	}
	if len(got) != 1 || !got["@acme/secret"] {
		t.Fatalf("HostedNames = %v, want only @acme/secret", got)
	}

	other, err := store.HostedNames(ctx, "00000000-0000-0000-0000-000000000000", []string{"@acme/secret"})
	if err != nil {
		t.Fatalf("HostedNames other tenant: %v", err)
	}
	if len(other) != 0 {
		t.Fatalf("HostedNames for another tenant = %v, want none", other)
	}
}
