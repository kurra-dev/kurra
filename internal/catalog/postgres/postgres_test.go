package postgres_test

import (
	"context"
	"os"
	"slices"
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
	organization, err := orgStore.CreateOrganization(ctx, "Acme")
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
	// A row recorded with no version has nothing to check and is not listed.
	seedCached(t, store, tenantA, ecosystem, "busboy", "")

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

// TestListTenantsForVersion_ExactMatchAcrossTenants confirms
// ListTenantsForVersion's whole point: two tenants caching the exact same
// (npm, lodash, 4.17.4) both come back with no duplicates, a third tenant
// caching a different version of the same package is excluded, and a
// fourth tenant caching an unrelated package is excluded too.
func TestListTenantsForVersion_ExactMatchAcrossTenants(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	tenantA := newTenant(t, orgStore, tenancyStore)
	tenantB := newTenant(t, orgStore, tenancyStore)
	tenantC := newTenant(t, orgStore, tenancyStore)
	tenantD := newTenant(t, orgStore, tenancyStore)

	// Unique ecosystem string: isolates this test's fixture from any
	// pre-existing "npm" rows in a dogfooded dev-db, same reasoning as
	// TestListDistinctVersions_CollapsesAcrossTenants.
	ecosystem := "npm-" + uniqueSlug("eco")

	seedCached(t, store, tenantA, ecosystem, "lodash", "4.17.4")
	seedCached(t, store, tenantB, ecosystem, "lodash", "4.17.4")
	seedCached(t, store, tenantC, ecosystem, "lodash", "4.17.21") // different version
	seedCached(t, store, tenantD, ecosystem, "left-pad", "1.3.0") // different package

	page, err := store.ListTenantsForVersion(ctx, ecosystem, "lodash", "4.17.4", catalog.DistinctVersionFilter{})
	if err != nil {
		t.Fatalf("ListTenantsForVersion: %v", err)
	}
	if page.HasMore {
		t.Fatalf("ListTenantsForVersion: got HasMore=true, want false (fixture fits in one page)")
	}

	got := map[string]int{}
	for _, id := range page.TenantIDs {
		got[id]++
	}
	if len(got) != 2 {
		t.Fatalf("ListTenantsForVersion: got %d distinct tenants %+v, want exactly 2", len(got), page.TenantIDs)
	}
	for _, want := range []string{tenantA, tenantB} {
		if got[want] != 1 {
			t.Fatalf("ListTenantsForVersion: tenant %s seen %d times, want exactly 1 (got=%+v)", want, got[want], page.TenantIDs)
		}
	}
	for _, unwanted := range []string{tenantC, tenantD} {
		if got[unwanted] != 0 {
			t.Fatalf("ListTenantsForVersion: unrelated tenant %s leaked into results %+v", unwanted, page.TenantIDs)
		}
	}
}

// TestListTenantsForVersion_Pagination confirms the keyset cursor
// round-trips across multiple small-page calls and recovers the full
// tenant set with no duplicates or gaps, the same guarantee
// List/ListPackages/ListVersions/ListDistinctVersions already give.
func TestListTenantsForVersion_Pagination(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	ecosystem := "npm-pg-" + uniqueSlug("eco") // isolate from any other test's rows sharing "npm"

	const numTenants = 5
	tenantIDs := make([]string, numTenants)
	for i := 0; i < numTenants; i++ {
		tenantIDs[i] = newTenant(t, orgStore, tenancyStore)
		seedCached(t, store, tenantIDs[i], ecosystem, "widget", "1.0.0")
	}
	// A different version cached under one more tenant — must never
	// surface in the (ecosystem, widget, 1.0.0) result.
	otherTenant := newTenant(t, orgStore, tenancyStore)
	seedCached(t, store, otherTenant, ecosystem, "widget", "2.0.0")

	seen := map[string]int{}
	cursor := ""
	pages := 0
	for {
		page, err := store.ListTenantsForVersion(ctx, ecosystem, "widget", "1.0.0", catalog.DistinctVersionFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("ListTenantsForVersion (cursor=%q): %v", cursor, err)
		}
		pages++
		if pages > 10 {
			t.Fatalf("ListTenantsForVersion: paginated more than 10 times, something's not terminating")
		}
		for _, id := range page.TenantIDs {
			seen[id]++
		}
		if !page.HasMore {
			if page.NextCursor != "" {
				t.Fatalf("ListTenantsForVersion: HasMore=false but NextCursor=%q, want empty", page.NextCursor)
			}
			break
		}
		if page.NextCursor == "" {
			t.Fatalf("ListTenantsForVersion: HasMore=true but NextCursor is empty")
		}
		cursor = page.NextCursor
	}

	if pages < 2 {
		t.Fatalf("ListTenantsForVersion: got %d page(s) with Limit=2 and %d tenants, want more than 1 page", pages, numTenants)
	}
	if len(seen) != numTenants {
		t.Fatalf("ListTenantsForVersion: recovered %d tenants across %d pages, want %d (seen=%+v)", len(seen), pages, numTenants, seen)
	}
	for _, id := range tenantIDs {
		if seen[id] != 1 {
			t.Fatalf("ListTenantsForVersion: tenant %s seen %d times across pages, want exactly 1", id, seen[id])
		}
	}
	if seen[otherTenant] != 0 {
		t.Fatalf("ListTenantsForVersion: tenant %s caching a different version leaked into results", otherTenant)
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

// TestListPackages_OmitsRowsWithoutAName: a mirrored index file is cached
// with no package name and must not show up as an unopenable package.
func TestListPackages_OmitsRowsWithoutAName(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	tenantID := newTenant(t, orgStore, tenancyStore)
	ecosystem := "apt-" + uniqueSlug("eco")

	seedCached(t, store, tenantID, ecosystem, "curl", "7.88.1")
	seedCached(t, store, tenantID, ecosystem, "", "")

	page, err := store.ListPackages(context.Background(), tenantID, catalog.ListFilter{Ecosystem: ecosystem})
	if err != nil {
		t.Fatalf("ListPackages: %v", err)
	}
	if len(page.Records) != 1 || page.Records[0].Name != "curl" {
		t.Fatalf("ListPackages = %+v, want only curl", page.Records)
	}
}

// TestListPackages_HostedFilter: a hosted registry's files are filed under
// their ecosystem's id with the hosted suffix, and Hosted narrows the listing to
// them (true), to the mirrors' (false), or leaves both (nil).
func TestListPackages_HostedFilter(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	tenantID := newTenant(t, orgStore, tenancyStore)
	mirror := "npm-" + uniqueSlug("eco")
	hosted := catalog.HostedEcosystem(mirror)

	seedCached(t, store, tenantID, mirror, "from-a-mirror", "1.0.0")
	seedCached(t, store, tenantID, hosted, "from-a-hosted-registry", "1.0.0")
	seedCached(t, store, tenantID, mirror, "in-both", "1.0.0")
	seedCached(t, store, tenantID, hosted, "in-both", "2.0.0")

	yes, no := true, false
	for _, tc := range []struct {
		name string
		only *bool
		want []string
	}{
		{"both", nil, []string{mirror + "/from-a-mirror", mirror + "/in-both", hosted + "/from-a-hosted-registry", hosted + "/in-both"}},
		{"hosted only", &yes, []string{hosted + "/from-a-hosted-registry", hosted + "/in-both"}},
		{"mirrors only", &no, []string{mirror + "/from-a-mirror", mirror + "/in-both"}},
	} {
		page, err := store.ListPackages(context.Background(), tenantID, catalog.ListFilter{
			Ecosystem: mirror + "," + hosted, Hosted: tc.only,
		})
		if err != nil {
			t.Fatalf("%s: ListPackages: %v", tc.name, err)
		}
		var got []string
		for _, r := range page.Records {
			got = append(got, r.Ecosystem+"/"+r.Name)
		}
		slices.Sort(got)
		slices.Sort(tc.want)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestListDistinctDistroVersions_CarriesSourceAndRelease: the listing reports
// each cached version with the source package its file stated and the OSV
// release of the mirror that cached it.
func TestListDistinctDistroVersions_CarriesSourceAndRelease(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenantID := newTenant(t, orgStore, tenancyStore)
	ecosystem := "apt-" + uniqueSlug("eco")

	art := registry.Artifact{
		Ecosystem: ecosystem, Name: "libperl5.36", Version: "1:5.36.0-7",
		Path: "pool/main/p/perl/libperl5.36_5.36.0-7_amd64.deb", CatalogSource: "perl",
	}
	if err := store.RecordCache(ctx, tenantID, tenantID+"/libperl", art, 1, "a", "b", "c"); err != nil {
		t.Fatal(err)
	}

	page, err := store.ListDistinctDistroVersions(ctx, ecosystem, catalog.DistinctVersionFilter{})
	if err != nil {
		t.Fatalf("ListDistinctDistroVersions: %v", err)
	}
	if len(page.Versions) != 1 {
		t.Fatalf("got %+v, want one version", page.Versions)
	}
	got := page.Versions[0]
	if got.Name != "libperl5.36" || got.Version != "1:5.36.0-7" || got.SourceName != "perl" || got.SamplePath != art.Path {
		t.Errorf("got %+v", got)
	}
	// No registry recorded: no release to report.
	if len(got.Releases) != 0 {
		t.Errorf("Releases = %v, want none for a row with no mirror", got.Releases)
	}
}
