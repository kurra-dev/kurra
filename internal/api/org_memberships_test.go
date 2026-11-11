package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/orgaccess/orgaccesstest"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	memOrg     = "org1"
	memOwner   = "11111111-1111-1111-1111-111111111111"
	memTarget  = "22222222-2222-2222-2222-222222222222"
	memForeign = "33333333-3333-3333-3333-333333333333"
	memAdmin   = "44444444-4444-4444-4444-444444444444"
)

type membershipsFixture struct {
	deps  Deps
	store *fakeOrgMemberships
	audit *recordingAuditStore
}

func newMembershipsFixture(advancedRBAC bool) *membershipsFixture {
	store := newFakeOrgMemberships()
	store.m[memOwner+"/"+memOrg] = tenancy.OrgRoleOwner
	logger, rec := newRecordingAudit()
	return &membershipsFixture{
		store: store,
		audit: rec,
		deps: Deps{
			OrgMemberships: store,
			Audit:          logger,
			Entitlement:    &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureAdvancedRBAC: advancedRBAC}},
			Tenancy: &fakeAdminTenancyStore{users: map[string]tenancy.User{
				memOwner:   {ID: memOwner, OrganizationID: memOrg},
				memTarget:  {ID: memTarget, OrganizationID: memOrg},
				memAdmin:   {ID: memAdmin, OrganizationID: memOrg},
				memForeign: {ID: memForeign, OrganizationID: "org2"},
			}},
		},
	}
}

// resolveWith resolves p's permissions as the auth middleware does: its
// tenant role from the rbactest fixture, its organization role from
// memberships.
func resolveWith(memberships orgaccess.Reader, p auth.Principal) auth.Principal {
	resolvePrincipalPermissions(context.Background(), NewPermissionResolver(rbactest.NewStore(), nil, WithOrgMemberships(memberships)), &p)
	return p
}

// membershipRequest runs h as principal. A principal with no resolved
// permissions is resolved with memOwner as memOrg's only owner, as every
// fixture starts.
func membershipRequest(h gin.HandlerFunc, method, body string, principal auth.Principal, params ...gin.Param) *httptest.ResponseRecorder {
	if principal.Permissions == nil {
		principal = resolveWith(orgaccesstest.Owner(memOrg, memOwner), principal)
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, "/api/v1/organizations/"+memOrg+"/memberships", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = append(gin.Params{{Key: "org_id", Value: memOrg}}, params...)
	c.Set(principalContextKey, principal)
	h(c)
	return rec
}

func grantBody(userID string, role tenancy.OrgRole) string {
	b, _ := json.Marshal(addOrgMembershipRequest{UserID: userID, Role: string(role)})
	return string(b)
}

var (
	ownerPrincipal       = auth.Principal{UserID: memOwner, OrganizationID: memOrg, TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)}
	tenantAdminPrincipal = auth.Principal{UserID: memAdmin, OrganizationID: memOrg, TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)}
	bootstrapPrincipal   = auth.Principal{OrganizationID: memOrg, TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), BootstrapToken: true}
	workloadPrincipal    = auth.Principal{OrganizationID: memOrg, TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), TokenID: "wi-token"}
)

func TestCreateOrgMembership_OwnerGrantsOwner(t *testing.T) {
	f := newMembershipsFixture(false)
	rec := membershipRequest(createOrgMembershipHandler(f.deps), http.MethodPost, grantBody(memTarget, tenancy.OrgRoleOwner), ownerPrincipal)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if f.store.m[memTarget+"/"+memOrg] != tenancy.OrgRoleOwner {
		t.Fatal("owner membership not stored")
	}
	if len(f.audit.events) != 1 || f.audit.events[0].Action != audit.ActionOrgMembershipGrant ||
		f.audit.events[0].OrganizationID != memOrg || f.audit.events[0].Actor != memOwner {
		t.Fatalf("audit events = %+v", f.audit.events)
	}
}

func TestCreateOrgMembership_TenantAdminWithoutMembershipRefused(t *testing.T) {
	f := newMembershipsFixture(true)
	for name, p := range map[string]auth.Principal{
		"tenant admin":            tenantAdminPrincipal,
		"workload identity token": workloadPrincipal,
	} {
		rec := membershipRequest(createOrgMembershipHandler(f.deps), http.MethodPost, grantBody(memAdmin, tenancy.OrgRoleOwner), p)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403: %s", name, rec.Code, rec.Body.String())
		}
	}
	if _, ok := f.store.m[memAdmin+"/"+memOrg]; ok {
		t.Fatal("a principal without the owner role granted a membership")
	}
}

func TestCreateOrgMembership_AuditorAndViewerNeedTheEntitlement(t *testing.T) {
	for _, role := range []tenancy.OrgRole{tenancy.OrgRoleAuditor, tenancy.OrgRoleViewer} {
		unlicensed := newMembershipsFixture(false)
		rec := membershipRequest(createOrgMembershipHandler(unlicensed.deps), http.MethodPost, grantBody(memTarget, role), ownerPrincipal)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s unlicensed: status = %d, want 403: %s", role, rec.Code, rec.Body.String())
		}
		if _, ok := unlicensed.store.m[memTarget+"/"+memOrg]; ok {
			t.Fatalf("%s granted without the entitlement", role)
		}

		licensed := newMembershipsFixture(true)
		rec = membershipRequest(createOrgMembershipHandler(licensed.deps), http.MethodPost, grantBody(memTarget, role), ownerPrincipal)
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s licensed: status = %d, want 201: %s", role, rec.Code, rec.Body.String())
		}
	}
}

func TestCreateOrgMembership_Validation(t *testing.T) {
	f := newMembershipsFixture(true)
	cases := map[string]string{
		"bad role":          grantBody(memTarget, "superuser"),
		"other org's user":  grantBody(memForeign, tenancy.OrgRoleOwner),
		"unknown user":      grantBody("55555555-5555-5555-5555-555555555555", tenancy.OrgRoleOwner),
		"malformed user id": grantBody("nope", tenancy.OrgRoleOwner),
	}
	for name, body := range cases {
		rec := membershipRequest(createOrgMembershipHandler(f.deps), http.MethodPost, body, ownerPrincipal)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422: %s", name, rec.Code, rec.Body.String())
		}
	}
}

func TestCreateOrgMembership_LastOwnerCannotBeDemoted(t *testing.T) {
	f := newMembershipsFixture(true)
	rec := membershipRequest(createOrgMembershipHandler(f.deps), http.MethodPost, grantBody(memOwner, tenancy.OrgRoleViewer), ownerPrincipal)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if f.store.m[memOwner+"/"+memOrg] != tenancy.OrgRoleOwner {
		t.Fatal("the last owner was demoted")
	}

	f.store.m[memTarget+"/"+memOrg] = tenancy.OrgRoleOwner
	rec = membershipRequest(createOrgMembershipHandler(f.deps), http.MethodPost, grantBody(memOwner, tenancy.OrgRoleViewer), ownerPrincipal)
	if rec.Code != http.StatusOK {
		t.Fatalf("demoting one of two owners: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

// orgSessionRevoker records which users' sessions were ended in which tenant
// ("" for organization sessions).
type orgSessionRevoker struct {
	session.Store
	revoked []string
}

func (r *orgSessionRevoker) RevokeAllForUserInTenant(_ context.Context, userID, tenantID string) error {
	r.revoked = append(r.revoked, userID+"@"+tenantID)
	return nil
}

func TestRemoveOrgMembership(t *testing.T) {
	f := newMembershipsFixture(true)
	sessions := &orgSessionRevoker{}
	f.deps.Sessions = sessions
	remove := func(p auth.Principal, userID string) *httptest.ResponseRecorder {
		return membershipRequest(removeOrgMembershipHandler(f.deps), http.MethodDelete, "", p, gin.Param{Key: "user_id", Value: userID})
	}
	if rec := remove(ownerPrincipal, memOwner); rec.Code != http.StatusConflict {
		t.Fatalf("removing the last owner: status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	f.store.m[memTarget+"/"+memOrg] = tenancy.OrgRoleViewer
	if rec := remove(tenantAdminPrincipal, memTarget); rec.Code != http.StatusForbidden {
		t.Fatalf("tenant admin removing: status = %d, want 403", rec.Code)
	}
	if len(sessions.revoked) != 0 {
		t.Fatalf("refused removals ended sessions: %v", sessions.revoked)
	}
	if rec := remove(ownerPrincipal, memTarget); rec.Code != http.StatusNoContent {
		t.Fatalf("owner removing a viewer: status = %d, want 204: %s", rec.Code, rec.Body.String())
	}
	// The role was all the target's organization sessions stood on.
	if len(sessions.revoked) != 1 || sessions.revoked[0] != memTarget+"@" {
		t.Fatalf("sessions ended = %v, want only %s's organization sessions", sessions.revoked, memTarget)
	}
	if rec := remove(ownerPrincipal, memTarget); rec.Code != http.StatusNotFound {
		t.Fatalf("removing twice: status = %d, want 404", rec.Code)
	}
	last := f.audit.events[len(f.audit.events)-1]
	if last.Action != audit.ActionOrgMembershipRemove || last.OrganizationID != memOrg {
		t.Fatalf("audit = %+v", last)
	}
}

func TestListOrgMemberships_OwnerOnly(t *testing.T) {
	f := newMembershipsFixture(true)
	if rec := membershipRequest(listOrgMembershipsHandler(f.deps), http.MethodGet, "", tenantAdminPrincipal); rec.Code != http.StatusForbidden {
		t.Fatalf("tenant admin: status = %d, want 403", rec.Code)
	}
	rec := membershipRequest(listOrgMembershipsHandler(f.deps), http.MethodGet, "", ownerPrincipal)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), memOwner) {
		t.Fatalf("owner: status = %d body %s", rec.Code, rec.Body.String())
	}
}

// The bootstrap token may add the first owner while the organization has
// none, and is refused like any other unattributed principal afterwards.
func TestCreateOrgMembership_BootstrapTokenAddsOnlyTheFirstOwner(t *testing.T) {
	f := newMembershipsFixture(true)
	delete(f.store.m, memOwner+"/"+memOrg)

	rec := membershipRequest(createOrgMembershipHandler(f.deps), http.MethodPost, grantBody(memTarget, tenancy.OrgRoleViewer), bootstrapPrincipal)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bootstrap granting viewer: status = %d, want 403", rec.Code)
	}
	rec = membershipRequest(createOrgMembershipHandler(f.deps), http.MethodPost, grantBody(memTarget, tenancy.OrgRoleOwner), workloadPrincipal)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("workload token in an ownerless org: status = %d, want 403", rec.Code)
	}
	rec = membershipRequest(createOrgMembershipHandler(f.deps), http.MethodPost, grantBody(memTarget, tenancy.OrgRoleOwner), bootstrapPrincipal)
	if rec.Code != http.StatusCreated {
		t.Fatalf("bootstrap adding the first owner: status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if f.store.m[memTarget+"/"+memOrg] != tenancy.OrgRoleOwner {
		t.Fatal("first owner not stored")
	}
	if ev := f.audit.events[len(f.audit.events)-1]; ev.Metadata["via"] != "bootstrap_token" {
		t.Fatalf("audit = %+v", ev)
	}

	rec = membershipRequest(createOrgMembershipHandler(f.deps), http.MethodPost, grantBody(memAdmin, tenancy.OrgRoleOwner), bootstrapPrincipal)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bootstrap adding a second owner: status = %d, want 403", rec.Code)
	}
	if _, ok := f.store.m[memAdmin+"/"+memOrg]; ok {
		t.Fatal("bootstrap token granted after an owner existed")
	}
	for _, h := range []gin.HandlerFunc{listOrgMembershipsHandler(f.deps), removeOrgMembershipHandler(f.deps)} {
		if rec := membershipRequest(h, http.MethodGet, "", bootstrapPrincipal, gin.Param{Key: "user_id", Value: memTarget}); rec.Code != http.StatusForbidden {
			t.Fatalf("bootstrap on list/remove: status = %d, want 403", rec.Code)
		}
	}
}

// Every org-scoped route refuses a tenant admin with no organization
// membership and admits an owner.
func TestOrgRoutes_RequireAnOrgMembership(t *testing.T) {
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{memOrg: {ID: memOrg, Name: "Acme"}}}
	tenants := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: memOrg}}}
	auditLogger, _ := newRecordingAudit()
	deps := Deps{
		Org: orgStore, Tenancy: tenants, Audit: auditLogger, AuditStore: &fakeAuditStore{},
		Entitlement: &fakeEntitlementChecker{},
	}

	routes := []struct {
		name    string
		handler gin.HandlerFunc
		method  string
		body    string
	}{
		{"rename organization", updateOrganizationHandler(deps), http.MethodPut, `{"name":"Renamed"}`},
		{"create tenant", createOrgTenantHandler(deps), http.MethodPost, `{"name":"n","slug":"s"}`},
		{"org settings", putOrgSettingsHandler(deps), http.MethodPut, `{"settings":{}}`},
		{"org audit events", listOrgAuditEventsHandler(deps), http.MethodGet, ""},
		{"org activity", listOrgActivityHandler(deps), http.MethodGet, ""},
		{"entitlements", getEntitlementsHandler(deps), http.MethodGet, ""},
	}
	for _, r := range routes {
		rec := membershipRequest(r.handler, r.method, r.body, tenantAdminPrincipal)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s as a tenant admin without an org membership: status = %d, want 403", r.name, rec.Code)
		}
		rec = membershipRequest(r.handler, r.method, r.body, bootstrapPrincipal)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s as the bootstrap token: status = %d, want 403", r.name, rec.Code)
		}
	}
	for _, r := range routes {
		rec := membershipRequest(r.handler, r.method, r.body, ownerPrincipal)
		if rec.Code >= 300 {
			t.Errorf("%s as an owner: status = %d: %s", r.name, rec.Code, rec.Body.String())
		}
	}
}
