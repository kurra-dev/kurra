package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	pypipackagepg "github.com/kurra-dev/kurra/internal/pypipackage/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// connectAndMigrate mirrors npmpackage/postgres's helper of the same name —
// KURRA_TEST_DATABASE_URL unset self-skips.
func connectAndMigrate(t *testing.T) (*pypipackagepg.Store, string) {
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
	slug := "pypi-pkg-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return pypipackagepg.New(database), tenant.ID
}

func testFile(filename string) pypipackage.File {
	return pypipackage.File{Version: "1.0.0", Filename: filename, FileType: "sdist", Metadata: map[string]any{}, ContentDigest: "d", SizeBytes: 1}
}

// A failed store releases the claim with nothing committed, so a retry of
// the same file succeeds; a duplicate never calls store.
func TestStore_PutFile_StoreCallbackIsTheClaim(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()

	errWrite := errors.New("blob write failed")
	_, _, err := store.PutFile(ctx, tenantID, "my-package", "My-Package", testFile("my-package-1.0.0.tar.gz"), func(context.Context) error { return errWrite })
	if !errors.Is(err, errWrite) {
		t.Fatalf("PutFile with failing store: err = %v, want %v", err, errWrite)
	}
	if _, err := store.GetPackage(ctx, tenantID, "my-package"); !errors.Is(err, pypipackage.ErrNotFound) {
		t.Fatalf("GetPackage after rolled-back upload: err = %v, want ErrNotFound", err)
	}

	calls := 0
	countingStore := func(context.Context) error { calls++; return nil }
	if _, _, err := store.PutFile(ctx, tenantID, "my-package", "My-Package", testFile("my-package-1.0.0.tar.gz"), countingStore); err != nil {
		t.Fatalf("retry PutFile: %v", err)
	}
	if _, _, err := store.PutFile(ctx, tenantID, "my-package", "My-Package", testFile("my-package-1.0.0.tar.gz"), countingStore); !errors.Is(err, pypipackage.ErrFileExists) {
		t.Fatalf("duplicate PutFile: err = %v, want ErrFileExists", err)
	}
	if calls != 1 {
		t.Fatalf("store calls = %d, want 1 (the duplicate must not reach store)", calls)
	}
}
