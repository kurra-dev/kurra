package postgres_test

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/catalog"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// connectAndMigrate mirrors internal/tenancy/postgres's helper of the same
// name — KURRA_TEST_DATABASE_URL unset self-skips, matching every other
// internal/*/postgres package's Postgres-backed tests.
func connectAndMigrate(t *testing.T) (*catalogpg.Store, *orgpg.Store, *tenancypg.Store) {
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

	rbacStore := rbacpg.New(database)
	return catalogpg.New(database), orgpg.New(database), tenancypg.New(database, rbacStore)
}

// newTenant creates a throwaway organization+tenant pair for a test —
// cached_artifacts.tenant_id is a NOT NULL FK, so seeding a row requires a
// real tenant to hang it off.
func newTenant(t *testing.T, orgStore *orgpg.Store, tenancyStore *tenancypg.Store) string {
	t.Helper()
	ctx := context.Background()
	organization, err := orgStore.CreateOrganization(ctx, "Acme", uniqueSlug("org"))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Team", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return tenant.ID
}

// seedCached caches one artifact under tenantID with a unique storage key
// derived from all its identifying fields — cached_artifacts.storage_key
// is uniquely indexed, so two rows must never collide even when (tenant,
// ecosystem, name, version) do (as with the cross-tenant lodash fixture
// below).
func seedCached(t *testing.T, store *catalogpg.Store, tenantID, ecosystem, name, version string) {
	t.Helper()
	art := registry.Artifact{
		Ecosystem: ecosystem,
		Name:      name,
		Version:   version,
		Path:      name + "-" + version + ".tgz",
	}
	storageKey := tenantID + "/" + ecosystem + "/" + name + "/" + version
	if err := store.RecordCache(context.Background(), tenantID, storageKey, art, 123, "sha256deadbeef", "sha1deadbeef", "srideadbeef"); err != nil {
		t.Fatalf("RecordCache(%s, %s@%s): %v", tenantID, name, version, err)
	}
}

// TestListDistinctVersions_CollapsesAcrossTenants confirms the whole point
// of ListDistinctVersions: two tenants caching the same npm package@version
// collapse to one row, a second version cached under just one tenant still
// shows up, and a different ecosystem's package is excluded entirely.
//
// The ecosystem name is a unique "npm-<suffix>" rather than a literal
// "npm": this runs against a real dev-db that may already have genuine npm
// rows cached in it (this repo dogfoods kurra itself), and ListFilter's
// ecosystem match is exact, so a synthetic ecosystem string isolates this
// test's fixture from that pre-existing data while exercising the exact
// same query path "npm" would.
func TestListDistinctVersions_CollapsesAcrossTenants(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	tenantA := newTenant(t, orgStore, tenancyStore)
	tenantB := newTenant(t, orgStore, tenancyStore)

	ecosystem := "npm-" + uniqueSlug("eco")
	otherEcosystem := "pypi-" + uniqueSlug("eco")

	seedCached(t, store, tenantA, ecosystem, "lodash", "4.17.4")
	seedCached(t, store, tenantB, ecosystem, "lodash", "4.17.4")
	seedCached(t, store, tenantA, ecosystem, "lodash", "4.17.21")
	seedCached(t, store, tenantB, otherEcosystem, "requests", "2.31.0")

	page, err := store.ListDistinctVersions(ctx, ecosystem, catalog.DistinctVersionFilter{})
	if err != nil {
		t.Fatalf("ListDistinctVersions: %v", err)
	}
	if page.HasMore {
		t.Fatalf("ListDistinctVersions: got HasMore=true, want false (fixture fits in one page)")
	}

	got := map[catalog.DistinctVersion]bool{}
	for _, v := range page.Versions {
		got[v] = true
	}
	want := map[catalog.DistinctVersion]bool{
		{Name: "lodash", Version: "4.17.4"}:  true,
		{Name: "lodash", Version: "4.17.21"}: true,
	}
	if len(got) != len(want) {
		t.Fatalf("ListDistinctVersions: got %d distinct versions %+v, want exactly %+v", len(got), page.Versions, want)
	}
	for v := range want {
		if !got[v] {
			t.Fatalf("ListDistinctVersions: missing %+v in %+v", v, page.Versions)
		}
	}
	for v := range got {
		if v.Name == "requests" {
			t.Fatalf("ListDistinctVersions: other-ecosystem row %+v leaked into results", v)
		}
	}
}

// TestListDistinctVersions_Pagination confirms the keyset cursor round-trips
// across multiple small-page calls and recovers the full distinct set with
// no duplicates or gaps, the same guarantee List/ListPackages/ListVersions
// already give.
func TestListDistinctVersions_Pagination(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	tenantA := newTenant(t, orgStore, tenancyStore)
	tenantB := newTenant(t, orgStore, tenancyStore)

	ecosystem := "npm-pg-" + uniqueSlug("eco") // isolate from any other test's rows sharing "npm"
	versions := []string{"1.0.0", "1.0.1", "1.0.2", "2.0.0", "2.0.1"}
	for _, v := range versions {
		seedCached(t, store, tenantA, ecosystem, "widget", v)
	}
	// Duplicate one pair under a second tenant — must still collapse to
	// one row across pages, not resurface as an extra entry.
	seedCached(t, store, tenantB, ecosystem, "widget", "1.0.0")

	seen := map[catalog.DistinctVersion]int{}
	cursor := ""
	pages := 0
	for {
		page, err := store.ListDistinctVersions(ctx, ecosystem, catalog.DistinctVersionFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("ListDistinctVersions (cursor=%q): %v", cursor, err)
		}
		pages++
		if pages > 10 {
			t.Fatalf("ListDistinctVersions: paginated more than 10 times, something's not terminating")
		}
		for _, v := range page.Versions {
			seen[v]++
		}
		if !page.HasMore {
			if page.NextCursor != "" {
				t.Fatalf("ListDistinctVersions: HasMore=false but NextCursor=%q, want empty", page.NextCursor)
			}
			break
		}
		if page.NextCursor == "" {
			t.Fatalf("ListDistinctVersions: HasMore=true but NextCursor is empty")
		}
		cursor = page.NextCursor
	}

	if pages < 2 {
		t.Fatalf("ListDistinctVersions: got %d page(s) with Limit=2 and %d distinct versions, want more than 1 page", pages, len(versions))
	}
	if len(seen) != len(versions) {
		t.Fatalf("ListDistinctVersions: recovered %d distinct versions across %d pages, want %d (seen=%+v)", len(seen), pages, len(versions), seen)
	}
	for _, v := range versions {
		key := catalog.DistinctVersion{Name: "widget", Version: v}
		if seen[key] != 1 {
			t.Fatalf("ListDistinctVersions: widget@%s seen %d times across pages, want exactly 1 (dup tenant should have collapsed)", v, seen[key])
		}
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
