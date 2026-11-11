package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type fakeSSOAccess struct {
	decides bool
	err     error
}

func (f fakeSSOAccess) RulesDecideTenantAccess(context.Context, string) (bool, error) {
	return f.decides, f.err
}

// While single sign-on's rules decide tenant access, the organization routes
// grant none by hand: not a member, and not the creator of a new tenant.
func TestGrantsRefusedWhileSSODecides(t *testing.T) {
	grant := func(access SSOTenantAccess) (*httptest.ResponseRecorder, *fakeMemberTenancy) {
		ft := newFakeMemberTenancy()
		ft.tenants = map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}}
		deps := Deps{Tenancy: ft, RBAC: rbactest.NewStore(), SSOAccess: access}
		c, rec := newGrantOrgTenantMemberRequest("org1", "t1", map[string]string{"email": "person@example.com", "role": "publisher"})
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", RoleID: "admin"})
		grantOrgTenantMemberHandler(signInAsOrgOwner(c, deps))(c)
		return rec, ft
	}

	rec, ft := grant(fakeSSOAccess{decides: true})
	if rec.Code != http.StatusConflict || decodeErr(t, rec).Error.Code != CodeConflict {
		t.Fatalf("grant with SSO on: status = %d (%s), want 409 conflict", rec.Code, rec.Body)
	}
	if len(ft.users) != 0 {
		t.Fatalf("a member was added despite the refusal: %+v", ft.users)
	}
	if rec, _ := grant(fakeSSOAccess{}); rec.Code != http.StatusOK {
		t.Fatalf("grant with SSO off: status = %d (%s), want 200", rec.Code, rec.Body)
	}
	if rec, _ := grant(fakeSSOAccess{err: errors.New("db down")}); rec.Code != http.StatusInternalServerError {
		t.Fatalf("grant when the lookup fails: status = %d, want 500", rec.Code)
	}

	store, _ := rbacWithUserAdmin(t)
	owner := orgOwner(t, store, "t1")
	create := func(access SSOTenantAccess, body map[string]any) (*httptest.ResponseRecorder, *fakeOrgTenantTenancy) {
		ft := newFakeOrgTenantTenancy(alice)
		deps := orgDeps(ft, store)
		deps.SSOAccess = access
		c, w := orgTenantRequest(t, http.MethodPost, "/x", body, owner, gin.Params{{Key: "org_id", Value: "org1"}})
		createOrgTenantHandler(deps)(c)
		return w, ft
	}

	rec, ft2 := create(fakeSSOAccess{decides: true}, map[string]any{"name": "n", "grant_creator": "admin"})
	if rec.Code != http.StatusConflict || len(ft2.created) != 0 {
		t.Fatalf("create with grant_creator and SSO on: status = %d (%s), %d created; want 409 and none", rec.Code, rec.Body, len(ft2.created))
	}
	if rec, _ := create(fakeSSOAccess{decides: true}, map[string]any{"name": "n"}); rec.Code != http.StatusCreated {
		t.Fatalf("create without grant_creator and SSO on: status = %d (%s), want 201", rec.Code, rec.Body)
	}
}

// While single sign-on's rules decide tenant access, the tenant routes grant
// none by hand either: adding a member and inviting one are refused, and so is
// changing the role of a member single sign-on granted (that would take the
// membership out of the rules' hands). A member added by hand before can
// still have their role changed.
func TestTenantRoutesRefuseHandGrantsWhileSSODecides(t *testing.T) {
	store := rbactest.NewStore()
	admin := principalWithRole(t, store, "admin", uidAlice)

	addUser := func(access SSOTenantAccess) (*httptest.ResponseRecorder, *fakeMemberTenancy) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: store, SSOAccess: access}
		c, rec := memberRequest(t, http.MethodPost, "/api/v1/tenants/t1/users", map[string]string{"email": "hand@example.com", "role": "admin"}, admin, nil)
		createTenantUserHandler(deps)(c)
		return rec, ft
	}
	rec, ft := addUser(fakeSSOAccess{decides: true})
	if rec.Code != http.StatusConflict || decodeErr(t, rec).Error.Code != CodeConflict {
		t.Fatalf("add a member with SSO on: %d (%s), want 409", rec.Code, rec.Body)
	}
	if len(ft.users) != 0 {
		t.Fatalf("a member was added despite the refusal: %+v", ft.users)
	}
	if rec, _ := addUser(fakeSSOAccess{}); rec.Code != http.StatusCreated {
		t.Fatalf("add a member with SSO off: %d (%s), want 201", rec.Code, rec.Body)
	}
	if rec, _ := addUser(fakeSSOAccess{err: errors.New("db down")}); rec.Code != http.StatusInternalServerError {
		t.Fatalf("add a member when the lookup fails: %d, want 500", rec.Code)
	}

	c, rec := memberRequest(t, http.MethodPost, "/api/v1/tenants/t1/invites", map[string]string{"github_login": "octocat", "role": "reader"}, admin, nil)
	createInviteHandler(Deps{Tenancy: newFakeMemberTenancy(), RBAC: store, SSOAccess: fakeSSOAccess{decides: true}})(c)
	if rec.Code != http.StatusConflict {
		t.Fatalf("invite with SSO on: %d (%s), want 409", rec.Code, rec.Body)
	}

	changeRole := func(access SSOTenantAccess, granted map[string]string) (*httptest.ResponseRecorder, *fakeMemberTenancy) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "bob@example.com"})
		ft.member(uidBob, "t1", "reader")
		ft.changeResult = tenancy.RoleChange{Membership: tenancy.Membership{UserID: uidBob, TenantID: "t1", Role: "publisher"}, Changed: true}
		deps := Deps{Tenancy: ft, RBAC: store, SSOAccess: access, SSOGrants: &fakeSSOGrants{granted: granted}}
		c, rec := memberRequest(t, http.MethodPut, "/api/v1/tenants/t1/users/"+uidBob+"/role", map[string]string{"role": "publisher"}, admin, gin.Params{{Key: "user_id", Value: uidBob}})
		putTenantUserRoleHandler(deps)(c)
		return rec, ft
	}
	ssoGranted := map[string]string{uidBob: "Okta"}
	rec, ft = changeRole(fakeSSOAccess{decides: true}, ssoGranted)
	if rec.Code != http.StatusConflict || ft.changeUser != "" {
		t.Fatalf("change an SSO-granted role with SSO on: %d (%s), changed %q; want 409 and no change", rec.Code, rec.Body, ft.changeUser)
	}
	if rec, ft := changeRole(fakeSSOAccess{decides: true}, nil); rec.Code != http.StatusOK || ft.changeUser != uidBob {
		t.Fatalf("change a hand-granted role with SSO on: %d (%s), want 200", rec.Code, rec.Body)
	}
	if rec, _ := changeRole(fakeSSOAccess{}, ssoGranted); rec.Code != http.StatusOK {
		t.Fatalf("change an SSO-granted role with SSO off: %d (%s), want 200", rec.Code, rec.Body)
	}
}
