package grantor

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type fakeRoles struct {
	perms map[string]map[string]struct{}
	admin string // id of the system admin role
	errs  map[string]error
}

func (f *fakeRoles) PermissionsForRole(_ context.Context, id string) (map[string]struct{}, error) {
	if err := f.errs["perms:"+id]; err != nil {
		return nil, err
	}
	return f.perms[id], nil
}

func (f *fakeRoles) GetSystemRoleByName(_ context.Context, name string) (rbac.Role, error) {
	if err := f.errs["system"]; err != nil {
		return rbac.Role{}, err
	}
	if name != string(tenancy.RoleAdmin) || f.admin == "" {
		return rbac.Role{}, rbac.ErrNotFound
	}
	return rbac.Role{ID: f.admin, Name: name, IsSystem: true}, nil
}

type fakeTenancy struct {
	users   map[string]bool
	tenants map[string]string    // live tenant id -> org id
	order   []string             // tenant ids in listing order
	members map[[2]string]string // (user, tenant) -> role id
	errs    map[string]error     // method name -> error
	pageLen int                  // tenants per page, 0 = all
}

func (f *fakeTenancy) GetUser(_ context.Context, id string) (tenancy.User, error) {
	if err := f.errs["GetUser"]; err != nil {
		return tenancy.User{}, err
	}
	if !f.users[id] {
		return tenancy.User{}, tenancy.ErrNotFound
	}
	return tenancy.User{ID: id}, nil
}

func (f *fakeTenancy) GetTenant(_ context.Context, id string) (tenancy.Tenant, error) {
	if err := f.errs["GetTenant"]; err != nil {
		return tenancy.Tenant{}, err
	}
	org, ok := f.tenants[id]
	if !ok {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	return tenancy.Tenant{ID: id, OrganizationID: org}, nil
}

func (f *fakeTenancy) GetMembership(_ context.Context, userID, tenantID string) (tenancy.Membership, error) {
	if err := f.errs["GetMembership"]; err != nil {
		return tenancy.Membership{}, err
	}
	role, ok := f.members[[2]string{userID, tenantID}]
	if !ok {
		return tenancy.Membership{}, tenancy.ErrNotFound
	}
	return tenancy.Membership{UserID: userID, TenantID: tenantID, RoleID: role}, nil
}

// ListTenantsForUserInOrg pages by the index of the next tenant, so a cursor
// the caller fails to pass back loops or truncates visibly.
func (f *fakeTenancy) ListTenantsForUserInOrg(_ context.Context, userID, orgID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error) {
	if err := f.errs["ListTenantsForUserInOrg"]; err != nil {
		return tenancy.TenantPage{}, err
	}
	var all []tenancy.Tenant
	for _, id := range f.order {
		if _, ok := f.tenants[id]; !ok || f.tenants[id] != orgID {
			continue
		}
		if _, ok := f.members[[2]string{userID, id}]; ok {
			all = append(all, tenancy.Tenant{ID: id, OrganizationID: orgID})
		}
	}
	start := 0
	if filter.Cursor != "" {
		for i, t := range all {
			if t.ID == filter.Cursor {
				start = i + 1
			}
		}
	}
	rest := all[start:]
	if f.pageLen > 0 && len(rest) > f.pageLen {
		page := rest[:f.pageLen]
		return tenancy.TenantPage{Records: page, HasMore: true, NextCursor: page[len(page)-1].ID}, nil
	}
	return tenancy.TenantPage{Records: rest}, nil
}

const (
	roleAdmin = "role-admin"
	roleR1    = "role-r1" // a, b
	roleR2    = "role-r2" // c
	roleAll   = "role-all"
	roleNone  = "role-none"
	target    = "role-target" // a, b, c
)

func newRoles() *fakeRoles {
	return &fakeRoles{
		admin: roleAdmin,
		perms: map[string]map[string]struct{}{
			roleAdmin: {"z:all": {}},
			roleR1:    {"a:x": {}, "b:x": {}},
			roleR2:    {"c:x": {}},
			roleAll:   {"a:x": {}, "b:x": {}, "c:x": {}, "d:x": {}},
			roleNone:  {},
			target:    {"c:x": {}, "a:x": {}, "b:x": {}},
		},
		errs: map[string]error{},
	}
}

// newTenancy has user "u" in org "o" with tenants t1, t2, t3 (listed in that
// order) and an unrelated live tenant "other" in org "o2". Memberships are
// set per test.
func newTenancy(members map[[2]string]string) *fakeTenancy {
	return &fakeTenancy{
		users:   map[string]bool{"u": true},
		tenants: map[string]string{"t1": "o", "t2": "o", "t3": "o", "other": "o2"},
		order:   []string{"t1", "t2", "t3", "other"},
		members: members,
		errs:    map[string]error{},
	}
}

func mem(pairs ...string) map[[2]string]string {
	m := map[[2]string]string{}
	for i := 0; i < len(pairs); i += 3 {
		m[[2]string{pairs[i], pairs[i+1]}] = pairs[i+2]
	}
	return m
}

func TestMissing(t *testing.T) {
	allThree := []string{"a:x", "b:x", "c:x"}
	tests := []struct {
		name        string
		members     map[[2]string]string
		scope       Scope
		roleID      string
		wantMissing []string
		wantKnown   bool
	}{
		{"admin in tenant is exempt", mem("u", "t1", roleAdmin), TenantScope("t1"), target, nil, true},
		{"admin in org is exempt", mem("u", "t2", roleAdmin), OrgScope("o"), target, nil, true},
		{"admin among weaker roles is exempt", mem("u", "t1", roleR1, "u", "t2", roleAdmin), OrgScope("o"), target, nil, true},
		{"role covers", mem("u", "t1", roleAll), TenantScope("t1"), target, nil, true},
		{"role lacks some, sorted", mem("u", "t1", roleR2), TenantScope("t1"), target, []string{"a:x", "b:x"}, true},
		{"no membership in tenant", mem("u", "t2", roleAll), TenantScope("t1"), target, allThree, true},
		{"no membership in org", mem("u", "other", roleAll), OrgScope("o"), target, allThree, true},
		{"membership in another org does not count", mem("u", "other", roleAll), OrgScope("o"), target, allThree, true},
		{"deleted tenant is not live", mem("u", "gone", roleAll), TenantScope("gone"), target, allThree, true},
		{"empty role is covered by anyone", nil, OrgScope("o"), roleNone, nil, true},
		{"org: union would cover, best single role does not", mem("u", "t1", roleR1, "u", "t2", roleR2), OrgScope("o"), target, []string{"c:x"}, true},
		{"org: fewest missing wins regardless of order", mem("u", "t1", roleR2, "u", "t2", roleR1), OrgScope("o"), target, []string{"c:x"}, true},
		{"org: one covering role among others", mem("u", "t1", roleR2, "u", "t3", roleAll), OrgScope("o"), target, nil, true},
		{"tenant scope ignores siblings", mem("u", "t1", roleR2, "u", "t2", roleAll), TenantScope("t1"), target, []string{"a:x", "b:x"}, true},
		{"org scope sees siblings", mem("u", "t1", roleR2, "u", "t2", roleAll), OrgScope("o"), target, nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := Authority{RBAC: newRoles(), Tenancy: newTenancy(tc.members)}
			got, known, err := a.Missing(context.Background(), "u", tc.roleID, tc.scope)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if known != tc.wantKnown || !reflect.DeepEqual(got, tc.wantMissing) {
				t.Fatalf("got (%v, %v), want (%v, %v)", got, known, tc.wantMissing, tc.wantKnown)
			}
		})
	}
}

func TestMissing_UnknownUser(t *testing.T) {
	for _, userID := range []string{"", "nobody"} {
		a := Authority{RBAC: newRoles(), Tenancy: newTenancy(mem("u", "t1", roleAll))}
		got, known, err := a.Missing(context.Background(), userID, target, TenantScope("t1"))
		if err != nil || known || got != nil {
			t.Fatalf("user %q: got (%v, %v, %v), want (nil, false, nil)", userID, got, known, err)
		}
	}
}

func TestMissing_OrgScopeReadsEveryPage(t *testing.T) {
	ten := newTenancy(mem("u", "t1", roleR2, "u", "t2", roleR1, "u", "t3", roleAll))
	ten.pageLen = 1
	a := Authority{RBAC: newRoles(), Tenancy: ten}
	got, known, err := a.Missing(context.Background(), "u", target, OrgScope("o"))
	if err != nil || !known || got != nil {
		t.Fatalf("got (%v, %v, %v), want the covering role on the last page to count", got, known, err)
	}
}

func TestMissing_ScopeMustNameOneThing(t *testing.T) {
	a := Authority{RBAC: newRoles(), Tenancy: newTenancy(mem("u", "t1", roleAll))}
	for name, scope := range map[string]Scope{
		"zero": {},
		"both": {tenantID: "t1", orgID: "o"},
	} {
		if _, known, err := a.Missing(context.Background(), "u", target, scope); err == nil || known {
			t.Errorf("%s: got known=%v err=%v, want an error", name, known, err)
		}
	}
}

func TestMissing_PropagatesErrors(t *testing.T) {
	boom := errors.New("boom")
	members := mem("u", "t1", roleR1)
	tests := []struct {
		name  string
		scope Scope
		rbac  map[string]error
		ten   map[string]error
	}{
		{"GetUser", TenantScope("t1"), nil, map[string]error{"GetUser": boom}},
		{"GetTenant", TenantScope("t1"), nil, map[string]error{"GetTenant": boom}},
		{"GetMembership (tenant)", TenantScope("t1"), nil, map[string]error{"GetMembership": boom}},
		{"GetMembership (org)", OrgScope("o"), nil, map[string]error{"GetMembership": boom}},
		{"ListTenantsForUserInOrg", OrgScope("o"), nil, map[string]error{"ListTenantsForUserInOrg": boom}},
		{"GetSystemRoleByName", TenantScope("t1"), map[string]error{"system": boom}, nil},
		{"PermissionsForRole (held)", TenantScope("t1"), map[string]error{"perms:" + roleR1: boom}, nil},
		{"PermissionsForRole (target)", TenantScope("t1"), map[string]error{"perms:" + target: boom}, nil},
		{"PermissionsForRole (target, no membership)", TenantScope("t2"), map[string]error{"perms:" + target: boom}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			roles, ten := newRoles(), newTenancy(members)
			for k, v := range tc.rbac {
				roles.errs[k] = v
			}
			for k, v := range tc.ten {
				ten.errs[k] = v
			}
			got, known, err := Authority{RBAC: roles, Tenancy: ten}.Missing(context.Background(), "u", target, tc.scope)
			if !errors.Is(err, boom) || known || got != nil {
				t.Fatalf("got (%v, %v, %v), want (nil, false, boom)", got, known, err)
			}
		})
	}
}
