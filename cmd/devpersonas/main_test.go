package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/devlogin"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type seedEnv struct {
	database *bun.DB
	s        stores
	sl       slugs
	baseID   string
}

func newSeedEnv(t *testing.T) seedEnv {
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

	rbacStore := rbacpg.New(database)
	s := stores{orgs: orgpg.New(database), tenancy: tenancypg.New(database, rbacStore), rbac: rbacStore}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	sl := slugs{defaultSlug: "pd-" + suffix, secondarySlug: "ps-" + suffix, acmeSlug: "pa-" + suffix}
	org, err := s.orgs.CreateOrganization(ctx, "Persona test "+suffix)
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	base, err := s.tenancy.CreateTenant(ctx, org.ID, "Persona base", sl.defaultSlug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return seedEnv{database: database, s: s, sl: sl, baseID: base.ID}
}

// ensureOrgMembershipsTable creates a stand-in org_memberships table when the database has none, and
// drops it afterwards. Migrations create the real one, so this is a no-op on a migrated database.
func ensureOrgMembershipsTable(t *testing.T, database *bun.DB) {
	t.Helper()
	ctx := context.Background()
	if waitForOrgMemberships(ctx, database, 0) {
		return
	}
	_, err := database.ExecContext(ctx, `CREATE TABLE org_memberships (
		user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		role text NOT NULL,
		created_at timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (user_id, organization_id))`)
	if err != nil {
		t.Fatalf("create org_memberships: %v", err)
	}
	t.Cleanup(func() { _, _ = database.ExecContext(context.Background(), `DROP TABLE IF EXISTS org_memberships`) })
}

func TestSeed_IdempotentAndResolvesRoles(t *testing.T) {
	env := newSeedEnv(t)
	ensureOrgMembershipsTable(t, env.database)
	ctx := context.Background()
	s, sl := env.s, env.sl
	s.addOrgMember = orgMemberWriter(env.database)

	if err := seed(ctx, s, sl); err != nil {
		t.Fatalf("first seed: %v", err)
	}
	first := listPersonas(t, ctx, env.database, sl)
	if err := seed(ctx, s, sl); err != nil {
		t.Fatalf("second seed: %v", err)
	}
	second := listPersonas(t, ctx, env.database, sl)

	if len(first) != len(personas) || len(second) != len(first) {
		t.Fatalf("personas after seed = %d, after re-seed = %d, want %d both", len(first), len(second), len(personas))
	}

	byLocalRole := map[string]devlogin.Persona{}
	for _, p := range second {
		byLocalRole[strings.TrimSuffix(p.Email, devlogin.PersonaEmailSuffix)+"/"+p.TenantSlug] = p
	}
	check := func(key, wantRole string, wantSystem bool) {
		t.Helper()
		p, ok := byLocalRole[key]
		if !ok || p.RoleName != wantRole || p.IsSystem != wantSystem {
			t.Errorf("%s = %+v, want role %q system=%v", key, p, wantRole, wantSystem)
		}
	}
	check("reader/"+sl.defaultSlug, "reader", true)
	check("publisher/"+sl.defaultSlug, "publisher", true)
	check("npm-publisher/"+sl.defaultSlug, "npm-publisher", false)
	check("multi/"+sl.defaultSlug, "admin", true)
	check("multi/"+sl.secondarySlug, "reader", true)
	check("acme-admin/"+sl.acmeSlug, "admin", true)

	// Org-level roles: exactly the grants, and none for everyone else.
	slugOf := map[tenantRef]string{tenantDefault: sl.defaultSlug, tenantAcme: sl.acmeSlug}
	want := map[string]string{}
	for _, g := range orgGrants {
		want[strings.TrimSuffix(g.email, devlogin.PersonaEmailSuffix)+"/"+slugOf[g.tenant]] = string(g.role)
	}
	for key, p := range byLocalRole {
		if p.OrgRole != want[key] {
			t.Errorf("%s org role = %q, want %q", key, p.OrgRole, want[key])
		}
	}
	if byLocalRole["org-auditor/"+sl.defaultSlug].OrgRole != "auditor" {
		t.Errorf("org-auditor org role = %q, want auditor", byLocalRole["org-auditor/"+sl.defaultSlug].OrgRole)
	}

	// A persona's permissions are what its role resolves to.
	noAccess := byLocalRole["no-access/"+sl.defaultSlug]
	m, err := s.tenancy.GetMembership(ctx, noAccess.UserID, env.baseID)
	if err != nil {
		t.Fatalf("GetMembership: %v", err)
	}
	roles, err := s.rbac.ListRoles(ctx, env.baseID)
	if err != nil {
		t.Fatalf("ListRoles: %v", err)
	}
	for _, r := range roles {
		if r.ID == m.RoleID {
			perms, err := s.rbac.PermissionsForRole(ctx, r.ID)
			if err != nil || len(perms) != 0 {
				t.Errorf("no-access permissions = %v, err %v, want none", perms, err)
			}
		}
	}
}

func TestSeed_WithoutOrgWriterSkipsOrgRoles(t *testing.T) {
	env := newSeedEnv(t)
	ctx := context.Background()

	if err := seed(ctx, env.s, env.sl); err != nil {
		t.Fatalf("seed: %v", err)
	}
	got := listPersonas(t, ctx, env.database, env.sl)
	if len(got) != len(personas) {
		t.Fatalf("personas = %d, want %d", len(got), len(personas))
	}
	for _, p := range got {
		if p.OrgRole != "" {
			t.Errorf("%s has org role %q without an org role writer", p.Email, p.OrgRole)
		}
	}
}

// listPersonas runs the switcher's real query, keeping only this test's
// tenants (the database may hold personas from other runs).
func listPersonas(t *testing.T, ctx context.Context, database *bun.DB, sl slugs) []devlogin.Persona {
	t.Helper()
	all, err := devlogin.PGPersonaStore{DB: database}.ListPersonas(ctx)
	if err != nil {
		t.Fatalf("ListPersonas: %v", err)
	}
	var out []devlogin.Persona
	for _, p := range all {
		if p.TenantSlug == sl.defaultSlug || p.TenantSlug == sl.secondarySlug || p.TenantSlug == sl.acmeSlug {
			out = append(out, p)
		}
	}
	return out
}
