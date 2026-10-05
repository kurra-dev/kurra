package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestMyTokens_UnattributedPrincipalRefused(t *testing.T) {
	tokens := &fakeMyTokenStore{tokens: []auth.Token{
		{ID: "tok1", TenantID: "t1", CreatedBy: "u1"},
		{ID: "tok2", TenantID: "t1", CreatedBy: ""},
	}}
	tenancyStore := &fakeAdminTenancyStore{
		tenants:     map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}},
		memberships: map[string]bool{"u1|t1": true},
	}
	deps := Deps{Tokens: tokens, Tenancy: tenancyStore}
	unattributed := auth.Principal{TenantID: "t1", OrganizationID: "org1"}

	call := func(h gin.HandlerFunc, method, path string, body any, params gin.Params) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		if body != nil {
			c.Request = httptest.NewRequest(method, path, adminJSONBody(body))
			c.Request.Header.Set("Content-Type", "application/json")
		} else {
			c.Request = httptest.NewRequest(method, path, nil)
		}
		c.Params = params
		c.Set(principalContextKey, unattributed)
		h(c)
		return rec
	}

	if rec := call(listMyTokensHandler(deps), http.MethodGet, "/me/tokens", nil, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("list status = %d, want 403 (%s)", rec.Code, rec.Body)
	}
	if rec := call(createMyTokenHandler(deps), http.MethodPost, "/me/tokens", map[string]string{"name": "x"}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("create status = %d, want 403 (%s)", rec.Code, rec.Body)
	}
	for _, id := range []string{"tok1", "tok2"} {
		rec := call(revokeMyTokenHandler(deps), http.MethodDelete, "/me/tokens/"+id, nil, gin.Params{{Key: "token_id", Value: id}})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("revoke %s status = %d, want 403 (%s)", id, rec.Code, rec.Body)
		}
	}
	if len(tokens.tokens) != 2 {
		t.Fatalf("tokens left = %d, want 2: nothing may be revoked or minted", len(tokens.tokens))
	}
}

func TestCreateToken_EscalationRule(t *testing.T) {
	store, _ := rbacWithUserAdmin(t)
	tokenWriter, err := store.CreateRole(t.Context(), "t1", "token-writer", "", []string{"tokens:write"})
	if err != nil {
		t.Fatal(err)
	}
	caller := principalWithRole(t, store, tokenWriter.ID, uidAlice)

	t.Run("a tokens:write role cannot mint an admin token", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		tokens := &fakeMyTokenStore{}
		deps := Deps{Tenancy: ft, RBAC: store, Tokens: tokens}
		c, rec := memberRequest(t, http.MethodPost, "/tokens", map[string]any{"name": "n", "role": "admin", "permissions": []string{"tokens:write"}}, caller, nil)
		createTokenHandler(deps)(c)
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodePermissionEscalation {
			t.Fatalf("status = %d body %s, want 403 permission_escalation", rec.Code, rec.Body)
		}
		if len(tokens.tokens) != 0 {
			t.Fatal("no token may be minted on an escalation")
		}
	})

	t.Run("the system admin may mint any role", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: store, Tokens: &fakeMyTokenStore{}}
		c, rec := memberRequest(t, http.MethodPost, "/tokens", map[string]any{"name": "n", "role": "admin", "permissions": []string{"tokens:write"}}, principalWithRole(t, store, "admin", uidAlice), nil)
		createTokenHandler(deps)(c)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("cannot attribute a token to a more powerful member", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "bob@example.com"})
		ft.member(uidBob, "t1", "admin")
		tokens := &fakeMyTokenStore{}
		deps := Deps{Tenancy: ft, RBAC: store, Tokens: tokens}
		c, rec := memberRequest(t, http.MethodPost, "/tokens", map[string]any{"name": "n", "role": tokenWriter.Name, "user_id": uidBob, "permissions": []string{"tokens:write"}}, caller, nil)
		createTokenHandler(deps)(c)
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodePermissionEscalation {
			t.Fatalf("status = %d body %s, want 403 permission_escalation", rec.Code, rec.Body)
		}
		if len(tokens.tokens) != 0 {
			t.Fatal("no token may be minted on an escalation")
		}
	})
}

func TestGrantOrgTenantMember_MemberStoreRules(t *testing.T) {
	store, _ := rbacWithUserAdmin(t)
	owner := principalWithRole(t, store, "admin", uidAlice)

	run := func(ft *fakeMemberTenancy, role string) *httptest.ResponseRecorder {
		ft.tenants = map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}}
		deps := Deps{Tenancy: ft, RBAC: store, OrgAccess: orgOwnerAccess("org1", owner.UserID)}
		c, rec := memberRequest(t, http.MethodPost, "/members", map[string]string{"email": "bob@example.com", "role": role}, owner,
			gin.Params{{Key: "org_id", Value: "org1"}})
		grantOrgTenantMemberHandler(deps)(c)
		return rec
	}

	t.Run("new member goes through AddMember with the seat limit", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.addErr = &tenancy.SeatLimitError{Limit: 1, Used: 1}
		rec := run(ft, "reader")
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodeQuotaExceeded {
			t.Fatalf("status = %d body %s, want 403 quota_exceeded", rec.Code, rec.Body)
		}
	})

	t.Run("existing member goes through ChangeMemberRole and the last-admin guard", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "bob@example.com"})
		ft.member(uidBob, "t1", "admin")
		ft.changeErr = tenancy.ErrLastAdmin
		rec := run(ft, "reader")
		if rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusConflict && rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d body %s, want a last-admin refusal", rec.Code, rec.Body)
		}
		if ft.changeUser != uidBob {
			t.Fatalf("changeUser = %q, want ChangeMemberRole called for the member", ft.changeUser)
		}
	})
}
