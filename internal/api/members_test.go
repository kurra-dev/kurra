package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	uidAlice = "11111111-1111-4111-8111-111111111111"
	uidBob   = "22222222-2222-4222-8222-222222222222"
	uidCaro  = "33333333-3333-4333-8333-333333333333"
)

// fakeMemberTenancy is a tenancy.Store plus tenancy.MemberStore that
// records what the handlers asked of it and answers from canned values.
type fakeMemberTenancy struct {
	*fakeAdminTenancyStore
	roleIDs map[string]string // "user|tenant" -> role id (rbactest ids are role names)

	listFilter tenancy.MemberListFilter
	listPage   tenancy.MemberPage
	listErr    error

	addParams tenancy.AddMemberParams
	addErr    error

	changeUser, changeRole string
	changeResult           tenancy.RoleChange
	changeErr              error

	removeUser   string
	removeResult tenancy.MemberRemoval
	removeErr    error

	seatsMembers, seatsInvites int

	inviteMax int
	inviteErr error
}

func newFakeMemberTenancy(users ...tenancy.User) *fakeMemberTenancy {
	f := &fakeMemberTenancy{
		fakeAdminTenancyStore: &fakeAdminTenancyStore{users: map[string]tenancy.User{}, memberships: map[string]bool{}},
		roleIDs:               map[string]string{},
	}
	for _, u := range users {
		f.users[u.ID] = u
	}
	return f
}

func (f *fakeMemberTenancy) member(userID, tenantID, role string) {
	f.memberships[userID+"|"+tenantID] = true
	f.roleIDs[userID+"|"+tenantID] = role
}

func (f *fakeMemberTenancy) GetMembership(ctx context.Context, userID, tenantID string) (tenancy.Membership, error) {
	if !f.memberships[userID+"|"+tenantID] {
		return tenancy.Membership{}, tenancy.ErrNotFound
	}
	id := f.roleIDs[userID+"|"+tenantID]
	return tenancy.Membership{UserID: userID, TenantID: tenantID, Role: tenancy.Role(id), RoleID: id}, nil
}

func (f *fakeMemberTenancy) ListMembers(ctx context.Context, tenantID string, filter tenancy.MemberListFilter) (tenancy.MemberPage, error) {
	f.listFilter = filter
	return f.listPage, f.listErr
}

func (f *fakeMemberTenancy) AddMember(ctx context.Context, p tenancy.AddMemberParams) (tenancy.User, error) {
	f.addParams = p
	if f.addErr != nil {
		return tenancy.User{}, f.addErr
	}
	// Like the real store: an existing user of the organization is reused,
	// otherwise one is created; either way the user becomes a member.
	user, err := f.GetUserByEmail(ctx, p.OrganizationID, p.Email)
	if err != nil {
		user = tenancy.User{ID: uidCaro, OrganizationID: p.OrganizationID, Email: p.Email}
		f.users[user.ID] = user
	}
	f.member(user.ID, p.TenantID, string(p.Role))
	return user, nil
}

func (f *fakeMemberTenancy) ChangeMemberRole(ctx context.Context, tenantID, userID string, role tenancy.Role) (tenancy.RoleChange, error) {
	f.changeUser, f.changeRole = userID, string(role)
	return f.changeResult, f.changeErr
}

func (f *fakeMemberTenancy) RemoveMember(ctx context.Context, tenantID, userID string) (tenancy.MemberRemoval, error) {
	f.removeUser = userID
	return f.removeResult, f.removeErr
}

func (f *fakeMemberTenancy) CountSeats(ctx context.Context, organizationID string) (int, int, error) {
	return f.seatsMembers, f.seatsInvites, nil
}
func (f *fakeMemberTenancy) CreateInviteWithinLimit(ctx context.Context, organizationID, tenantID, githubLogin string, role tenancy.Role, invitedBy string, maxMembers int, opts ...tenancy.InviteOption) (tenancy.Invite, error) {
	f.inviteMax = maxMembers
	if f.inviteErr != nil {
		return tenancy.Invite{}, f.inviteErr
	}
	return f.CreateInvite(ctx, tenantID, githubLogin, role, invitedBy, opts...)
}

var _ tenancy.MemberStore = (*fakeMemberTenancy)(nil)

// rbacWithUserAdmin is the system catalog plus a custom role that can
// manage users but holds far less than admin.
func rbacWithUserAdmin(t *testing.T) (*rbactest.Store, string) {
	t.Helper()
	store := rbactest.NewStore()
	role, err := store.CreateRole(context.Background(), "t1", "user-admin", "", rbactest.Keys(rbac.PermissionUsersRead, rbac.PermissionUsersWrite, rbac.PermissionSessionsRevoke))
	if err != nil {
		t.Fatal(err)
	}
	return store, role.ID
}

func principalWithRole(t *testing.T, store *rbactest.Store, roleID, userID string) auth.Principal {
	t.Helper()
	perms, err := store.PermissionsForRole(context.Background(), roleID)
	if err != nil {
		t.Fatal(err)
	}
	return auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: userID, Role: tenancy.Role(roleID), RoleID: roleID, Permissions: perms}
}

func memberRequest(t *testing.T, method, path string, body any, principal auth.Principal, params gin.Params) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	var req *http.Request
	if body != nil {
		req = httptest.NewRequest(method, path, adminJSONBody(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	c.Request = req
	c.Params = append(gin.Params{{Key: "tenant_id", Value: "t1"}}, params...)
	c.Set(principalContextKey, principal)
	return c, rec
}

func TestEscalation_GrantAndModify(t *testing.T) {
	store, userAdmin := rbacWithUserAdmin(t)
	caller := principalWithRole(t, store, userAdmin, uidAlice)

	t.Run("create user: cannot grant a role beyond the caller's", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPost, "/users", map[string]string{"email": "x@example.com", "role": "admin"}, caller, nil)
		createTenantUserHandler(deps)(c)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		e := decodeErr(t, rec)
		if e.Error.Code != CodePermissionEscalation || len(e.Error.Details) == 0 || e.Error.Details[0].Field != "permissions" {
			t.Fatalf("error = %+v, want permission_escalation with permission keys in details", e)
		}
		if ft.addParams.Email != "" {
			t.Fatal("AddMember must not be called on an escalation")
		}
	})

	t.Run("create user: even reader is beyond a caller who lacks some of its permissions", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPost, "/users", map[string]string{"email": "x@example.com", "role": "reader"}, caller, nil)
		createTenantUserHandler(deps)(c)
		// reader holds permissions the user-admin custom role lacks.
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403: user-admin does not hold every reader permission (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("create user: the system admin may grant any role", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPost, "/users", map[string]string{"email": "x@example.com", "role": "admin"}, principalWithRole(t, store, "admin", uidAlice), nil)
		createTenantUserHandler(deps)(c)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("role change: cannot demote or promote a more powerful member", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "bob@example.com"})
		ft.member(uidBob, "t1", "admin")
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPut, "/users/"+uidBob+"/role", map[string]string{"role": "user-admin"}, caller, gin.Params{{Key: "user_id", Value: uidBob}})
		putTenantUserRoleHandler(deps)(c)
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodePermissionEscalation {
			t.Fatalf("status = %d body %s, want 403 permission_escalation", rec.Code, rec.Body)
		}
		if ft.changeUser != "" {
			t.Fatal("ChangeMemberRole must not be called")
		}
	})

	t.Run("role change: cannot grant above the caller", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "bob@example.com"})
		ft.member(uidBob, "t1", userAdmin)
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPut, "/users/"+uidBob+"/role", map[string]string{"role": "admin"}, caller, gin.Params{{Key: "user_id", Value: uidBob}})
		putTenantUserRoleHandler(deps)(c)
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodePermissionEscalation {
			t.Fatalf("status = %d body %s, want 403 permission_escalation", rec.Code, rec.Body)
		}
	})

	t.Run("role change: an equal-or-lower member may be changed to a role the caller holds", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "bob@example.com"})
		ft.member(uidBob, "t1", userAdmin)
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		// A custom role identical to the caller's: nothing escalates.
		c, rec := memberRequest(t, http.MethodPut, "/users/"+uidBob+"/role", map[string]string{"role": "user-admin"}, caller, gin.Params{{Key: "user_id", Value: uidBob}})
		ft.changeResult = tenancy.RoleChange{Membership: tenancy.Membership{UserID: uidBob, TenantID: "t1", Role: "user-admin"}, Changed: false}
		putTenantUserRoleHandler(deps)(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("remove: cannot remove a more powerful member", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "bob@example.com"})
		ft.member(uidBob, "t1", "admin")
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodDelete, "/users/"+uidBob, nil, caller, gin.Params{{Key: "user_id", Value: uidBob}})
		removeTenantUserHandler(deps)(c)
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodePermissionEscalation {
			t.Fatalf("status = %d body %s, want 403 permission_escalation", rec.Code, rec.Body)
		}
		if ft.removeUser != "" {
			t.Fatal("RemoveMember must not be called")
		}
	})

	t.Run("remove: the system admin may remove anyone", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "bob@example.com"})
		ft.member(uidBob, "t1", "admin")
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, _ := memberRequest(t, http.MethodDelete, "/users/"+uidBob, nil, principalWithRole(t, store, "admin", uidAlice), gin.Params{{Key: "user_id", Value: uidBob}})
		removeTenantUserHandler(deps)(c)
		if ft.removeUser != uidBob || c.Writer.Status() != http.StatusNoContent {
			t.Fatalf("removeUser = %q status = %d, want a 204 removal", ft.removeUser, c.Writer.Status())
		}
	})

	t.Run("invite: cannot invite into a role beyond the caller's", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPost, "/invites", map[string]string{"github_login": "octo", "role": "admin"}, caller, nil)
		createInviteHandler(deps)(c)
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodePermissionEscalation {
			t.Fatalf("status = %d body %s, want 403 permission_escalation", rec.Code, rec.Body)
		}
	})
}

func TestCreateTenantUser_RoleConflictAndSeatLimit(t *testing.T) {
	store := rbactest.NewStore()
	admin := principalWithRole(t, store, "admin", uidAlice)

	t.Run("defaults to reader and passes the role and limit to the store", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{
			Tenancy: ft, RBAC: store,
			Org:         &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}},
			Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxMembers: 7}},
		}
		c, rec := memberRequest(t, http.MethodPost, "/users", map[string]string{"email": "new@example.com"}, admin, nil)
		createTenantUserHandler(deps)(c)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		if ft.addParams.Role != tenancy.RoleReader || ft.addParams.MaxMembers != 7 || ft.addParams.OrganizationID != "org1" || ft.addParams.TenantID != "t1" {
			t.Fatalf("AddMember params = %+v", ft.addParams)
		}
		var got tenantUserResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Role != "reader" || got.Email != "new@example.com" {
			t.Fatalf("response = %+v %v", got, err)
		}
	})

	t.Run("a role in the body is used, with the license's limit", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{
			Tenancy: ft, RBAC: store,
			Org:         &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}},
			Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxMembers: 20}},
		}
		c, rec := memberRequest(t, http.MethodPost, "/users", map[string]string{"email": "new@example.com", "role": "publisher"}, admin, nil)
		createTenantUserHandler(deps)(c)
		if rec.Code != http.StatusCreated || ft.addParams.Role != tenancy.RolePublisher || ft.addParams.MaxMembers != 20 {
			t.Fatalf("status = %d params = %+v", rec.Code, ft.addParams)
		}
	})

	t.Run("unlimited when nothing sets a limit", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, _ := memberRequest(t, http.MethodPost, "/users", map[string]string{"email": "new@example.com"}, admin, nil)
		createTenantUserHandler(deps)(c)
		if ft.addParams.MaxMembers != 0 {
			t.Fatalf("MaxMembers = %d, want 0 (unlimited)", ft.addParams.MaxMembers)
		}
	})

	t.Run("an existing member is a 409 on the email field", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.addErr = tenancy.ErrMemberExists
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPost, "/users", map[string]string{"email": "dup@example.com"}, admin, nil)
		createTenantUserHandler(deps)(c)
		e := decodeErr(t, rec)
		if rec.Code != http.StatusConflict || e.Error.Code != CodeConflict || len(e.Error.Details) != 1 || e.Error.Details[0].Field != "email" {
			t.Fatalf("status = %d error = %+v, want 409 conflict on email", rec.Code, e)
		}
	})

	t.Run("the seat limit is a 403 quota_exceeded", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.addErr = &tenancy.SeatLimitError{Limit: 5, Used: 5}
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPost, "/users", map[string]string{"email": "new@example.com"}, admin, nil)
		createTenantUserHandler(deps)(c)
		e := decodeErr(t, rec)
		if rec.Code != http.StatusForbidden || e.Error.Code != CodeQuotaExceeded || !strings.Contains(e.Error.Message, "5 of 5") {
			t.Fatalf("status = %d error = %+v, want 403 quota_exceeded naming 5 of 5", rec.Code, e)
		}
	})

	t.Run("a bad role and a missing email are 422", func(t *testing.T) {
		deps := Deps{Tenancy: newFakeMemberTenancy(), RBAC: store}
		c, rec := memberRequest(t, http.MethodPost, "/users", map[string]string{"email": "a@example.com", "role": "nope"}, admin, nil)
		createTenantUserHandler(deps)(c)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("bad role status = %d", rec.Code)
		}
		c, rec = memberRequest(t, http.MethodPost, "/users", map[string]string{"email": " "}, admin, nil)
		createTenantUserHandler(deps)(c)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("missing email status = %d", rec.Code)
		}
	})
}

func TestListTenantUsers_FiltersAndFields(t *testing.T) {
	store := rbactest.NewStore()
	reader := principalWithRole(t, store, "reader", uidAlice)
	now := time.Now()

	t.Run("parses filters, sort and paging into the store filter", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.listPage = tenancy.MemberPage{Total: 0}
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodGet, "/users?q=%20Ali%20&role=admin,publisher&role=auditor&activity=never&activity=inactive&sort=last_active_at&dir=asc&limit=25&cursor=abc", nil, reader, nil)
		listTenantUsersHandler(deps)(c)
		// "abc" is the fake's problem, not the parser's: the store is asked.
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		f := ft.listFilter
		if f.Q != "Ali" || strings.Join(f.Roles, ",") != "admin,publisher,auditor" || strings.Join(f.Activity, ",") != "never,inactive" ||
			f.Sort != "last_active_at" || f.Dir != "asc" || f.Limit != 25 || f.Cursor != "abc" || f.All {
			t.Fatalf("filter = %+v", f)
		}
	})

	t.Run("without limit or cursor the whole list is asked for", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, _ := memberRequest(t, http.MethodGet, "/users", nil, reader, nil)
		listTenantUsersHandler(deps)(c)
		if !ft.listFilter.All {
			t.Fatalf("filter = %+v, want All", ft.listFilter)
		}
	})

	t.Run("unknown values are 422 on the field", func(t *testing.T) {
		for _, q := range []string{"role=nope", "activity=sometimes", "sort=name", "dir=up", "q=" + strings.Repeat("x", 201)} {
			ft := newFakeMemberTenancy()
			deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
			c, rec := memberRequest(t, http.MethodGet, "/users?"+q, nil, reader, nil)
			listTenantUsersHandler(deps)(c)
			if rec.Code != http.StatusUnprocessableEntity || decodeErr(t, rec).Error.Code != CodeValidationError {
				t.Errorf("%.20s: status = %d, want 422", q, rec.Code)
			}
		}
	})

	t.Run("an invalid cursor is a 400", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.listErr = errInvalidCursor
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodGet, "/users?cursor=zzz", nil, reader, nil)
		listTenantUsersHandler(deps)(c)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("returns the new fields and the filtered total", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.listPage = tenancy.MemberPage{
			Total: 41, HasMore: true, NextCursor: "next",
			Records: []tenancy.Member{{
				User: tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "bob@example.com", CreatedAt: now},
				Role: "publisher", LastActiveAt: &now, LastLoginAt: &now, SessionCount: 2, TokenCount: 3,
				AuthProviders: []string{"github"}, DisplayName: "Bob", Login: "bob-gh", Status: tenancy.MemberStatusActive,
			}},
		}
		deps := Deps{Tenancy: ft, RBAC: store, Sessions: &pgBackedSessions{}}
		c, rec := memberRequest(t, http.MethodGet, "/users?limit=1", nil, reader, nil)
		listTenantUsersHandler(deps)(c)
		var body struct {
			Data []map[string]any `json:"data"`
			Meta map[string]any   `json:"meta"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		row := body.Data[0]
		for k, want := range map[string]any{
			"role": "publisher", "status": "active", "display_name": "Bob", "login": "bob-gh",
			"session_count": float64(2), "token_count": float64(3),
		} {
			if row[k] != want {
				t.Errorf("%s = %v, want %v", k, row[k], want)
			}
		}
		if p, _ := row["auth_providers"].([]any); len(p) != 1 || p[0] != "github" {
			t.Errorf("auth_providers = %v", row["auth_providers"])
		}
		if row["last_login_at"] == nil || row["last_active_at"] == nil {
			t.Errorf("row = %v, want last_login_at and last_active_at", row)
		}
		if body.Meta["total"] != float64(41) || body.Meta["has_more"] != true || body.Meta["next_cursor"] != "next" {
			t.Errorf("meta = %v", body.Meta)
		}
	})

	t.Run("a zero token count is still present; session_count is left out when sessions are not in Postgres", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.listPage = tenancy.MemberPage{Records: []tenancy.Member{{User: tenancy.User{ID: uidBob, Email: "bob@example.com"}, Role: "publisher", Status: tenancy.MemberStatusPending}}}
		seen := now.Add(-time.Hour)
		deps := Deps{Tenancy: ft, RBAC: store, Sessions: &fakeLastActiveSessionStore{lastSeen: map[string]time.Time{uidBob: seen}}}
		c, rec := memberRequest(t, http.MethodGet, "/users", nil, reader, nil)
		listTenantUsersHandler(deps)(c)
		var body struct {
			Data []map[string]any `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		row := body.Data[0]
		if v, ok := row["token_count"]; !ok || v != float64(0) {
			t.Errorf("token_count = %v (present %v), want 0", v, ok)
		}
		if _, ok := row["session_count"]; ok {
			t.Error("session_count present for a store that keeps sessions outside Postgres")
		}
		if row["last_active_at"] == nil || row["status"] != "active" {
			t.Errorf("row = %v, want the session store's last-seen overlaid and the member active", row)
		}
	})
}

type fakeSSOGrants struct {
	granted map[string]string
	err     error
	calls   int
	tenant  string
	asked   []string
}

func (f *fakeSSOGrants) SSOGrantedMemberships(ctx context.Context, tenantID string, userIDs []string) (map[string]string, error) {
	f.calls++
	f.tenant, f.asked = tenantID, userIDs
	return f.granted, f.err
}

func TestListTenantUsers_MarksSSOGranted(t *testing.T) {
	store := rbactest.NewStore()
	reader := principalWithRole(t, store, "reader", uidAlice)
	page := tenancy.MemberPage{Records: []tenancy.Member{
		{User: tenancy.User{ID: uidBob, Email: "bob@example.com"}, Role: "publisher"},
		{User: tenancy.User{ID: uidCaro, Email: "caro@example.com"}, Role: "reader"},
	}}
	decode := func(t *testing.T, rec *httptest.ResponseRecorder) []map[string]any {
		t.Helper()
		var body struct {
			Data []map[string]any `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Data
	}

	t.Run("one lookup for the page; only granted members carry the connection", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.listPage = page
		grants := &fakeSSOGrants{granted: map[string]string{uidCaro: "Okta"}}
		deps := Deps{Tenancy: ft, RBAC: store, SSOGrants: grants}
		c, rec := memberRequest(t, http.MethodGet, "/users", nil, reader, nil)
		listTenantUsersHandler(deps)(c)
		rows := decode(t, rec)
		if rec.Code != http.StatusOK || len(rows) != 2 {
			t.Fatalf("status = %d rows = %v", rec.Code, rows)
		}
		if grants.calls != 1 || grants.tenant != "t1" || !reflect.DeepEqual(grants.asked, []string{uidBob, uidCaro}) {
			t.Fatalf("lookup = %d calls, tenant %q, users %v", grants.calls, grants.tenant, grants.asked)
		}
		if _, ok := rows[0]["sso_connection"]; ok {
			t.Errorf("hand-added member carries sso_connection: %v", rows[0])
		}
		if rows[1]["sso_connection"] != "Okta" {
			t.Errorf("sso_connection = %v, want Okta", rows[1]["sso_connection"])
		}
	})

	t.Run("without a source no member is marked", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.listPage = page
		c, rec := memberRequest(t, http.MethodGet, "/users", nil, reader, nil)
		listTenantUsersHandler(Deps{Tenancy: ft, RBAC: store})(c)
		for _, row := range decode(t, rec) {
			if _, ok := row["sso_connection"]; ok {
				t.Errorf("row = %v, want no sso_connection", row)
			}
		}
	})

	t.Run("an empty page asks nothing", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		grants := &fakeSSOGrants{}
		c, rec := memberRequest(t, http.MethodGet, "/users", nil, reader, nil)
		listTenantUsersHandler(Deps{Tenancy: ft, RBAC: store, SSOGrants: grants})(c)
		if rec.Code != http.StatusOK || grants.calls != 0 {
			t.Fatalf("status = %d, calls = %d", rec.Code, grants.calls)
		}
	})

	t.Run("a failed lookup is a 500", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.listPage = page
		grants := &fakeSSOGrants{err: context.DeadlineExceeded}
		c, rec := memberRequest(t, http.MethodGet, "/users", nil, reader, nil)
		listTenantUsersHandler(Deps{Tenancy: ft, RBAC: store, SSOGrants: grants})(c)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
	})
}

type pgBackedSessions struct{ fakeAdminSessionStore }

func (*pgBackedSessions) SessionsInTable() bool { return true }

var errInvalidCursor = pagination.ErrInvalidCursor

func TestPutTenantUserRole_LastAdminAndAudit(t *testing.T) {
	store := rbactest.NewStore()
	admin := principalWithRole(t, store, "admin", uidAlice)

	t.Run("last admin is a 409 with a details entry", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "b@example.com"})
		ft.member(uidBob, "t1", "admin")
		ft.changeErr = tenancy.ErrLastAdmin
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPut, "/users/"+uidBob+"/role", map[string]string{"role": "publisher"}, admin, gin.Params{{Key: "user_id", Value: uidBob}})
		putTenantUserRoleHandler(deps)(c)
		e := decodeErr(t, rec)
		if rec.Code != http.StatusConflict || e.Error.Code != CodeConflict || len(e.Error.Details) != 1 || !strings.Contains(e.Error.Message, "last admin") {
			t.Fatalf("status = %d error = %+v", rec.Code, e)
		}
	})

	t.Run("the caller demoting themself when they are the last admin is the same 409", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidAlice, OrganizationID: "org1", Email: "a@example.com"})
		ft.member(uidAlice, "t1", "admin")
		ft.changeErr = tenancy.ErrLastAdmin
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPut, "/users/"+uidAlice+"/role", map[string]string{"role": "reader"}, admin, gin.Params{{Key: "user_id", Value: uidAlice}})
		putTenantUserRoleHandler(deps)(c)
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409", rec.Code)
		}
	})

	t.Run("non-members, bad ids and bad roles", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPut, "/users/"+uidBob+"/role", map[string]string{"role": "publisher"}, admin, gin.Params{{Key: "user_id", Value: uidBob}})
		putTenantUserRoleHandler(deps)(c)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("non-member status = %d", rec.Code)
		}
		c, rec = memberRequest(t, http.MethodPut, "/users/x/role", map[string]string{"role": "publisher"}, admin, gin.Params{{Key: "user_id", Value: "x"}})
		putTenantUserRoleHandler(deps)(c)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("bad id status = %d", rec.Code)
		}
		c, rec = memberRequest(t, http.MethodPut, "/users/"+uidBob+"/role", map[string]string{"role": "zzz"}, admin, gin.Params{{Key: "user_id", Value: uidBob}})
		putTenantUserRoleHandler(deps)(c)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("bad role status = %d", rec.Code)
		}
	})

	t.Run("withdrawn invites leave the response and the audit text unchanged", func(t *testing.T) {
		run := func(invitesRevoked int) (string, audit.Event) {
			ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "b@example.com"})
			ft.member(uidBob, "t1", "publisher")
			ft.changeResult = tenancy.RoleChange{Membership: tenancy.Membership{UserID: uidBob, TenantID: "t1", Role: "reader"}, PreviousRole: "publisher", Changed: true, TokensRevoked: 2, InvitesRevoked: invitesRevoked}
			logger, events := newRecordingAudit()
			deps := Deps{Tenancy: ft, RBAC: store, Audit: logger}
			c, rec := memberRequest(t, http.MethodPut, "/users/"+uidBob+"/role", map[string]string{"role": "reader"}, admin, gin.Params{{Key: "user_id", Value: uidBob}})
			putTenantUserRoleHandler(deps)(c)
			if rec.Code != http.StatusOK || len(events.events) != 1 {
				t.Fatalf("status = %d events = %d", rec.Code, len(events.events))
			}
			return rec.Body.String(), events.events[0]
		}
		bodyNone, evNone := run(0)
		bodySome, evSome := run(3)
		if bodyNone != bodySome || !reflect.DeepEqual(evNone.Metadata, evSome.Metadata) {
			t.Fatalf("invites revoked changed the output:\n%s | %+v\n%s | %+v", bodyNone, evNone, bodySome, evSome)
		}
	})

	t.Run("the audit event records the revoked token count", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "b@example.com"})
		ft.member(uidBob, "t1", "publisher")
		ft.changeResult = tenancy.RoleChange{Membership: tenancy.Membership{UserID: uidBob, TenantID: "t1", Role: "reader"}, PreviousRole: "publisher", Changed: true, TokensRevoked: 2}
		logger, events := newRecordingAudit()
		deps := Deps{Tenancy: ft, RBAC: store, Audit: logger}
		c, rec := memberRequest(t, http.MethodPut, "/users/"+uidBob+"/role", map[string]string{"role": "reader"}, admin, gin.Params{{Key: "user_id", Value: uidBob}})
		putTenantUserRoleHandler(deps)(c)
		if rec.Code != http.StatusOK || len(events.events) != 1 {
			t.Fatalf("status = %d events = %d", rec.Code, len(events.events))
		}
		ev := events.events[0]
		wantChanges := map[string]any{"role": map[string]any{"old": "publisher", "new": "reader"}}
		if ev.Action != audit.ActionTenantUserRoleUpdate || ev.Detail != "" || ev.Metadata["tokens_revoked"] != float64(2) ||
			ev.Metadata["target_user_id"] != uidBob || !reflect.DeepEqual(ev.Metadata[audit.MetaChanges], wantChanges) {
			t.Fatalf("event = %+v", ev)
		}
	})
}

func TestRemoveTenantUser_RevokesAndAudits(t *testing.T) {
	store := rbactest.NewStore()
	admin := principalWithRole(t, store, "admin", uidAlice)

	t.Run("last admin is a 409", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "b@example.com"})
		ft.member(uidBob, "t1", "admin")
		ft.removeErr = tenancy.ErrLastAdmin
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodDelete, "/users/"+uidBob, nil, admin, gin.Params{{Key: "user_id", Value: uidBob}})
		removeTenantUserHandler(deps)(c)
		if rec.Code != http.StatusConflict || decodeErr(t, rec).Error.Code != CodeConflict {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	// The owner keeps their organization role and signs in to an
	// organization session, so a tenant admin may remove their last tenant.
	t.Run("an organization owner's last tenant can be removed", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "b@example.com"})
		ft.tenants = map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}}
		ft.member(uidBob, "t1", "reader")
		om := newFakeOrgMemberships()
		om.m[uidBob+"/org1"] = tenancy.OrgRoleOwner
		c, _ := memberRequest(t, http.MethodDelete, "/users/"+uidBob, nil, admin, gin.Params{{Key: "user_id", Value: uidBob}})
		removeTenantUserHandler(Deps{Tenancy: ft, RBAC: store, OrgMemberships: om})(c)
		if c.Writer.Status() != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", c.Writer.Status())
		}
	})

	t.Run("cannot remove yourself", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodDelete, "/users/"+uidAlice, nil, admin, gin.Params{{Key: "user_id", Value: uidAlice}})
		removeTenantUserHandler(deps)(c)
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodeForbidden {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	t.Run("sessions outside the table are ended and counted; the audit event has the counts", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "b@example.com"})
		ft.member(uidBob, "t1", "publisher")
		ft.removeResult = tenancy.MemberRemoval{SessionsRevoked: 0, TokensRevoked: 4}
		sessions := &fakeAdminSessionStore{sessions: map[string]session.Session{
			"s1": {ID: "s1", UserID: uidBob, TenantID: "t1"},
			"s2": {ID: "s2", UserID: uidBob, TenantID: "t1"},
			"s3": {ID: "s3", UserID: uidBob, TenantID: "other"},
		}}
		logger, events := newRecordingAudit()
		deps := Deps{Tenancy: ft, RBAC: store, Sessions: sessions, Audit: logger}
		c, _ := memberRequest(t, http.MethodDelete, "/users/"+uidBob, nil, admin, gin.Params{{Key: "user_id", Value: uidBob}})
		removeTenantUserHandler(deps)(c)
		if c.Writer.Status() != http.StatusNoContent {
			t.Fatalf("status = %d", c.Writer.Status())
		}
		if len(sessions.revokedForUserInTenant) != 1 || sessions.revokedForUserInTenant[0] != uidBob+"|t1" || len(sessions.revokedForUser) != 0 {
			t.Fatalf("session revocations = %v / org-wide %v, want one tenant-scoped call", sessions.revokedForUserInTenant, sessions.revokedForUser)
		}
		if _, ok := sessions.sessions["s3"]; !ok {
			t.Fatal("another tenant's session was revoked")
		}
		ev := events.events[0]
		if ev.Action != audit.ActionTenantUserRemove || ev.Metadata["sessions_revoked"] != float64(2) || ev.Metadata["tokens_revoked"] != float64(4) ||
			ev.Metadata["target_user_id"] != uidBob || ev.Detail != "" {
			t.Fatalf("event = %+v", ev)
		}
	})

	t.Run("withdrawn invites leave the status and the audit text unchanged", func(t *testing.T) {
		run := func(invitesRevoked int) audit.Event {
			ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "b@example.com"})
			ft.member(uidBob, "t1", "publisher")
			ft.removeResult = tenancy.MemberRemoval{SessionsRevoked: 1, TokensRevoked: 1, InvitesRevoked: invitesRevoked}
			logger, events := newRecordingAudit()
			deps := Deps{Tenancy: ft, RBAC: store, Sessions: &pgBackedSessions{}, Audit: logger}
			c, _ := memberRequest(t, http.MethodDelete, "/users/"+uidBob, nil, admin, gin.Params{{Key: "user_id", Value: uidBob}})
			removeTenantUserHandler(deps)(c)
			if c.Writer.Status() != http.StatusNoContent || len(events.events) != 1 {
				t.Fatalf("status = %d events = %d", c.Writer.Status(), len(events.events))
			}
			return events.events[0]
		}
		evNone, evSome := run(0), run(2)
		if !reflect.DeepEqual(evNone.Metadata, evSome.Metadata) {
			t.Fatalf("invites revoked changed the audit event: %+v vs %+v", evNone, evSome)
		}
	})

	t.Run("a Postgres-held session count comes from the store", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "b@example.com"})
		ft.member(uidBob, "t1", "publisher")
		ft.removeResult = tenancy.MemberRemoval{SessionsRevoked: 3, TokensRevoked: 1}
		logger, events := newRecordingAudit()
		deps := Deps{Tenancy: ft, RBAC: store, Sessions: &pgBackedSessions{}, Audit: logger}
		c, _ := memberRequest(t, http.MethodDelete, "/users/"+uidBob, nil, admin, gin.Params{{Key: "user_id", Value: uidBob}})
		removeTenantUserHandler(deps)(c)
		if events.events[0].Metadata["sessions_revoked"] != float64(3) {
			t.Fatalf("event = %+v, want sessions_revoked 3", events.events[0])
		}
	})
}

func TestMemberSessions(t *testing.T) {
	store := rbactest.NewStore()
	admin := principalWithRole(t, store, "admin", uidAlice)
	admin.SessionID = "s-current"
	now := time.Now()

	newDeps := func() (Deps, *fakeAdminSessionStore, *fakeMemberTenancy) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "b@example.com"})
		ft.member(uidBob, "t1", "publisher")
		sessions := &fakeAdminSessionStore{sessions: map[string]session.Session{
			"s-current": {ID: "s-current", UserID: uidBob, TenantID: "t1", CreatedAt: now, LastSeenAt: now, UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36", IP: "10.0.0.1"},
			"s-other":   {ID: "s-other", UserID: uidBob, TenantID: "t1", CreatedAt: now, LastSeenAt: now, UserAgent: "curl/8", IP: "10.0.0.2"},
			"s-sibling": {ID: "s-sibling", UserID: uidBob, TenantID: "t2", CreatedAt: now, LastSeenAt: now},
		}}
		return Deps{Tenancy: ft, RBAC: store, Sessions: sessions}, sessions, ft
	}

	t.Run("lists this tenant's sessions only, marks the current one, summarizes the agent", func(t *testing.T) {
		deps, _, _ := newDeps()
		c, rec := memberRequest(t, http.MethodGet, "/users/"+uidBob+"/sessions", nil, admin, gin.Params{{Key: "user_id", Value: uidBob}})
		listTenantUserSessionsHandler(deps)(c)
		var body struct {
			Data []memberSessionResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("status = %d err = %v", rec.Code, err)
		}
		if len(body.Data) != 2 {
			t.Fatalf("sessions = %+v, want the 2 in tenant t1", body.Data)
		}
		for _, s := range body.Data {
			switch s.ID {
			case "s-current":
				if !s.IsCurrent || s.UserAgentSummary != "Chrome on macOS" || s.IP != "10.0.0.1" {
					t.Errorf("current = %+v", s)
				}
			case "s-other":
				if s.IsCurrent {
					t.Errorf("other flagged current: %+v", s)
				}
			default:
				t.Errorf("unexpected session %s", s.ID)
			}
		}
	})

	t.Run("the ip is only shown to callers who may revoke sessions or write users", func(t *testing.T) {
		deps, _, _ := newDeps()
		reader := principalWithRole(t, store, "reader", uidCaro)
		c, rec := memberRequest(t, http.MethodGet, "/users/"+uidBob+"/sessions", nil, reader, gin.Params{{Key: "user_id", Value: uidBob}})
		listTenantUserSessionsHandler(deps)(c)
		if strings.Contains(rec.Body.String(), "10.0.0.") || strings.Contains(rec.Body.String(), `"ip"`) {
			t.Fatalf("ip leaked to a reader caller: %s", rec.Body)
		}
	})

	t.Run("a user of another tenant or a bad id is a 404", func(t *testing.T) {
		deps, _, _ := newDeps()
		for _, id := range []string{uidCaro, "nope"} {
			c, rec := memberRequest(t, http.MethodGet, "/users/"+id+"/sessions", nil, admin, gin.Params{{Key: "user_id", Value: id}})
			listTenantUserSessionsHandler(deps)(c)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s: status = %d, want 404", id, rec.Code)
			}
		}
	})

	t.Run("revoke ends one session and audits it", func(t *testing.T) {
		deps, sessions, _ := newDeps()
		logger, events := newRecordingAudit()
		deps.Audit = logger
		c, _ := memberRequest(t, http.MethodDelete, "/users/"+uidBob+"/sessions/s-other", nil, admin, gin.Params{{Key: "user_id", Value: uidBob}, {Key: "session_id", Value: "s-other"}})
		revokeTenantUserSessionHandler(deps)(c)
		if c.Writer.Status() != http.StatusNoContent {
			t.Fatalf("status = %d", c.Writer.Status())
		}
		if _, ok := sessions.sessions["s-other"]; ok || len(sessions.sessions) != 2 {
			t.Fatalf("sessions left = %v, want only the other two", sessions.sessions)
		}
		if len(events.events) != 1 || events.events[0].Action != audit.ActionSessionRevoke || events.events[0].Metadata["session_id"] != "s-other" {
			t.Fatalf("events = %+v", events.events)
		}
	})

	t.Run("a session of another tenant or user is a 404 and stays live", func(t *testing.T) {
		deps, sessions, _ := newDeps()
		for _, id := range []string{"s-sibling", "nope"} {
			c, rec := memberRequest(t, http.MethodDelete, "/users/"+uidBob+"/sessions/"+id, nil, admin, gin.Params{{Key: "user_id", Value: uidBob}, {Key: "session_id", Value: id}})
			revokeTenantUserSessionHandler(deps)(c)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s: status = %d, want 404", id, rec.Code)
			}
		}
		if _, ok := sessions.sessions["s-sibling"]; !ok {
			t.Fatal("a sibling tenant's session was revoked")
		}
	})
}

func TestMemberSessionRoutes_AreGatedAndOnlyRegisteredWithSessions(t *testing.T) {
	store := rbactest.NewStore()
	ft := newFakeMemberTenancy(tenancy.User{ID: uidBob, OrganizationID: "org1", Email: "b@example.com"})
	ft.member(uidBob, "t1", "publisher")

	// A registered admin route answers an unauthenticated request with
	// 401; an unregistered path is a plain 404.
	hasRoute := func(deps Deps, method, path string) bool {
		rec := httptest.NewRecorder()
		NewRouter(deps).ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec.Code != http.StatusNotFound
	}
	with := Deps{Tenancy: ft, RBAC: store, Sessions: &fakeAdminSessionStore{}}
	without := Deps{Tenancy: ft, RBAC: store}
	for _, route := range [][2]string{
		{http.MethodGet, "/api/v1/tenants/t1/users/" + uidBob + "/sessions"},
		{http.MethodDelete, "/api/v1/tenants/t1/users/" + uidBob + "/sessions/s1"},
	} {
		if !hasRoute(with, route[0], route[1]) {
			t.Errorf("%s %s not registered with a session store", route[0], route[1])
		}
		if hasRoute(without, route[0], route[1]) {
			t.Errorf("%s %s registered without a session store", route[0], route[1])
		}
	}
}

func TestInvites_SeatLimitAndInviterEmail(t *testing.T) {
	store := rbactest.NewStore()
	admin := principalWithRole(t, store, "admin", uidAlice)

	t.Run("a created invite carries the inviter's email and expired=false", func(t *testing.T) {
		ft := newFakeMemberTenancy(tenancy.User{ID: uidAlice, OrganizationID: "org1", Email: "alice@example.com"})
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}, Org: &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}, Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxMembers: 4}}}
		c, rec := memberRequest(t, http.MethodPost, "/invites", map[string]string{"github_login": "octo", "role": "publisher"}, admin, nil)
		createInviteHandler(deps)(c)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		var inv map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &inv)
		if inv["invited_by_email"] != "alice@example.com" || inv["expired"] != false {
			t.Fatalf("invite = %v", inv)
		}
		if ft.inviteMax != 4 {
			t.Fatalf("limit passed = %d, want the organization's 4", ft.inviteMax)
		}
	})

	t.Run("the seat limit is a 403 quota_exceeded", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.inviteErr = &tenancy.SeatLimitError{Limit: 3, Used: 3}
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPost, "/invites", map[string]string{"github_login": "octo", "role": "publisher"}, admin, nil)
		createInviteHandler(deps)(c)
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodeQuotaExceeded {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("a duplicate login is still a 409", func(t *testing.T) {
		ft := newFakeMemberTenancy()
		ft.inviteErr = tenancy.ErrInviteAlreadyPending
		deps := Deps{Tenancy: ft, RBAC: store, GitHubUsers: fakeGitHubUsers{}}
		c, rec := memberRequest(t, http.MethodPost, "/invites", map[string]string{"github_login": "octo", "role": "publisher"}, admin, nil)
		createInviteHandler(deps)(c)
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d", rec.Code)
		}
	})
}

func TestEntitlements_MemberLimitAndUsage(t *testing.T) {
	ft := newFakeMemberTenancy()
	ft.seatsMembers, ft.seatsInvites = 7, 2
	deps := Deps{
		Tenancy:     ft,
		Org:         &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}},
		Entitlement: &fakeEntitlementChecker{limits: entitlement.Limits{MaxMembers: 10}},
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
	c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
	c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleAdmin})
	getEntitlementsHandler(signInAsOrgOwner(c, deps))(c)
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got["max_members"] != float64(10) || got["member_count"] != float64(9) {
		t.Fatalf("entitlements = %v, want max_members 10 and member_count 9 (members plus live invites)", got)
	}

	// A different license limit is reported as it is.
	deps.Entitlement = &fakeEntitlementChecker{limits: entitlement.Limits{MaxMembers: 25}}
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
	c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
	c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleAdmin})
	getEntitlementsHandler(signInAsOrgOwner(c, deps))(c)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got["max_members"] != float64(25) {
		t.Fatalf("max_members = %v, want the license's 25", got["max_members"])
	}

	// A store without member support leaves the fields out.
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org1/entitlements", nil)
	c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
	c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleAdmin})
	getEntitlementsHandler(Deps{Tenancy: &fakeAdminTenancyStore{}, Entitlement: &fakeEntitlementChecker{}})(c)
	got = map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if _, ok := got["max_members"]; ok {
		t.Fatalf("entitlements = %v, want no max_members on an old store", got)
	}
}

// The tenant view of the plan is open to every system role of the tenant,
// carries the plan's flags and max_upstreams, and no seats or other
// organization-wide limits.
func TestTenantEntitlements(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ft := newFakeMemberTenancy()
	ft.tenants = map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1"},
		"t2": {ID: "t2", OrganizationID: "org1"},
	}
	ft.seatsMembers, ft.seatsInvites = 7, 2

	rbacStore := rbactest.NewStore()
	empty, err := rbacStore.CreateRole(t.Context(), "t1", "nothing", "", nil)
	if err != nil {
		t.Fatalf("create empty role: %v", err)
	}
	tokens := newFakeTokenStore()
	principal := func(tenantID string, role tenancy.Role, roleID string) auth.Principal {
		return auth.Principal{TenantID: tenantID, OrganizationID: "org1", UserID: "u-" + roleID, Role: role, RoleID: roleID}
	}
	tokens.tokens["kurra_reader"] = principal("t1", tenancy.RoleReader, string(tenancy.RoleReader))
	tokens.tokens["kurra_publisher"] = principal("t1", tenancy.RolePublisher, string(tenancy.RolePublisher))
	tokens.tokens["kurra_auditor"] = principal("t1", tenancy.RoleAuditor, string(tenancy.RoleAuditor))
	tokens.tokens["kurra_other_tenant"] = principal("t2", tenancy.RoleAdmin, string(tenancy.RoleAdmin))
	tokens.tokens["kurra_nothing"] = principal("t1", tenancy.RolePublisher, empty.ID)

	deps := Deps{
		Tokens:             tokens,
		RBAC:               rbacStore,
		PermissionResolver: NewPermissionResolver(rbacStore, nil, WithOrgMemberships(newFakeOrgMemberships())),
		Tenancy:            ft,
		Org:                &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}},
		Entitlement: &fakeEntitlementChecker{
			limits:   entitlement.Limits{MaxTenants: 5, MaxMirrors: 8, MaxMembers: 10, MaxHostedRegistries: 6},
			features: map[entitlement.Feature]bool{entitlement.FeatureCustomRoles: true, entitlement.FeatureWorkloadIdentity: true},
		},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:  1000, RateLimitDefaultBurst: 1000, RateLimitDefaultConcurrency: 100,
	}
	router := NewRouter(deps)
	call := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/entitlements", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	for _, token := range []string{"kurra_reader", "kurra_publisher", "kurra_auditor"} {
		t.Run(token, func(t *testing.T) {
			rec := call(token)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got["custom_roles"] != true || got["workload_identity"] != true || got["sso"] != false {
				t.Fatalf("features = %v, want custom_roles and workload_identity only", got)
			}
			if got["max_mirrors"] != float64(8) {
				t.Fatalf("max_mirrors = %v, want 8", got["max_mirrors"])
			}
			if got["max_hosted_registries"] != float64(6) {
				t.Fatalf("max_hosted_registries = %v, want 6", got["max_hosted_registries"])
			}
			// Seats and the tenant limit are organization concerns, even
			// though this store has seat data and the organization a limit.
			for _, key := range []string{"max_members", "member_count", "max_tenants"} {
				if _, ok := got[key]; ok {
					t.Fatalf("body = %s, must not carry %s", rec.Body.String(), key)
				}
			}
		})
	}

	t.Run("another tenant's admin is refused", func(t *testing.T) {
		if rec := call("kurra_other_tenant"); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
	t.Run("a principal with no permission is refused", func(t *testing.T) {
		if rec := call("kurra_nothing"); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestSummarizeUserAgent(t *testing.T) {
	cases := map[string]string{
		"":         "",
		"curl/8.0": "",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36 Edg/126.0":     "Edge on Windows",
		"Mozilla/5.0 (X11; Linux x86_64; rv:127.0) Gecko/20100101 Firefox/127.0":                                "Firefox on Linux",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Safari/604.1": "Safari on iOS",
	}
	for ua, want := range cases {
		if got := summarizeUserAgent(ua); got != want {
			t.Errorf("summarizeUserAgent(%q) = %q, want %q", ua, got, want)
		}
	}
}

// writeRecordingTenancy is a plain tenancy.Store (no MemberStore) that
// records every write the handlers attempt.
type writeRecordingTenancy struct {
	*fakeAdminTenancyStore
	writes []string
}

func (f *writeRecordingTenancy) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	f.writes = append(f.writes, "AddMembership")
	return f.fakeAdminTenancyStore.AddMembership(ctx, userID, tenantID, role)
}

func (f *writeRecordingTenancy) CreateUser(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	f.writes = append(f.writes, "CreateUser")
	return f.fakeAdminTenancyStore.CreateUser(ctx, organizationID, email)
}

func (f *writeRecordingTenancy) CreateInvite(ctx context.Context, tenantID, githubLogin string, role tenancy.Role, invitedBy string, opts ...tenancy.InviteOption) (tenancy.Invite, error) {
	f.writes = append(f.writes, "CreateInvite")
	return f.fakeAdminTenancyStore.CreateInvite(ctx, tenantID, githubLogin, role, invitedBy, opts...)
}

// Without a MemberStore the rules that guard these writes (escalation,
// last admin, seat limit, token revocation) cannot run, so the handlers
// answer 500 and write nothing.
func TestMemberWrites_FailClosedWithoutAMemberStore(t *testing.T) {
	admin := auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: uidAlice, Role: tenancy.RoleAdmin, RoleID: "admin"}
	newStore := func() *writeRecordingTenancy {
		return &writeRecordingTenancy{fakeAdminTenancyStore: &fakeAdminTenancyStore{
			tenants:     map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}},
			users:       map[string]tenancy.User{uidBob: {ID: uidBob, OrganizationID: "org1", Email: "bob@example.com"}},
			memberships: map[string]bool{uidBob + "|t1": true},
		}}
	}

	cases := map[string]struct {
		handler func(Deps) gin.HandlerFunc
		method  string
		body    any
		params  gin.Params
	}{
		"put role": {
			handler: putTenantUserRoleHandler, method: http.MethodPut,
			body: map[string]string{"role": "admin"}, params: gin.Params{{Key: "user_id", Value: uidBob}},
		},
		"remove user": {
			handler: removeTenantUserHandler, method: http.MethodDelete,
			params: gin.Params{{Key: "user_id", Value: uidBob}},
		},
		"create invite": {
			handler: createInviteHandler, method: http.MethodPost,
			body: map[string]string{"github_login": "octocat", "role": "publisher"},
		},
		"grant org tenant member": {
			handler: grantOrgTenantMemberHandler, method: http.MethodPost,
			body:   map[string]string{"email": "carol@example.com", "role": "publisher"},
			params: gin.Params{{Key: "org_id", Value: "org1"}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			store := newStore()
			deps := Deps{Tenancy: store, RBAC: rbactest.NewStore(), GitHubUsers: fakeGitHubUsers{}}
			if memberStoreOf(deps) != nil {
				t.Fatal("the plain store must not satisfy MemberStore")
			}
			c, rec := memberRequest(t, tc.method, "/x", tc.body, admin, tc.params)
			c.Params = append(c.Params, gin.Param{Key: "tenant_id", Value: "t1"})
			tc.handler(signInAsOrgOwner(c, deps))(c)

			if rec.Code != http.StatusInternalServerError || decodeErr(t, rec).Error.Code != CodeInternalError {
				t.Fatalf("status = %d body %s, want 500 internal_error", rec.Code, rec.Body)
			}
			if len(store.writes) != 0 {
				t.Fatalf("writes = %v, want none", store.writes)
			}
			if len(store.users) != 1 || len(store.invites) != 0 || !store.memberships[uidBob+"|t1"] {
				t.Fatalf("users = %+v, invites = %+v, want the store untouched", store.users, store.invites)
			}
		})
	}
}
