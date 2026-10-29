package postgres_test

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/usage"
	usagepg "github.com/kurra-dev/kurra/internal/usage/postgres"
)

// newStoreAndTenant connects to the test database (skipping without
// KURRA_TEST_DATABASE_URL), migrates it and creates a throwaway tenant for
// the usage rows, which reference a real tenant.
func newStoreAndTenant(t *testing.T) (*usagepg.Store, string) {
	t.Helper()
	_, store, tenantID := newDBStoreAndTenant(t)
	return store, tenantID
}

// newDBStoreAndTenant is newStoreAndTenant that also returns the database.
func newDBStoreAndTenant(t *testing.T) (*bun.DB, *usagepg.Store, string) {
	t.Helper()
	return newDBStoreAndTenantIn(t, "")
}

// newDBStoreAndTenantIn is newDBStoreAndTenant with every session in
// timeZone, or the server's default when it is empty.
func newDBStoreAndTenantIn(t *testing.T, timeZone string) (*bun.DB, *usagepg.Store, string) {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	if timeZone != "" {
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatalf("parse KURRA_TEST_DATABASE_URL: %v", err)
		}
		q := u.Query()
		q.Set("TimeZone", timeZone)
		u.RawQuery = q.Encode()
		dsn = u.String()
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
	slug := "tenant-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Team", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return database, usagepg.New(database), tenant.ID
}

func countersFor(t *testing.T, store *usagepg.Store, tenantID, ecosystem string) usage.Counters {
	t.Helper()
	all, err := store.TenantUsage(context.Background(), tenantID)
	if err != nil {
		t.Fatalf("TenantUsage: %v", err)
	}
	for _, c := range all {
		if c.Ecosystem == ecosystem {
			return c
		}
	}
	t.Fatalf("no usage for ecosystem %q in %+v", ecosystem, all)
	return usage.Counters{}
}

// A redirect counts as a request and a redirected byte count, never as bytes
// kurra served; a request is the reverse; TenantUsage reads both back.
func TestRecordRedirectAndRequest_KeepBytesApart(t *testing.T) {
	store, tenantID := newStoreAndTenant(t)
	ctx := context.Background()

	if err := store.RecordRedirect(ctx, tenantID, "npm", 1000, true); err != nil {
		t.Fatalf("RecordRedirect: %v", err)
	}
	got := countersFor(t, store, tenantID, "npm")
	want := usage.Counters{Ecosystem: "npm", RequestCount: 1, CacheHitCount: 1, BytesServed: 0, BytesRedirected: 1000}
	if got != want {
		t.Fatalf("after one redirect: %+v, want %+v", got, want)
	}

	if err := store.RecordRequest(ctx, tenantID, "npm", 300, false); err != nil {
		t.Fatalf("RecordRequest: %v", err)
	}
	got = countersFor(t, store, tenantID, "npm")
	want = usage.Counters{Ecosystem: "npm", RequestCount: 2, CacheHitCount: 1, BytesServed: 300, BytesRedirected: 1000}
	if got != want {
		t.Fatalf("after a redirect and a request: %+v, want %+v", got, want)
	}

	// Further records of both kinds keep adding to the same day's row.
	if err := store.RecordRedirect(ctx, tenantID, "npm", 24, false); err != nil {
		t.Fatalf("RecordRedirect: %v", err)
	}
	if err := store.RecordRequest(ctx, tenantID, "npm", 6, true); err != nil {
		t.Fatalf("RecordRequest: %v", err)
	}
	got = countersFor(t, store, tenantID, "npm")
	want = usage.Counters{Ecosystem: "npm", RequestCount: 4, CacheHitCount: 2, BytesServed: 306, BytesRedirected: 1024}
	if got != want {
		t.Fatalf("after four records: %+v, want %+v", got, want)
	}
}

// Each ecosystem has its own counters, in ecosystem order.
func TestTenantUsage_ReportsPerEcosystemForOneTenant(t *testing.T) {
	store, tenantID := newStoreAndTenant(t)
	ctx := context.Background()

	if err := store.RecordRedirect(ctx, tenantID, "pypi", 50, true); err != nil {
		t.Fatalf("RecordRedirect: %v", err)
	}
	if err := store.RecordRequest(ctx, tenantID, "maven", 70, true); err != nil {
		t.Fatalf("RecordRequest: %v", err)
	}

	all, err := store.TenantUsage(ctx, tenantID)
	if err != nil {
		t.Fatalf("TenantUsage: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("TenantUsage = %+v, want one entry per ecosystem used", all)
	}
	// Ordered by ecosystem.
	if want := (usage.Counters{Ecosystem: "maven", RequestCount: 1, CacheHitCount: 1, BytesServed: 70}); all[0] != want {
		t.Fatalf("maven = %+v, want %+v", all[0], want)
	}
	if want := (usage.Counters{Ecosystem: "pypi", RequestCount: 1, CacheHitCount: 1, BytesRedirected: 50}); all[1] != want {
		t.Fatalf("pypi = %+v, want %+v", all[1], want)
	}
}
