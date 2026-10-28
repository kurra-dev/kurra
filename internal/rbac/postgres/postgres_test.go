package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

func uniq(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func connect(t *testing.T) (context.Context, *rbacpg.Store, *tenancypg.Store, *authpg.Store, tenancy.Tenant, tenancy.Tenant) {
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
	tenancyStore := tenancypg.New(database, rbacStore)
	tokenStore := authpg.New(database, rbacStore)
	org, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("org: %v", err)
	}
	t1, err := tenancyStore.CreateTenant(ctx, org.ID, "T1", uniq("t1"))
	if err != nil {
		t.Fatalf("tenant: %v", err)
	}
	t2, err := tenancyStore.CreateTenant(ctx, org.ID, "T2", uniq("t2"))
	if err != nil {
		t.Fatalf("tenant: %v", err)
	}
	return ctx, rbacStore, tenancyStore, tokenStore, t1, t2
}

// TestRoleUsageCounts covers the single grouped count query: members and
// tokens per role, tenant-scoped, system roles included, unused roles
// absent, and agreement with what makes DeleteRole refuse.
func TestRoleUsageCounts(t *testing.T) {
	ctx, rbacStore, tenancyStore, tokenStore, t1, t2 := connect(t)

	custom, err := rbacStore.CreateRole(ctx, t1.ID, uniq("deployers"), "", rbactest.Keys(rbac.PermissionOCIPublish))
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	unused, err := rbacStore.CreateRole(ctx, t1.ID, uniq("unused"), "", nil)
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}

	orgID := t1.OrganizationID
	for i := 0; i < 2; i++ {
		u, err := tenancyStore.CreateUser(ctx, orgID, uniq("u")+"@example.com")
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		if _, err := tenancyStore.AddMembership(ctx, u.ID, t1.ID, tenancy.Role(custom.Name)); err != nil {
			t.Fatalf("AddMembership: %v", err)
		}
	}
	// A system-role member in t1, and one in t2 that must not be counted.
	for _, tn := range []tenancy.Tenant{t1, t2} {
		u, err := tenancyStore.CreateUser(ctx, orgID, uniq("a")+"@example.com")
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		if _, err := tenancyStore.AddMembership(ctx, u.ID, tn.ID, tenancy.RoleAdmin); err != nil {
			t.Fatalf("AddMembership: %v", err)
		}
	}
	for i := 0; i < 3; i++ {
		if _, err := tokenStore.CreateToken(ctx, t1.ID, uniq("tok"), tenancy.Role(custom.Name), ""); err != nil {
			t.Fatalf("CreateToken: %v", err)
		}
	}

	counts, err := rbacStore.RoleUsageCounts(ctx, t1.ID)
	if err != nil {
		t.Fatalf("RoleUsageCounts: %v", err)
	}
	if got := counts[custom.ID]; got != (rbac.RoleUsage{Members: 2, Tokens: 3}) {
		t.Errorf("custom role usage = %+v, want 2 members / 3 tokens", got)
	}
	if _, ok := counts[unused.ID]; ok {
		t.Errorf("unused role should be absent, got %+v", counts[unused.ID])
	}
	admin, _ := rbacStore.GetSystemRoleByName(ctx, "admin")
	if got := counts[admin.ID]; got.Members != 1 || got.Tokens != 0 {
		t.Errorf("admin usage in t1 = %+v, want exactly the 1 t1 member", got)
	}

	if err := rbacStore.DeleteRole(ctx, custom.ID); !errors.Is(err, rbac.ErrRoleInUse) {
		t.Errorf("DeleteRole(in use) = %v, want ErrRoleInUse", err)
	}
	if err := rbacStore.DeleteRole(ctx, unused.ID); err != nil {
		t.Errorf("DeleteRole(unused) = %v", err)
	}
}

// TestRoleNames_CaseInsensitiveUniqueness covers create/update against
// system roles and the tenant's other custom roles, tenant scoping, and
// the case-only rename of a role onto itself.
func TestRoleNames_CaseInsensitiveUniqueness(t *testing.T) {
	ctx, rbacStore, _, _, t1, t2 := connect(t)

	name := uniq("Builders")
	a, err := rbacStore.CreateRole(ctx, t1.ID, name, "", rbactest.Keys(rbac.PermissionOCIPublish))
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	if _, err := rbacStore.CreateRole(ctx, t1.ID, toUpper(name), "", nil); !errors.Is(err, rbac.ErrDuplicateName) {
		t.Errorf("same tenant, different case = %v, want ErrDuplicateName", err)
	}
	if _, err := rbacStore.CreateRole(ctx, t1.ID, "ADMIN", "", nil); !errors.Is(err, rbac.ErrDuplicateName) {
		t.Errorf("system role, different case = %v, want ErrDuplicateName", err)
	}
	// Another tenant may reuse the name.
	if _, err := rbacStore.CreateRole(ctx, t2.ID, toUpper(name), "", nil); err != nil {
		t.Errorf("other tenant = %v, want ok", err)
	}

	if _, err := rbacStore.UpdateRole(ctx, a.ID, toUpper(name), "d", nil); err != nil {
		t.Errorf("case-only rename of itself = %v, want ok", err)
	}
	b, err := rbacStore.CreateRole(ctx, t1.ID, uniq("other"), "", nil)
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	if _, err := rbacStore.UpdateRole(ctx, b.ID, name, "", nil); !errors.Is(err, rbac.ErrDuplicateName) {
		t.Errorf("rename onto another role, different case = %v, want ErrDuplicateName", err)
	}
	if _, err := rbacStore.UpdateRole(ctx, b.ID, "Publisher", "", nil); !errors.Is(err, rbac.ErrDuplicateName) {
		t.Errorf("rename onto system role, different case = %v, want ErrDuplicateName", err)
	}
}

// An id that is not a UUID names no role: the same not-found as an unknown one,
// not a database error.
func TestRoleByID_NonUUIDIsNotFound(t *testing.T) {
	ctx, rbacStore, _, _, _, _ := connect(t)

	if _, err := rbacStore.GetRole(ctx, "not-a-uuid"); !errors.Is(err, rbac.ErrNotFound) {
		t.Errorf("GetRole = %v, want ErrNotFound", err)
	}
	if _, err := rbacStore.UpdateRole(ctx, "not-a-uuid", "x", "", nil); !errors.Is(err, rbac.ErrNotFound) {
		t.Errorf("UpdateRole = %v, want ErrNotFound", err)
	}
	if err := rbacStore.DeleteRole(ctx, "not-a-uuid"); !errors.Is(err, rbac.ErrNotFound) {
		t.Errorf("DeleteRole = %v, want ErrNotFound", err)
	}
}

func toUpper(s string) string {
	out := []byte(s)
	for i, c := range out {
		if c >= 'a' && c <= 'z' {
			out[i] = c - 32
		}
	}
	return string(out)
}
