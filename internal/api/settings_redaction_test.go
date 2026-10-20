package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	tenantMarker = "TENANT-SETTINGS-MARKER"
	orgMarker    = "ORG-SETTINGS-MARKER"
)

func markedTenant(id, orgID string) tenancy.Tenant {
	return tenancy.Tenant{ID: id, OrganizationID: orgID, Name: id, Settings: map[string]any{"custom_key": tenantMarker}}
}

func markedOrg(id string) org.Organization {
	return org.Organization{ID: id, Name: id, Settings: map[string]any{"custom_key": orgMarker}}
}

// withoutKey returns p without the permission key.
func withoutKey(p auth.Principal, key rbac.Permission) auth.Principal {
	perms := make(map[string]struct{}, len(p.Permissions))
	for k := range p.Permissions {
		if k != string(key) {
			perms[k] = struct{}{}
		}
	}
	p.Permissions = perms
	return p
}

func callRedactionHandler(h gin.HandlerFunc, method string, body any, p auth.Principal, params gin.Params) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(method, "/x", nil)
	if body != nil {
		req = httptest.NewRequest(method, "/x", adminJSONBody(body))
		req.Header.Set("Content-Type", "application/json")
	}
	c.Request = req
	c.Params = params
	c.Set(principalContextKey, p)
	h(c)
	return rec
}

func wantSettings(t *testing.T, what string, rec *httptest.ResponseRecorder, marker string, present bool) {
	t.Helper()
	if rec.Code < 200 || rec.Code > 299 {
		t.Fatalf("%s: status = %d (%s)", what, rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if got := strings.Contains(body, marker); got != present {
		t.Errorf("%s: settings present = %v, want %v (body: %s)", what, got, present, body)
	}
	if !present && strings.Contains(body, `"settings"`) {
		t.Errorf("%s: response carries a settings key (body: %s)", what, body)
	}
}

func TestSettingsRedactionHelpers(t *testing.T) {
	t.Run("copies are returned and the input is untouched", func(t *testing.T) {
		in := []tenancy.Tenant{markedTenant("a", "o"), markedTenant("b", "o")}
		out := tenantsWithoutSettings(in)
		if out[0].Settings != nil || out[1].Settings != nil {
			t.Fatalf("settings kept: %+v", out)
		}
		if in[0].Settings == nil || in[1].Settings == nil {
			t.Fatal("the input slice was modified")
		}
		o := markedOrg("o")
		if organizationWithoutSettings(o).Settings != nil || o.Settings == nil {
			t.Fatal("organization redaction must copy")
		}
		orgs := organizationsWithoutSettings([]org.Organization{o})
		if orgs[0].Settings != nil {
			t.Fatal("organization list kept settings")
		}
	})

	t.Run("a principal with unresolved permissions gets nothing", func(t *testing.T) {
		p := auth.Principal{}
		if tenantFor(p, markedTenant("a", "o")).Settings != nil {
			t.Error("tenantFor kept settings")
		}
		if orgTenantFor(p, markedTenant("a", "o")).Settings != nil {
			t.Error("orgTenantFor kept settings")
		}
		if organizationFor(p, markedOrg("o")).Settings != nil {
			t.Error("organizationFor kept settings")
		}
		if orgTenantsFor(p, []tenancy.OrgTenant{{Tenant: markedTenant("a", "o")}})[0].Settings != nil {
			t.Error("orgTenantsFor kept settings")
		}
		if orgTenantRecordsFor(p, []tenancy.Tenant{markedTenant("a", "o")})[0].Settings != nil {
			t.Error("orgTenantRecordsFor kept settings")
		}
	})

	t.Run("the read key keeps them", func(t *testing.T) {
		tp := auth.Principal{Permissions: rbactest.Set(rbac.PermissionSettingsRead)}
		op := auth.Principal{Permissions: rbactest.Set(rbac.PermissionOrgSettingsRead)}
		if tenantFor(tp, markedTenant("a", "o")).Settings == nil {
			t.Error("tenantFor dropped settings for the tenant settings key")
		}
		if tenantFor(op, markedTenant("a", "o")).Settings != nil {
			t.Error("tenantFor kept settings for the organization settings key")
		}
		if organizationFor(op, markedOrg("o")).Settings == nil || orgTenantFor(op, markedTenant("a", "o")).Settings == nil {
			t.Error("org helpers dropped settings for the organization settings key")
		}
		if organizationFor(tp, markedOrg("o")).Settings != nil {
			t.Error("organizationFor kept settings for the tenant settings key")
		}
	})
}

// The member-scoped listings span tenants and organizations the caller's key
// set says nothing about, so they never carry settings, whatever the caller
// holds.
func TestMemberListingsNeverCarrySettings(t *testing.T) {
	store := rbactest.NewStore()
	holder := withOrgRolePermissions(principalWithRole(t, store, "auditor", "u1"), tenancy.OrgRoleOwner)
	orgParams := gin.Params{{Key: "org_id", Value: "org1"}}

	t.Run("GET /organizations", func(t *testing.T) {
		deps := Deps{
			Org: &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": markedOrg("org1")}},
			Tenancy: &fakeAdminTenancyStore{
				orgsByUser: map[string][]org.Organization{"u1": {markedOrg("org1"), markedOrg("org2")}},
			},
		}
		wantSettings(t, "attributed", callRedactionHandler(listMyOrganizationsHandler(deps), http.MethodGet, nil, holder, nil), orgMarker, false)
		unattributed := holder
		unattributed.UserID = ""
		unattributed.OrganizationID = "org1"
		wantSettings(t, "unattributed", callRedactionHandler(listMyOrganizationsHandler(deps), http.MethodGet, nil, unattributed, nil), orgMarker, false)
	})

	t.Run("GET /organizations/:org_id/tenants/mine", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{"t1": markedTenant("t1", "org1"), "t3": markedTenant("t3", "org2")},
			users: map[string]tenancy.User{
				"u1": {ID: "u1", OrganizationID: "org1", Email: "person@example.com"},
				"u3": {ID: "u3", OrganizationID: "org2", Email: "person@example.com"},
			},
			memberships: map[string]bool{"u1|t1": true, "u3|t3": true},
		}
		deps := Deps{Tenancy: tenancyStore, GitHubAuth: &githubauth.Handler{Store: &fakeGithubIdentityStore{
			identities: []githubauth.Identity{{ExternalSubject: "42", TenancyUserID: "u1", OrganizationID: "org1"}},
		}}}
		p := holder
		p.OrganizationID, p.TenantID = "org1", "t1"
		p.SessionAuthTime = p.SessionAuthTime.Add(1) // not older than the identity

		own := callRedactionHandler(listMyTenantsInOrgHandler(deps), http.MethodGet, nil, p, orgParams)
		wantSettings(t, "own organization", own, tenantMarker, false)
		if !strings.Contains(own.Body.String(), `"t1"`) {
			t.Fatalf("own organization listing is empty: %s", own.Body)
		}

		unattributed := p
		unattributed.UserID = ""
		wantSettings(t, "unattributed", callRedactionHandler(listMyTenantsInOrgHandler(deps), http.MethodGet, nil, unattributed, orgParams), tenantMarker, false)

		cross := callRedactionHandler(listMyTenantsInOrgHandler(deps), http.MethodGet, nil, p, gin.Params{{Key: "org_id", Value: "org2"}})
		wantSettings(t, "other organization", cross, tenantMarker, false)
		if !strings.Contains(cross.Body.String(), `"t3"`) {
			t.Fatalf("cross-organization listing is empty, so it proves nothing: %s", cross.Body)
		}
	})
}

func TestTenantRecordSettingsNeedSettingsRead(t *testing.T) {
	store := rbactest.NewStore()
	newDeps := func() Deps {
		return Deps{Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": markedTenant("t1", "org1")}}}
	}
	params := gin.Params{{Key: "tenant_id", Value: "t1"}}
	for _, tc := range []struct {
		role string
		want bool
	}{{"reader", false}, {"publisher", false}, {"auditor", true}, {"security_manager", true}, {"admin", true}} {
		p := principalWithRole(t, store, tc.role, "u1")
		wantSettings(t, tc.role+" GET", callRedactionHandler(getTenantHandler(newDeps()), http.MethodGet, nil, p, params), tenantMarker, tc.want)
		wantSettings(t, tc.role+" PUT", callRedactionHandler(updateTenantHandler(newDeps()), http.MethodPut, map[string]string{"name": "renamed"}, p, params), tenantMarker, tc.want)
	}
}

func TestOrganizationRecordSettingsNeedOrgSettingsRead(t *testing.T) {
	store := rbactest.NewStore()
	newDeps := func() Deps {
		return Deps{Org: &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": markedOrg("org1")}}}
	}
	params := gin.Params{{Key: "org_id", Value: "org1"}}
	owner := withOrgRolePermissions(principalWithRole(t, store, "admin", uidAlice), tenancy.OrgRoleOwner)
	noSettings := withoutKey(owner, rbac.PermissionOrgSettingsRead)

	wantSettings(t, "owner GET", callRedactionHandler(getOrganizationHandler(newDeps()), http.MethodGet, nil, owner, params), orgMarker, true)
	wantSettings(t, "owner PUT", callRedactionHandler(updateOrganizationHandler(newDeps()), http.MethodPut, map[string]string{"name": "renamed"}, owner, params), orgMarker, true)
	wantSettings(t, "without the org settings key GET", callRedactionHandler(getOrganizationHandler(newDeps()), http.MethodGet, nil, noSettings, params), orgMarker, false)
	wantSettings(t, "without the org settings key PUT", callRedactionHandler(updateOrganizationHandler(newDeps()), http.MethodPut, map[string]string{"name": "renamed"}, noSettings, params), orgMarker, false)
	// The tenant settings key says nothing about the organization.
	tenantReader := withoutKey(owner, rbac.PermissionOrgSettingsRead)
	tenantReader.Permissions[string(rbac.PermissionSettingsRead)] = struct{}{}
	wantSettings(t, "tenant settings key GET", callRedactionHandler(getOrganizationHandler(newDeps()), http.MethodGet, nil, tenantReader, params), orgMarker, false)
}

func TestOrgTenantSettingsNeedOrgSettingsRead(t *testing.T) {
	store := rbactest.NewStore()
	owner := orgOwner(t, store, "t1")
	noSettings := withoutKey(owner, rbac.PermissionOrgSettingsRead)
	orgParams := gin.Params{{Key: "org_id", Value: "org1"}}
	tenantParams := gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: "t1"}}

	for _, tc := range []struct {
		name string
		p    auth.Principal
		want bool
	}{{"with the org settings key", owner, true}, {"without the org settings key", noSettings, false}} {
		t.Run(tc.name, func(t *testing.T) {
			withCounts := newFakeOrgTenantTenancy()
			withCounts.listedTenant = []tenancy.OrgTenant{{Tenant: markedTenant("t1", "org1"), MemberCount: 1}}
			wantSettings(t, "list", callRedactionHandler(listOrgTenantsHandler(orgDeps(withCounts, store)), http.MethodGet, nil, tc.p, orgParams), tenantMarker, tc.want)

			plain := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": markedTenant("t1", "org1")}}
			wantSettings(t, "list (plain store)", callRedactionHandler(listOrgTenantsHandler(Deps{Tenancy: plain, RBAC: store}), http.MethodGet, nil, tc.p, orgParams), tenantMarker, tc.want)

			renamed := newFakeOrgTenantTenancy()
			renamed.tenants = map[string]tenancy.Tenant{"t1": markedTenant("t1", "org1")}
			wantSettings(t, "rename", callRedactionHandler(updateOrgTenantHandler(orgDeps(renamed, store)), http.MethodPut, map[string]string{"name": "New"}, tc.p, tenantParams), tenantMarker, tc.want)

			restored := newFakeOrgTenantTenancy(alice)
			restored.removed["gone"] = markedTenant("gone", "org1")
			wantSettings(t, "restore", callRedactionHandler(restoreOrgTenantHandler(orgDeps(restored, store)), http.MethodPost, nil, tc.p,
				gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: "gone"}}), tenantMarker, tc.want)
		})
	}
}
