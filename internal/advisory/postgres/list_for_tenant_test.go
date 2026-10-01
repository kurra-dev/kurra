package postgres_test

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
	advisorypg "github.com/kurra-dev/kurra/internal/advisory/postgres"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// listForTenantFixture wires one *bun.DB to both advisory/postgres.Store
// and catalog/postgres.Store — ListForTenant's whole point is joining
// across both packages' tables, so its test needs both, unlike every
// other test in this package. Returns a real tenant ID (cached_artifacts.
// tenant_id is a NOT NULL FK — see catalog/postgres_test.go's newTenant,
// which this mirrors) and a seedCached helper to cache a row under it.
func listForTenantFixture(t *testing.T) (store *advisorypg.Store, tenantID string, seedCached func(ctx context.Context, ecosystem, name, version string)) {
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

	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database, rbacpg.New(database))
	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Team", uniqueSlugForTenant("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	catalog := catalogpg.New(database)
	// Version is deliberately left empty here, matching real npm traffic
	// exactly (confirmed against a live cached row): npm never sets
	// registry.Artifact.Version on the wire, so cached_artifacts.version
	// is "" for every npm tarball — only Path carries the real version.
	// ListForTenant's join has to match on that Path suffix, not
	// cached_artifacts.version — see Store.ListForTenant's doc.
	seedCached = func(ctx context.Context, ecosystem, name, version string) {
		art := registry.Artifact{Ecosystem: ecosystem, Name: name, Path: name + "-" + version + ".tgz"}
		storageKey := tenant.ID + "/" + ecosystem + "/" + name + "/" + version
		if err := catalog.RecordCache(ctx, tenant.ID, storageKey, art, 1024, "sha256deadbeef", "sha1deadbeef", "sri-deadbeef"); err != nil {
			t.Fatalf("seed cached_artifacts: %v", err)
		}
	}

	return advisorypg.New(database), tenant.ID, seedCached
}

func uniqueSlugForTenant(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func TestStore_ListForTenant_JoinsCachedArtifacts(t *testing.T) {
	store, tenantID, seedCached := listForTenantFixture(t)
	ctx := context.Background()
	name := uniqueName(t)

	// Advisories cached for this package/version, but never actually
	// pulled by this tenant — must not appear in this tenant's list.
	if err := store.Set(ctx, advisory.EcosystemNPM, name, "1.0.0", json.RawMessage(`[{"id":1,"title":"bad","severity":"high","url":"https://example.test/1"}]`), time.Now()); err != nil {
		t.Fatalf("Set: %v", err)
	}

	page, err := store.ListForTenant(ctx, tenantID, advisory.TenantAdvisoryFilter{})
	if err != nil {
		t.Fatalf("ListForTenant: %v", err)
	}
	for _, r := range page.Rows {
		if r.Name == name {
			t.Fatalf("expected %s to be absent for a tenant that never cached it", name)
		}
	}

	// Now the tenant actually has it cached — it should appear.
	seedCached(ctx, advisory.EcosystemNPM, name, "1.0.0")
	page, err = store.ListForTenant(ctx, tenantID, advisory.TenantAdvisoryFilter{})
	if err != nil {
		t.Fatalf("ListForTenant (after cache): %v", err)
	}
	var found *advisory.TenantAdvisoryRow
	for i := range page.Rows {
		if page.Rows[i].Name == name {
			found = &page.Rows[i]
		}
	}
	if found == nil {
		t.Fatalf("expected %s to be present once cached by this tenant", name)
	}
	if found.Ecosystem != advisory.EcosystemNPM || found.Version != "1.0.0" {
		t.Errorf("row = %+v, want ecosystem=%s version=1.0.0", found, advisory.EcosystemNPM)
	}
	if len(advisory.ParseRawAdvisories(found.Entry.Advisories)) != 1 {
		t.Errorf("Advisories = %s, want exactly one advisory", found.Entry.Advisories)
	}
}

func TestStore_ListForTenant_ExcludesCleanVersions(t *testing.T) {
	store, tenantID, seedCached := listForTenantFixture(t)
	ctx := context.Background()
	name := uniqueName(t)

	// A confirmed-clean cached row (empty advisories array) — cached by
	// this tenant, but has nothing to report, so it must not appear.
	if err := store.Set(ctx, advisory.EcosystemNPM, name, "1.0.0", json.RawMessage(`[]`), time.Now()); err != nil {
		t.Fatalf("Set: %v", err)
	}
	seedCached(ctx, advisory.EcosystemNPM, name, "1.0.0")

	page, err := store.ListForTenant(ctx, tenantID, advisory.TenantAdvisoryFilter{})
	if err != nil {
		t.Fatalf("ListForTenant: %v", err)
	}
	for _, r := range page.Rows {
		if r.Name == name {
			t.Fatalf("expected a confirmed-clean version to be excluded, got %+v", r)
		}
	}
}

func TestStore_ListForTenant_MinSeverityFilter(t *testing.T) {
	store, tenantID, seedCached := listForTenantFixture(t)
	ctx := context.Background()
	lowName := uniqueName(t) + "-low"
	highName := uniqueName(t) + "-high"

	if err := store.Set(ctx, advisory.EcosystemNPM, lowName, "1.0.0", json.RawMessage(`[{"id":1,"severity":"low"}]`), time.Now()); err != nil {
		t.Fatalf("Set low: %v", err)
	}
	if err := store.Set(ctx, advisory.EcosystemNPM, highName, "1.0.0", json.RawMessage(`[{"id":2,"severity":"critical"}]`), time.Now()); err != nil {
		t.Fatalf("Set high: %v", err)
	}
	seedCached(ctx, advisory.EcosystemNPM, lowName, "1.0.0")
	seedCached(ctx, advisory.EcosystemNPM, highName, "1.0.0")

	page, err := store.ListForTenant(ctx, tenantID, advisory.TenantAdvisoryFilter{MinSeverity: "high"})
	if err != nil {
		t.Fatalf("ListForTenant: %v", err)
	}
	names := make(map[string]bool)
	for _, r := range page.Rows {
		names[r.Name] = true
	}
	if !names[highName] {
		t.Errorf("expected %s (critical) to pass a min-severity=high filter", highName)
	}
	if names[lowName] {
		t.Errorf("expected %s (low) to be excluded by a min-severity=high filter", lowName)
	}
}

func TestStore_ListForTenant_Pagination(t *testing.T) {
	store, tenantID, seedCached := listForTenantFixture(t)
	ctx := context.Background()
	base := uniqueName(t)

	// Three distinct package names sharing a prefix so nothing else in a
	// shared dev-db can slip into the between-cursor window.
	names := []string{base + "-a", base + "-b", base + "-c"}
	for _, n := range names {
		if err := store.Set(ctx, advisory.EcosystemNPM, n, "1.0.0", json.RawMessage(`[{"id":1,"severity":"moderate"}]`), time.Now()); err != nil {
			t.Fatalf("Set %s: %v", n, err)
		}
		seedCached(ctx, advisory.EcosystemNPM, n, "1.0.0")
	}

	var seen []string
	cursor := ""
	for {
		page, err := store.ListForTenant(ctx, tenantID, advisory.TenantAdvisoryFilter{Ecosystem: advisory.EcosystemNPM, Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatalf("ListForTenant: %v", err)
		}
		for _, r := range page.Rows {
			if len(r.Name) >= len(base) && r.Name[:len(base)] == base {
				seen = append(seen, r.Name)
			}
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
		if cursor == "" {
			t.Fatalf("HasMore true but NextCursor empty")
		}
	}

	if len(seen) != len(names) {
		t.Fatalf("paginated through %d rows, want %d (%v)", len(seen), len(names), seen)
	}
}

func TestStore_ListForTenant_Total(t *testing.T) {
	store, tenantID, seedCached := listForTenantFixture(t)
	ctx := context.Background()
	base := uniqueName(t)
	for _, n := range []string{"-a", "-b", "-c"} {
		if err := store.Set(ctx, advisory.EcosystemNPM, base+n, "1.0.0", json.RawMessage(`[{"id":1,"severity":"high"}]`), time.Now()); err != nil {
			t.Fatalf("Set: %v", err)
		}
		seedCached(ctx, advisory.EcosystemNPM, base+n, "1.0.0")
	}
	// Cached but low severity: counted without a floor, not with one.
	if err := store.Set(ctx, advisory.EcosystemNPM, base+"-low", "1.0.0", json.RawMessage(`[{"id":2,"severity":"low"}]`), time.Now()); err != nil {
		t.Fatalf("Set: %v", err)
	}
	seedCached(ctx, advisory.EcosystemNPM, base+"-low", "1.0.0")

	page, err := store.ListForTenant(ctx, tenantID, advisory.TenantAdvisoryFilter{Limit: 1, WithTotal: true})
	if err != nil {
		t.Fatalf("ListForTenant: %v", err)
	}
	if page.Total == nil || *page.Total != 4 || len(page.Rows) != 1 {
		t.Fatalf("total = %v rows = %d, want 4 and 1", page.Total, len(page.Rows))
	}
	page, err = store.ListForTenant(ctx, tenantID, advisory.TenantAdvisoryFilter{Limit: 1, WithTotal: true, MinSeverity: "high", Cursor: page.NextCursor})
	if err != nil {
		t.Fatalf("ListForTenant: %v", err)
	}
	if page.Total == nil || *page.Total != 3 {
		t.Fatalf("filtered total = %v, want 3 regardless of cursor", page.Total)
	}
	page, _ = store.ListForTenant(ctx, tenantID, advisory.TenantAdvisoryFilter{})
	if page.Total != nil {
		t.Fatalf("total set without WithTotal")
	}
}

func TestStore_ListForTenant_EcosystemsFilter(t *testing.T) {
	store, tenantID, seedCached := listForTenantFixture(t)
	ctx := context.Background()
	base := uniqueName(t)
	byEco := map[string]string{"npm": base + "-n", "pypi": base + "-p", "cargo": base + "-c"}
	for eco, name := range byEco {
		if err := store.Set(ctx, eco, name, "1.0.0", json.RawMessage(`[{"id":1,"severity":"high"}]`), time.Now()); err != nil {
			t.Fatalf("Set %s: %v", eco, err)
		}
		seedCached(ctx, eco, name, "1.0.0")
	}

	list := func(f advisory.TenantAdvisoryFilter) (map[string]bool, *int) {
		f.WithTotal = true
		page, err := store.ListForTenant(ctx, tenantID, f)
		if err != nil {
			t.Fatalf("ListForTenant: %v", err)
		}
		got := map[string]bool{}
		for _, r := range page.Rows {
			got[r.Ecosystem] = true
		}
		return got, page.Total
	}

	got, total := list(advisory.TenantAdvisoryFilter{Ecosystems: []string{"npm", "pypi"}})
	if !got["npm"] || !got["pypi"] || got["cargo"] || total == nil || *total != 2 {
		t.Errorf("IN npm,pypi: got %v total %v", got, total)
	}
	got, _ = list(advisory.TenantAdvisoryFilter{Ecosystem: "cargo"})
	if !got["cargo"] || len(got) != 1 {
		t.Errorf("single cargo: got %v", got)
	}
	got, total = list(advisory.TenantAdvisoryFilter{Ecosystems: []string{"npm", "cargo", "pypi"}})
	if len(got) != 3 || *total != 3 {
		t.Errorf("all three: got %v total %v", got, total)
	}
}
