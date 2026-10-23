package tenantpurge_test

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/tenantpurge"
)

// A purge against the real stores: the request marks, the job deletes the
// objects and then the tenant with everything that references it, and only the
// audit trail is left.
func TestPurgeAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatal(err)
	}
	tenants := tenancypg.New(database, rbacpg.New(database))
	regs := registriespg.New(database, registries.BaseDomain("registry.example.com"))

	o, err := orgpg.New(database).CreateOrganization(ctx, "Purge e2e")
	if err != nil {
		t.Fatal(err)
	}
	slug := "purge-e2e-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tn, err := tenants.CreateTenant(ctx, o.ID, "Doomed", slug)
	if err != nil {
		t.Fatal(err)
	}
	other, err := tenants.CreateTenant(ctx, o.ID, "Bystander", slug+"-other")
	if err != nil {
		t.Fatal(err)
	}
	mk := func(tenantID string, eco ecosystem.Ecosystem) registries.Registry {
		r, err := regs.Create(ctx, registries.Registry{
			TenantID: tenantID, Ecosystem: eco, Kind: registries.KindMirror,
			Slug: "r" + strconv.FormatInt(time.Now().UnixNano(), 36), DisplayName: "r", UpstreamURL: "https://upstream.example.com",
		})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	live := mk(tn.ID, registries.NPM)
	gone := mk(tn.ID, registries.PyPI)
	if _, err := regs.Remove(ctx, tn.ID, gone.ID); err != nil {
		t.Fatal(err)
	}
	bystander := mk(other.ID, registries.NPM)

	blobs := memstore.New()
	for _, k := range []string{live.ID + "/a", live.ID + "/b/c", gone.ID + "/a", bystander.ID + "/a"} {
		if _, err := blobs.Put(ctx, k, strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := database.NewRaw(`INSERT INTO audit_events (tenant_id, organization_id, action) VALUES (?, ?, 'tenant.delete')`, tn.ID, o.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	purger := tenantpurge.Purger{
		Store: tenants, Registries: regs,
		Content: func(context.Context, string) (storage.Store, error) { return blobs, nil },
	}
	job := &tenantpurge.Job{Source: tenants, Purger: purger}

	// A live tenant is never marked; a removed one is.
	if _, err := purger.Begin(ctx, tn); err == nil {
		t.Fatal("a live tenant was marked for purging")
	}
	if err := tenants.DeleteTenant(ctx, tn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := purger.Begin(ctx, tn); err != nil {
		t.Fatal(err)
	}
	// The mark alone deletes nothing.
	if ok, _ := blobs.Exists(ctx, live.ID+"/a"); !ok {
		t.Fatal("Begin deleted content")
	}

	res, err := job.Run(ctx)
	if err != nil || res.Purged < 1 {
		t.Fatalf("Run = %+v, %v", res, err)
	}

	for _, k := range []string{live.ID + "/a", live.ID + "/b/c", gone.ID + "/a"} {
		if ok, _ := blobs.Exists(ctx, k); ok {
			t.Errorf("%s survived the purge", k)
		}
	}
	if ok, _ := blobs.Exists(ctx, bystander.ID+"/a"); !ok {
		t.Error("another tenant's object was deleted")
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := database.NewRaw(q, args...).Scan(ctx, &n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT (SELECT count(*) FROM tenants WHERE id = ?) + (SELECT count(*) FROM registries WHERE tenant_id = ?)`, tn.ID, tn.ID); n != 0 {
		t.Errorf("%d tenant or registry rows survived", n)
	}
	if n := count(`SELECT count(*) FROM registries WHERE tenant_id = ?`, other.ID); n != 1 {
		t.Errorf("the other tenant has %d registries, want 1", n)
	}
	if n := count(`SELECT count(*) FROM audit_events WHERE tenant_id = ?`, tn.ID); n != 1 {
		t.Errorf("%d audit events survived, want 1", n)
	}
	if _, err := tenants.CreateTenant(ctx, o.ID, "Reborn", slug); err != nil {
		t.Errorf("the slug was not freed: %v", err)
	}
	if _, err := tenants.GetTenant(ctx, other.ID); err != nil {
		t.Errorf("another tenant is gone: %v", err)
	}
}
