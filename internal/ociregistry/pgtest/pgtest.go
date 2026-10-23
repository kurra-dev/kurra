// Package pgtest builds the database fixture for tests of the PostgreSQL
// OCI metadata store.
package pgtest

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// Fixture is a fresh tenant with two hosted Docker registries over a migrated
// database.
type Fixture struct {
	DB   *bun.DB
	A, B ociregistry.Scope
}

// New creates the tenant and registries; each call gets its own. An unset
// KURRA_TEST_DATABASE_URL skips the test.
func New(t *testing.T) Fixture {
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
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "oci-test-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regs := registriespg.New(database, "oci.test")
	create := func(slug string) ociregistry.Scope {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenant.ID, Ecosystem: ecosystem.Docker, Kind: registries.KindHosted, Slug: slug, DisplayName: slug})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		return ociregistry.Scope{TenantID: tenant.ID, RegistryID: r.ID}
	}
	return Fixture{DB: database, A: create("ocia-" + suffix), B: create("ocib-" + suffix)}
}
