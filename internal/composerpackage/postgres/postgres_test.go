package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/composerpackage"
	composerpackagepg "github.com/kurra-dev/kurra/internal/composerpackage/postgres"
	"github.com/kurra-dev/kurra/internal/composerupstream"
	composerupstreampg "github.com/kurra-dev/kurra/internal/composerupstream/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// connectAndMigrate mirrors npmpackage/postgres's helper of the same name,
// plus a published Composer upstream to scope packages to.
// KURRA_TEST_DATABASE_URL unset self-skips.
func connectAndMigrate(t *testing.T) (store *composerpackagepg.Store, tenantID, upstreamID string) {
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
	slug := "composer-pkg-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	up, err := composerupstreampg.New(database).CreateUpstream(ctx, tenant.ID, "Self-hosted", "self-hosted", "https://example.invalid", composerupstream.KindPublished)
	if err != nil {
		t.Fatalf("CreateUpstream: %v", err)
	}
	return composerpackagepg.New(database), tenant.ID, up.ID
}

func testVersion(version string) composerpackage.Version {
	return composerpackage.Version{Version: version, ComposerJSON: map[string]any{"name": "acme/widgets"}, ContentDigest: "d", SizeBytes: 1}
}

// A failed store releases the claim with nothing committed, so a retry of
// the same version succeeds; a duplicate never calls store.
func TestStore_PutVersion_StoreCallbackIsTheClaim(t *testing.T) {
	store, tenantID, upstreamID := connectAndMigrate(t)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	if _, _, err := store.PutVersion(ctx, tenantID, upstreamID, "acme", "widgets", testVersion("1.0.0"), func(context.Context) error { return errWrite }); !errors.Is(err, errWrite) {
		t.Fatalf("PutVersion with failing store: err = %v, want %v", err, errWrite)
	}
	if _, err := store.GetPackage(ctx, tenantID, upstreamID, "acme", "widgets"); !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatalf("GetPackage after rolled-back upload: err = %v, want ErrNotFound", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := store.PutVersion(ctx, tenantID, upstreamID, "acme", "widgets", testVersion("1.0.0"), countingStore); err != nil {
		t.Fatalf("retry PutVersion: %v", err)
	}
	if _, _, err := store.PutVersion(ctx, tenantID, upstreamID, "acme", "widgets", testVersion("1.0.0"), countingStore); !errors.Is(err, composerpackage.ErrVersionExists) {
		t.Fatalf("duplicate PutVersion: err = %v, want ErrVersionExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}

// HostedNames matches "vendor/name" case-insensitively within the tenant
// and keys the result by the name as given.
func TestStore_HostedNames(t *testing.T) {
	store, tenantID, upstreamID := connectAndMigrate(t)
	ctx := context.Background()

	noop := func(context.Context) error { return nil }
	if _, _, err := store.PutVersion(ctx, tenantID, upstreamID, "acme", "widgets", testVersion("1.0.0"), noop); err != nil {
		t.Fatalf("PutVersion: %v", err)
	}

	got, err := store.HostedNames(ctx, tenantID, []string{"Acme/Widgets", "psr/log"})
	if err != nil {
		t.Fatalf("HostedNames: %v", err)
	}
	if len(got) != 1 || !got["Acme/Widgets"] {
		t.Fatalf("HostedNames = %v, want only Acme/Widgets", got)
	}

	other, err := store.HostedNames(ctx, "00000000-0000-0000-0000-000000000000", []string{"acme/widgets"})
	if err != nil {
		t.Fatalf("HostedNames other tenant: %v", err)
	}
	if len(other) != 0 {
		t.Fatalf("HostedNames for another tenant = %v, want none", other)
	}
}
