package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeGitHubUsers gives every login the id "gh-<login>", except the ones that
// name no account or make GitHub fail.
type fakeGitHubUsers struct{}

func (fakeGitHubUsers) ResolveUserID(_ context.Context, login string) (string, error) {
	switch login {
	case "ghost":
		return "", githubauth.ErrGitHubUserNotFound
	case "github-down":
		return "", errors.New("github is down")
	}
	return "gh-" + login, nil
}

// An invite is bound to the account that has the login when it is made.
func TestCreateInviteHandler_BindsTheLoginToItsGitHubID(t *testing.T) {
	post := func(deps Deps, login string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/invites", adminJSONBody(map[string]string{"github_login": login, "role": "publisher"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: "admin", UserID: "admin-1"})
		createInviteHandler(deps)(c)
		return rec
	}
	deps := func(store *fakeMemberTenancy) Deps {
		return Deps{Tenancy: store, RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}}
	}

	store := newFakeMemberTenancy()
	rec := post(deps(store), "octocat")
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	var got tenancy.Invite
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.GitHubUserID != "gh-octocat" {
		t.Fatalf("invite = %+v, %v; want it bound to gh-octocat", got, err)
	}

	for name, tc := range map[string]struct {
		deps   Deps
		login  string
		status int
	}{
		"a login no account has":    {deps(newFakeMemberTenancy()), "ghost", http.StatusUnprocessableEntity},
		"GitHub cannot be asked":    {deps(newFakeMemberTenancy()), "github-down", http.StatusBadGateway},
		"GitHub sign-in is not set": {Deps{Tenancy: newFakeMemberTenancy(), RBAC: rbactest.NewStore()}, "octocat", http.StatusNotImplemented},
	} {
		store := tc.deps.Tenancy.(*fakeMemberTenancy)
		if rec := post(tc.deps, tc.login); rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, tc.status, rec.Body)
		}
		if len(store.invites) != 0 {
			t.Errorf("%s: an invite was created: %v", name, store.invites)
		}
	}
}

func TestCreateInviteHandler(t *testing.T) {
	t.Run("creates a pending invite", func(t *testing.T) {
		deps := Deps{Tenancy: newFakeMemberTenancy(), RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/invites", adminJSONBody(map[string]string{"github_login": "octocat", "role": "publisher"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: "admin", UserID: "admin-1"})

		createInviteHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		var got tenancy.Invite
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.GitHubLogin != "octocat" || got.Role != tenancy.RolePublisher || got.TenantID != "t1" || got.InvitedBy != "admin-1" {
			t.Fatalf("got invite %+v, want login=octocat role=publisher tenantID=t1 invitedBy=admin-1", got)
		}
	})

	t.Run("rejects a missing github_login", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/invites", adminJSONBody(map[string]string{"role": "publisher"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: "admin"})

		createInviteHandler(deps)(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(ft.invites) != 0 {
			t.Fatalf("an invite was created: %v", ft.invites)
		}
	})

	t.Run("rejects an invalid role", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/invites", adminJSONBody(map[string]string{"github_login": "octocat", "role": "superuser"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: "admin"})

		createInviteHandler(deps)(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(ft.invites) != 0 {
			t.Fatalf("an invite was created: %v", ft.invites)
		}
	})

	t.Run("409s a duplicate pending invite for the same login", func(t *testing.T) {
		deps := Deps{Tenancy: newFakeMemberTenancy(), RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}}

		rec1 := httptest.NewRecorder()
		c1, _ := gin.CreateTestContext(rec1)
		c1.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/invites", adminJSONBody(map[string]string{"github_login": "octocat", "role": "publisher"}))
		c1.Request.Header.Set("Content-Type", "application/json")
		c1.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c1.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: "admin"})
		createInviteHandler(deps)(c1)
		if rec1.Code != http.StatusCreated {
			t.Fatalf("first invite: status = %d, want 201 (body: %s)", rec1.Code, rec1.Body.String())
		}

		rec2 := httptest.NewRecorder()
		c2, _ := gin.CreateTestContext(rec2)
		c2.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/invites", adminJSONBody(map[string]string{"github_login": "OctoCat", "role": "publisher"}))
		c2.Request.Header.Set("Content-Type", "application/json")
		c2.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c2.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: "admin"})
		createInviteHandler(deps)(c2)

		if rec2.Code != http.StatusConflict {
			t.Fatalf("duplicate invite: status = %d, want 409 (body: %s)", rec2.Code, rec2.Body.String())
		}
	})
}

func TestListInvitesHandler(t *testing.T) {
	t.Run("lists tenant-scoped pending invites, excluding another tenant's", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{}
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}}

		if _, err := tenancyStore.CreateInvite(context.Background(), "t1", "octocat", tenancy.RolePublisher, "admin-1"); err != nil {
			t.Fatalf("seed invite t1: %v", err)
		}
		if _, err := tenancyStore.CreateInvite(context.Background(), "t2", "someone-else", tenancy.RolePublisher, "admin-2"); err != nil {
			t.Fatalf("seed invite t2: %v", err)
		}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/invites", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})

		listInvitesHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got []tenancy.Invite
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(got) != 1 || got[0].GitHubLogin != "octocat" {
			t.Fatalf("got invites %+v, want exactly [octocat] (t1-scoped)", got)
		}
	})
}

func TestRevokeInviteHandler(t *testing.T) {
	t.Run("revokes a pending invite", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{}
		invite, err := tenancyStore.CreateInvite(context.Background(), "t1", "octocat", tenancy.RolePublisher, "admin-1")
		if err != nil {
			t.Fatalf("seed invite: %v", err)
		}
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/invites/"+invite.ID, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "invite_id", Value: invite.ID}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})

		revokeInviteHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if page, err := tenancyStore.ListInvites(context.Background(), "t1"); err != nil || len(page) != 0 {
			t.Fatalf("ListInvites after revoke: got (%+v, %v), want (empty, nil)", page, err)
		}
	})

	t.Run("404s an invite belonging to a different tenant", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{}
		invite, err := tenancyStore.CreateInvite(context.Background(), "other-tenant", "octocat", tenancy.RolePublisher, "admin-1")
		if err != nil {
			t.Fatalf("seed invite: %v", err)
		}
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/invites/"+invite.ID, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "invite_id", Value: invite.ID}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})

		revokeInviteHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("404s an unknown invite id", func(t *testing.T) {
		deps := Deps{Tenancy: &fakeAdminTenancyStore{}, RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/invites/does-not-exist", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "invite_id", Value: "does-not-exist"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})

		revokeInviteHandler(deps)(c)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

// TestInviteHandlers_RecordAudit confirms create/revoke both write an
// audit.Event, previously missing entirely for both.
func TestInviteHandlers_RecordAudit(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: newFakeMemberTenancy(), RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/invites", adminJSONBody(map[string]string{"github_login": "octocat", "role": "publisher"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: "admin", UserID: "admin-1"})

		createInviteHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 {
			t.Fatalf("got %d audit events, want 1: %+v", len(auditStore.events), auditStore.events)
		}
		if got := auditStore.events[0]; got.Actor != "admin-1" || got.Action != audit.ActionTenantInviteCreate || got.TenantID != "t1" {
			t.Fatalf("event = %+v, want actor=admin-1 action=%s tenant_id=t1", got, audit.ActionTenantInviteCreate)
		}
	})

	t.Run("create records nothing on a duplicate pending invite", func(t *testing.T) {
		tenancyStore := newFakeMemberTenancy()
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}, Audit: auditLogger}

		if _, err := tenancyStore.CreateInvite(context.Background(), "t1", "octocat", tenancy.RolePublisher, "admin-1"); err != nil {
			t.Fatalf("seed invite: %v", err)
		}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/invites", adminJSONBody(map[string]string{"github_login": "octocat", "role": "publisher"}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: "admin", UserID: "admin-1"})

		createInviteHandler(deps)(c)

		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 0 {
			t.Fatalf("got %d audit events on a failed create, want 0", len(auditStore.events))
		}
	})

	t.Run("revoke", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{}
		invite, err := tenancyStore.CreateInvite(context.Background(), "t1", "octocat", tenancy.RolePublisher, "admin-1")
		if err != nil {
			t.Fatalf("seed invite: %v", err)
		}
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/invites/"+invite.ID, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "invite_id", Value: invite.ID}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, UserID: "admin-1"})

		revokeInviteHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionTenantInviteRevoke {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionTenantInviteRevoke)
		}
	})
}
