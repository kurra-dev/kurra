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

func TestSeed_IdempotentAndResolvesRoles(t *testing.T) {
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
	registerEnterpriseMigrations()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	s := stores{
		orgs: orgpg.New(database), tenancy: tenancypg.New(database, rbacStore), rbac: rbacStore,
		addOrgMember: orgMemberWriter(database),
	}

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

	if err := seed(ctx, s, sl); err != nil {
		t.Fatalf("first seed: %v", err)
	}
	first := listPersonas(t, ctx, database, sl)
	if err := seed(ctx, s, sl); err != nil {
		t.Fatalf("second seed: %v", err)
	}
	second := listPersonas(t, ctx, database, sl)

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
	check("read-only/"+sl.defaultSlug, "read_only", true)
	check("publisher/"+sl.defaultSlug, "publisher", false)
	check("multi/"+sl.defaultSlug, "admin", true)
	check("multi/"+sl.secondarySlug, "read_only", true)
	check("acme-admin/"+sl.acmeSlug, "admin", true)

	// Org-level roles exist only in an enterprise build, where the table does too.
	wantOrgRole := func(local string, tenant string) string {
		if s.addOrgMember == nil {
			return ""
		}
		for _, g := range orgGrants {
			if g.email == local+devlogin.PersonaEmailSuffix && tenant == map[tenantRef]string{tenantDefault: sl.defaultSlug, tenantAcme: sl.acmeSlug}[g.tenant] {
				return string(g.role)
			}
		}
		return ""
	}
	for key, p := range byLocalRole {
		local, _, _ := strings.Cut(key, "/")
		if want := wantOrgRole(local, p.TenantSlug); p.OrgRole != want {
			t.Errorf("%s org role = %q, want %q", key, p.OrgRole, want)
		}
	}
	if s.addOrgMember != nil && byLocalRole["org-auditor/"+sl.defaultSlug].OrgRole != "auditor" {
		t.Errorf("org-auditor org role = %q, want auditor", byLocalRole["org-auditor/"+sl.defaultSlug].OrgRole)
	}

	// A persona's permissions are what its role resolves to.
	noAccess := byLocalRole["no-access/"+sl.defaultSlug]
	m, err := s.tenancy.GetMembership(ctx, noAccess.UserID, base.ID)
	if err != nil {
		t.Fatalf("GetMembership: %v", err)
	}
	roles, err := s.rbac.ListRoles(ctx, base.ID)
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
