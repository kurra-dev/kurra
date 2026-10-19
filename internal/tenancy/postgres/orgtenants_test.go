package postgres_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func rawDB(t *testing.T) *bun.DB {
	t.Helper()
	database, err := db.Connect(context.Background(), os.Getenv("KURRA_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func mustExec(t *testing.T, database *bun.DB, query string, args ...any) {
	t.Helper()
	if _, err := database.NewRaw(query, args...).Exec(context.Background()); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func TestCreateTenant_SlugTaken(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	organization, err := orgStore.CreateOrganization(ctx, "Slugs")
	if err != nil {
		t.Fatal(err)
	}
	slug := uniqueSlug("dup")
	first, err := tenancyStore.CreateTenant(ctx, organization.ID, "One", slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, organization.ID, "Two", slug); !errors.Is(err, tenancy.ErrSlugTaken) {
		t.Fatalf("duplicate slug: got %v, want ErrSlugTaken", err)
	}
	if err := tenancyStore.DeleteTenant(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, organization.ID, "Two", slug); !errors.Is(err, tenancy.ErrSlugTaken) {
		t.Fatalf("slug of a removed tenant: got %v, want ErrSlugTaken", err)
	}
	held, err := tenancyStore.GetDeletedTenantBySlug(ctx, organization.ID, slug)
	if err != nil || held.ID != first.ID {
		t.Fatalf("GetDeletedTenantBySlug: %+v, %v", held, err)
	}
	other, _ := orgStore.CreateOrganization(ctx, "Slugs elsewhere")
	if _, err := tenancyStore.GetDeletedTenantBySlug(ctx, other.ID, slug); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("GetDeletedTenantBySlug (other org): got %v, want ErrNotFound", err)
	}
	if _, err := tenancyStore.GetDeletedTenantBySlug(ctx, organization.ID, uniqueSlug("none")); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("GetDeletedTenantBySlug (unknown): got %v, want ErrNotFound", err)
	}
}

func TestPurgeTenant(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	database := rawDB(t)
	ctx := context.Background()

	organization, _ := orgStore.CreateOrganization(ctx, "Purge")
	other, _ := orgStore.CreateOrganization(ctx, "Purge other")
	slug := uniqueSlug("purge")
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Doomed", slug)
	if err != nil {
		t.Fatal(err)
	}
	user, _ := tenancyStore.CreateUser(ctx, organization.ID, "d@example.com")
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	mustExec(t, database, `INSERT INTO audit_events (tenant_id, organization_id, action) VALUES (?, ?, 'tenant.delete')`, tenant.ID, organization.ID)

	// Only a removed tenant can be purged.
	if _, err := tenancyStore.BeginTenantPurge(ctx, organization.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("begin purge of a live tenant: got %v, want ErrNotFound", err)
	}
	if err := tenancyStore.FinishTenantPurge(ctx, organization.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("finish purge of a live tenant: got %v, want ErrNotFound", err)
	}
	if err := tenancyStore.DeleteTenant(ctx, tenant.ID); err != nil {
		t.Fatal(err)
	}
	// ...and only once its purge has begun.
	if err := tenancyStore.FinishTenantPurge(ctx, organization.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("finish purge before begin: got %v, want ErrNotFound", err)
	}
	if _, err := tenancyStore.BeginTenantPurge(ctx, other.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("begin purge through another org: got %v, want ErrNotFound", err)
	}

	started, err := tenancyStore.BeginTenantPurge(ctx, organization.ID, tenant.ID)
	if err != nil || started.IsZero() {
		t.Fatalf("begin: %v, %v", started, err)
	}
	// Asking again keeps the first time.
	again, err := tenancyStore.BeginTenantPurge(ctx, organization.ID, tenant.ID)
	if err != nil || !again.Equal(started) {
		t.Fatalf("second begin: %v, %v; want %v", again, err, started)
	}
	purging, err := tenancyStore.ListPurgingTenants(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, p := range purging {
		listed = listed || p.ID == tenant.ID
	}
	if !listed {
		t.Fatalf("ListPurgingTenants = %+v, want the marked tenant", purging)
	}
	if _, err := tenancyStore.RestoreTenant(ctx, organization.ID, tenant.ID); !errors.Is(err, tenancy.ErrPurging) {
		t.Fatalf("restore once purging: got %v, want ErrPurging", err)
	}
	page, _ := tenancyStore.ListOrgTenants(ctx, organization.ID, tenancy.OrgTenantListFilter{IncludeDeleted: true})
	if len(page.Records) != 1 || page.Records[0].PurgeStartedAt == nil {
		t.Fatalf("list must show the purge: %+v", page.Records)
	}
	// The slug is still held until the row is gone.
	if _, err := tenancyStore.CreateTenant(ctx, organization.ID, "Squatter", slug); !errors.Is(err, tenancy.ErrSlugTaken) {
		t.Fatalf("slug while purging: got %v, want ErrSlugTaken", err)
	}

	if err := tenancyStore.FinishTenantPurge(ctx, organization.ID, tenant.ID); err != nil {
		t.Fatal(err)
	}
	if err := tenancyStore.FinishTenantPurge(ctx, organization.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("second finish: got %v, want ErrNotFound", err)
	}
	var rows int
	if err := database.NewRaw(`SELECT (SELECT count(*) FROM tenants WHERE id = ?) + (SELECT count(*) FROM memberships WHERE tenant_id = ?)`,
		tenant.ID, tenant.ID).Scan(ctx, &rows); err != nil || rows != 0 {
		t.Fatalf("rows left after the purge: %d, %v", rows, err)
	}
	var events int
	if err := database.NewRaw(`SELECT count(*) FROM audit_events WHERE tenant_id = ?`, tenant.ID).Scan(ctx, &events); err != nil || events != 1 {
		t.Fatalf("audit events after the purge: %d, %v", events, err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, organization.ID, "Reborn", slug); err != nil {
		t.Fatalf("slug after the purge: %v", err)
	}
}

func TestDiscardTenant(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()

	organization, _ := orgStore.CreateOrganization(ctx, "Discard")
	other, _ := orgStore.CreateOrganization(ctx, "Discard other")
	slug := uniqueSlug("discard")
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Half made", slug)
	if err != nil {
		t.Fatal(err)
	}
	if err := tenancyStore.DiscardTenant(ctx, other.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("discard through another org: got %v, want ErrNotFound", err)
	}
	if err := tenancyStore.DiscardTenant(ctx, organization.ID, tenant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.CreateTenant(ctx, organization.ID, "Again", slug); err != nil {
		t.Fatalf("slug after discard: %v", err)
	}

	// A removed tenant is not discarded: it goes through a purge.
	removed, _ := tenancyStore.CreateTenant(ctx, organization.ID, "Removed", uniqueSlug("discard-removed"))
	if err := tenancyStore.DeleteTenant(ctx, removed.ID); err != nil {
		t.Fatal(err)
	}
	if err := tenancyStore.DiscardTenant(ctx, organization.ID, removed.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("discard of a removed tenant: got %v, want ErrNotFound", err)
	}
}

func TestListOrgTenants_CountsAndPaging(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	database := rawDB(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Counts")
	if err != nil {
		t.Fatal(err)
	}
	other, err := orgStore.CreateOrganization(ctx, "Elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := tenancyStore.CreateTenant(ctx, organization.ID, "Alpha", uniqueSlug("alpha"))
	b, _ := tenancyStore.CreateTenant(ctx, organization.ID, "Beta", uniqueSlug("beta"))
	c, _ := tenancyStore.CreateTenant(ctx, organization.ID, "Gamma", uniqueSlug("gamma"))
	if _, err := tenancyStore.CreateTenant(ctx, other.ID, "Foreign", uniqueSlug("foreign")); err != nil {
		t.Fatal(err)
	}

	// Alpha: 2 members, 1 live and 1 removed registry, 1 live + 1 revoked token.
	u1, _ := tenancyStore.CreateUser(ctx, organization.ID, "a1@example.com")
	u2, _ := tenancyStore.CreateUser(ctx, organization.ID, "a2@example.com")
	if _, err := tenancyStore.AddMembership(ctx, u1.ID, a.ID, tenancy.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.AddMembership(ctx, u2.ID, a.ID, tenancy.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	// Beta: u1 only.
	if _, err := tenancyStore.AddMembership(ctx, u1.ID, b.ID, tenancy.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	insertRegistry := func(tenantID, slug string, removed bool) {
		del := "NULL"
		state := "active"
		if removed {
			del, state = "now()", "removed"
		}
		mustExec(t, database, `INSERT INTO registries (tenant_id, ecosystem, kind, addressing, slug, display_name, upstream_url, state, deleted_at)
VALUES (?, 'npm', 'mirror', 'path', ?, ?, 'https://registry.example.com', ?, `+del+`)`, tenantID, slug, slug, state)
	}
	insertRegistry(a.ID, "live-one", false)
	insertRegistry(a.ID, "gone-one", true)
	insertToken := func(tenantID, name, extra string) {
		mustExec(t, database, `INSERT INTO api_tokens (tenant_id, name, token_hash, role_id, `+extra+`)
SELECT ?, ?, gen_random_bytes(32), id, `+map[string]string{"revoked_at": "now()", "expires_at": "now() + interval '1 day'"}[extra]+
			` FROM roles WHERE name = 'admin' AND tenant_id IS NULL LIMIT 1`, tenantID, name)
	}
	insertToken(a.ID, "revoked", "revoked_at")
	insertToken(a.ID, "live", "expires_at")

	page, err := tenancyStore.ListOrgTenants(ctx, organization.ID, tenancy.OrgTenantListFilter{})
	if err != nil {
		t.Fatalf("ListOrgTenants: %v", err)
	}
	if page.Total != 3 || len(page.Records) != 3 {
		t.Fatalf("got total %d, %d records, want 3/3", page.Total, len(page.Records))
	}
	got := map[string]tenancy.OrgTenant{}
	for _, r := range page.Records {
		got[r.ID] = r
	}
	if g := got[a.ID]; g.MemberCount != 2 || g.RegistryCount != 1 || g.TokenCount != 1 {
		t.Fatalf("Alpha counts = %d/%d/%d, want 2/1/1", g.MemberCount, g.RegistryCount, g.TokenCount)
	}
	if g := got[b.ID]; g.MemberCount != 1 || g.RegistryCount != 0 || g.TokenCount != 0 {
		t.Fatalf("Beta counts = %d/%d/%d, want 1/0/0", g.MemberCount, g.RegistryCount, g.TokenCount)
	}
	if g := got[c.ID]; g.MemberCount != 0 || g.RegistryCount != 0 || g.TokenCount != 0 {
		t.Fatalf("Gamma counts = %d/%d/%d, want zeros", g.MemberCount, g.RegistryCount, g.TokenCount)
	}
	if page.Records[0].ID != a.ID || page.Records[2].ID != c.ID {
		t.Fatal("not ordered by name")
	}

	first, err := tenancyStore.ListOrgTenants(ctx, organization.ID, tenancy.OrgTenantListFilter{Limit: 2})
	if err != nil || !first.HasMore || len(first.Records) != 2 || first.Total != 3 || first.NextCursor == "" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := tenancyStore.ListOrgTenants(ctx, organization.ID, tenancy.OrgTenantListFilter{Limit: 2, Cursor: first.NextCursor})
	if err != nil || second.HasMore || len(second.Records) != 1 || second.Records[0].ID != c.ID {
		t.Fatalf("second page = %+v, %v", second, err)
	}
	if second.Records[0].MemberCount != 0 {
		t.Fatalf("paged counts wrong: %+v", second.Records[0])
	}

	if err := tenancyStore.DeleteTenant(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	live, _ := tenancyStore.ListOrgTenants(ctx, organization.ID, tenancy.OrgTenantListFilter{})
	if live.Total != 2 || len(live.Records) != 2 {
		t.Fatalf("live = %d/%d, want 2/2", live.Total, len(live.Records))
	}
	all, _ := tenancyStore.ListOrgTenants(ctx, organization.ID, tenancy.OrgTenantListFilter{IncludeDeleted: true})
	if all.Total != 3 || len(all.Records) != 3 {
		t.Fatalf("all = %d/%d, want 3/3", all.Total, len(all.Records))
	}
	var removed *tenancy.OrgTenant
	for i := range all.Records {
		if all.Records[i].ID == b.ID {
			removed = &all.Records[i]
		}
	}
	if removed == nil || removed.DeletedAt == nil || removed.MemberCount != 1 {
		t.Fatalf("removed tenant row = %+v", removed)
	}
}

func TestRestoreTenant(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	database := rawDB(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Restore")
	if err != nil {
		t.Fatal(err)
	}
	other, _ := orgStore.CreateOrganization(ctx, "Restore other")
	slug := uniqueSlug("restore")
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Phoenix", slug)
	if err != nil {
		t.Fatal(err)
	}
	user, _ := tenancyStore.CreateUser(ctx, organization.ID, "p@example.com")
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	mustExec(t, database, `INSERT INTO api_tokens (tenant_id, name, token_hash, role_id)
SELECT ?, 'old', gen_random_bytes(32), id FROM roles WHERE name = 'admin' AND tenant_id IS NULL LIMIT 1`, tenant.ID)

	if _, err := tenancyStore.RestoreTenant(ctx, organization.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("restore of an active tenant: got %v, want ErrNotFound", err)
	}
	if _, err := tenancyStore.GetDeletedTenant(ctx, organization.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("GetDeletedTenant (active): got %v", err)
	}
	if err := tenancyStore.DeleteTenant(ctx, tenant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.GetDeletedTenant(ctx, other.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("GetDeletedTenant (other org): got %v", err)
	}
	if got, err := tenancyStore.GetDeletedTenant(ctx, organization.ID, tenant.ID); err != nil || got.ID != tenant.ID {
		t.Fatalf("GetDeletedTenant: %+v, %v", got, err)
	}
	if _, err := tenancyStore.RestoreTenant(ctx, other.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("restore through another org: got %v, want ErrNotFound", err)
	}

	// Nobody can take the slug while the tenant is removed, so the restore
	// cannot fail on it.
	if _, err := tenancyStore.CreateTenant(ctx, organization.ID, "Squatter", slug); !errors.Is(err, tenancy.ErrSlugTaken) {
		t.Fatalf("squatting a removed tenant's slug: got %v, want ErrSlugTaken", err)
	}

	restored, err := tenancyStore.RestoreTenant(ctx, organization.ID, tenant.ID)
	if err != nil || restored.ID != tenant.ID || restored.Slug != slug {
		t.Fatalf("RestoreTenant: %+v, %v", restored, err)
	}
	if _, err := tenancyStore.GetTenant(ctx, tenant.ID); err != nil {
		t.Fatalf("restored tenant not live: %v", err)
	}
	page, _ := tenancyStore.ListOrgTenants(ctx, organization.ID, tenancy.OrgTenantListFilter{})
	if len(page.Records) != 1 || page.Records[0].MemberCount != 0 || page.Records[0].TokenCount != 0 || page.Records[0].DeletedAt != nil {
		t.Fatalf("restored tenant must start without access: %+v", page.Records)
	}
	if _, err := tenancyStore.GetMembership(ctx, user.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("membership survived the restore: %v", err)
	}
	if _, err := tenancyStore.RestoreTenant(ctx, organization.ID, tenant.ID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("second restore: got %v, want ErrNotFound", err)
	}
}

// A service principal of a removed tenant must not resume minting when the
// tenant is restored: restore disables it, so the workload-identity exchange
// refuses it until an admin re-enables it.
// Regression guard for the 2026-10-19c security audit Finding 11.
func TestRestoreTenant_DisablesServicePrincipals(t *testing.T) {
	orgStore, tenancyStore := connectAndMigrate(t)
	database := rawDB(t)
	ctx := context.Background()

	organization, err := orgStore.CreateOrganization(ctx, "Restore SP")
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Phoenix SP", uniqueSlug("restore-sp"))
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, database, `INSERT INTO service_principals (tenant_id, name, role_id)
SELECT ?, 'ci', id FROM roles WHERE name = 'admin' AND tenant_id IS NULL LIMIT 1`, tenant.ID)

	if err := tenancyStore.DeleteTenant(ctx, tenant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tenancyStore.RestoreTenant(ctx, organization.ID, tenant.ID); err != nil {
		t.Fatalf("RestoreTenant: %v", err)
	}

	var live int
	if err := database.NewRaw(
		`SELECT count(*) FROM service_principals WHERE tenant_id = ? AND disabled_at IS NULL`, tenant.ID,
	).Scan(ctx, &live); err != nil {
		t.Fatal(err)
	}
	if live != 0 {
		t.Fatalf("%d service principals are still enabled after restore; want 0", live)
	}
}
