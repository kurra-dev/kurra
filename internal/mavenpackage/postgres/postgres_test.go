package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	mavenpackagepg "github.com/kurra-dev/kurra/internal/mavenpackage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// connectAndMigrate returns a store over a migrated database and a fresh
// tenant. KURRA_TEST_DATABASE_URL unset self-skips.
func connectAndMigrate(t *testing.T) (*mavenpackagepg.Store, string) {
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
	slug := "maven-pkg-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return mavenpackagepg.New(database), tenant.ID
}

const testJarPath = "com/acme/foo/1.0.0/foo-1.0.0.jar"

func testFile() mavenpackage.File {
	return mavenpackage.File{Path: testJarPath, ContentDigest: "d", SHA1: "s", MD5: "m", SizeBytes: 1}
}

// A failed store releases the claim with nothing committed, so a retry of
// the same path succeeds; a duplicate never calls store.
func TestStore_PutFile_StoreCallbackIsTheClaim(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	_, _, err := store.PutFile(ctx, tenantID, "com.acme", "foo", "1.0.0", testFile(), func(context.Context) error { return errWrite })
	if !errors.Is(err, errWrite) {
		t.Fatalf("PutFile with failing store: err = %v, want %v", err, errWrite)
	}
	if _, err := store.GetPackage(ctx, tenantID, "com.acme", "foo"); !errors.Is(err, mavenpackage.ErrNotFound) {
		t.Fatalf("GetPackage after rolled-back deploy: err = %v, want ErrNotFound", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := store.PutFile(ctx, tenantID, "com.acme", "foo", "1.0.0", testFile(), countingStore); err != nil {
		t.Fatalf("retry PutFile: %v", err)
	}
	if _, _, err := store.PutFile(ctx, tenantID, "com.acme", "foo", "1.0.0", testFile(), countingStore); !errors.Is(err, mavenpackage.ErrFileExists) {
		t.Fatalf("duplicate PutFile: err = %v, want ErrFileExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}
