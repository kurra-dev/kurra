package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/orgaccess/orgaccesstest"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	orgPermOrg    = "o1"
	orgPermUser   = "u-org"
	orgPermToken  = "kurra_org_perm"
	orgPermTarget = "66666666-6666-6666-6666-666666666666"
)

// countingOrgReader is an orgaccess.Reader that counts its lookups and can
// fail them.
type countingOrgReader struct {
	mu    sync.Mutex
	roles orgaccesstest.Reader
	err   error
	calls int
}

func (r *countingOrgReader) GetMembership(ctx context.Context, userID, organizationID string) (orgaccess.Membership, error) {
	r.mu.Lock()
	r.calls++
	err := r.err
	r.mu.Unlock()
	if err != nil {
		return orgaccess.Membership{}, err
	}
	return r.roles.GetMembership(ctx, userID, organizationID)
}

func (r *countingOrgReader) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func permissionSet(ps ...rbac.Permission) map[string]struct{} {
	out := make(map[string]struct{}, len(ps))
	for _, p := range ps {
		out[string(p)] = struct{}{}
	}
	return out
}

func tenantRolePermissions(t *testing.T, role string) map[string]struct{} {
	t.Helper()
	perms, err := rbactest.NewStore().PermissionsForRole(context.Background(), role)
	if err != nil {
		t.Fatalf("PermissionsForRole(%s): %v", role, err)
	}
	return perms
}

func orgKeysOf(perms map[string]struct{}) []string {
	var out []string
	for k := range perms {
		if orgaccess.IsOrgPermission(k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func sortedPermissionKeys(ps []rbac.Permission) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	sort.Strings(out)
	return out
}

// A principal's permissions are its tenant role's keys plus exactly the
// org-scoped keys of its organization role.
func TestResolvePrincipalPermissions_OrgRoles(t *testing.T) {
	for _, tenantRole := range []string{"admin", "reader"} {
		for _, orgRole := range []tenancy.OrgRole{tenancy.OrgRoleOwner, tenancy.OrgRoleAuditor, tenancy.OrgRoleViewer, ""} {
			t.Run(tenantRole+"/"+string(orgRole), func(t *testing.T) {
				memberships := orgaccesstest.Reader{}
				if orgRole != "" {
					memberships = orgaccesstest.Role(orgPermOrg, orgPermUser, orgRole)
				}
				p := resolveWith(memberships, auth.Principal{TenantID: "t1", OrganizationID: orgPermOrg, UserID: orgPermUser, RoleID: tenantRole})

				want := tenantRolePermissions(t, tenantRole)
				for _, k := range orgaccess.Permissions(orgRole) {
					want[string(k)] = struct{}{}
				}
				if len(p.Permissions) != len(want) {
					t.Errorf("resolved %d permissions, want %d", len(p.Permissions), len(want))
				}
				for k := range want {
					if _, ok := p.Permissions[k]; !ok {
						t.Errorf("missing %q", k)
					}
				}
				if got, want := orgKeysOf(p.Permissions), sortedPermissionKeys(orgaccess.Permissions(orgRole)); !slices.Equal(got, want) {
					t.Errorf("org keys = %v, want %v", got, want)
				}
			})
		}
	}
}

// A tenant role that holds an org-scoped key, as one could before org roles
// existed, still grants none.
func TestResolvePrincipalPermissions_TenantRoleNeverGrantsOrgKeys(t *testing.T) {
	store := &fixedRoleStore{Store: rbactest.NewStore(), perms: permissionSet(rbac.PermissionOrgSettingsWrite, rbac.PermissionUsersRead)}
	p := auth.Principal{TenantID: "t1", OrganizationID: orgPermOrg, UserID: orgPermUser, RoleID: "legacy"}
	resolvePrincipalPermissions(context.Background(), NewPermissionResolver(store, nil, WithOrgMemberships(orgaccesstest.Reader{})), &p)
	if HasPermission(p, rbac.PermissionOrgSettingsWrite) {
		t.Fatal("a tenant role's org-scoped key was granted")
	}
	if !HasPermission(p, rbac.PermissionUsersRead) {
		t.Fatal("the tenant role's own key was dropped")
	}
}

// fixedRoleStore answers PermissionsForRole with perms for every role.
type fixedRoleStore struct {
	rbac.Store
	perms map[string]struct{}
}

func (s *fixedRoleStore) PermissionsForRole(context.Context, string) (map[string]struct{}, error) {
	out := make(map[string]struct{}, len(s.perms))
	for k := range s.perms {
		out[k] = struct{}{}
	}
	return out, nil
}

func TestResolvePrincipalPermissions_OrgKeysNeedAUserAndAWideToken(t *testing.T) {
	owner := orgaccesstest.Owner(orgPermOrg, orgPermUser)
	base := auth.Principal{TenantID: "t1", OrganizationID: orgPermOrg, UserID: orgPermUser, RoleID: "admin", OwnerRoleID: "admin"}
	withScope := func(scope auth.RegistryScope, perms ...rbac.Permission) auth.Principal {
		p := base
		p.TokenID = "tok"
		p.TokenPermissions = permissionSet(perms...)
		p.RegistryScope = scope
		return p
	}
	cases := []struct {
		name      string
		reader    orgaccess.Reader
		principal auth.Principal
		want      []string
	}{
		{"session of an owner", owner, base, sortedPermissionKeys(orgaccess.Permissions(tenancy.OrgRoleOwner))},
		{"bootstrap token", owner, auth.Principal{TenantID: "t1", OrganizationID: orgPermOrg, RoleID: "admin", BootstrapToken: true}, nil},
		{"owner's token minted without org keys", owner, withScope(auth.RegistryScopeAll, rbac.PermissionUsersRead, rbac.PermissionSettingsRead), nil},
		{"owner's token minted with one org key", owner, withScope(auth.RegistryScopeAll, rbac.PermissionOrgSettingsRead, rbac.PermissionUsersRead), rbactest.Keys(rbac.PermissionOrgSettingsRead)},
		{"viewer's token minted with an auditor key", orgaccesstest.Role(orgPermOrg, orgPermUser, tenancy.OrgRoleViewer), withScope(auth.RegistryScopeAll, rbac.PermissionOrgAuditRead, rbac.PermissionOrgSettingsRead), rbactest.Keys(rbac.PermissionOrgSettingsRead)},
		{"registry-limited token minted with an org key", owner, withScope(auth.RegistryScopeSelected, rbac.PermissionOrgSettingsRead, rbac.PermissionNPMPull), nil},
		{"membership lookup fails", &countingOrgReader{err: errors.New("boom")}, base, nil},
		{"member of another organization", orgaccesstest.Owner("o2", orgPermUser), base, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := resolveWith(tc.reader, tc.principal)
			if p.Permissions == nil {
				t.Fatal("permissions unresolved")
			}
			if got := orgKeysOf(p.Permissions); !slices.Equal(got, tc.want) {
				t.Fatalf("org keys = %v, want %v", got, tc.want)
			}
		})
	}

	// A failed org lookup withholds only the org keys.
	p := resolveWith(&countingOrgReader{err: errors.New("boom")}, base)
	if !HasPermission(p, rbac.PermissionUsersWrite) {
		t.Fatal("a failed org role lookup dropped the tenant role's keys")
	}
}

// The org role cache is keyed by user and organization: a role cached for
// one organization never answers for another, and ForgetOrgRole drops it.
func TestPermissionResolver_OrgRoleCache(t *testing.T) {
	reader := &countingOrgReader{roles: orgaccesstest.Owner(orgPermOrg, orgPermUser)}
	r := NewPermissionResolver(rbactest.NewStore(), nil, WithOrgMemberships(reader))
	ctx := context.Background()

	for range 3 {
		if role, err := r.OrgRole(ctx, orgPermUser, orgPermOrg); err != nil || role != tenancy.OrgRoleOwner {
			t.Fatalf("OrgRole(o1) = %q, %v; want owner", role, err)
		}
	}
	if n := reader.count(); n != 1 {
		t.Fatalf("membership lookups = %d, want 1 (cached)", n)
	}

	if role, err := r.OrgRole(ctx, orgPermUser, "o2"); err != nil || role != "" {
		t.Fatalf("OrgRole(o2) = %q, %v; want no role", role, err)
	}
	if role, _ := r.OrgRole(ctx, "u-other", orgPermOrg); role != "" {
		t.Fatalf("another user's role = %q, want none", role)
	}
	other := auth.Principal{TenantID: "t2", OrganizationID: "o2", UserID: orgPermUser, RoleID: "admin"}
	resolvePrincipalPermissions(ctx, r, &other)
	if keys := orgKeysOf(other.Permissions); len(keys) != 0 {
		t.Fatalf("principal of o2 got org keys %v from the o1 cache", keys)
	}
	if n := reader.count(); n != 3 {
		t.Fatalf("membership lookups = %d, want 3 (o2 and u-other looked up once each)", n)
	}

	reader.mu.Lock()
	reader.roles = orgaccesstest.Role(orgPermOrg, orgPermUser, tenancy.OrgRoleViewer)
	reader.mu.Unlock()
	if role, _ := r.OrgRole(ctx, orgPermUser, orgPermOrg); role != tenancy.OrgRoleOwner {
		t.Fatalf("OrgRole before forgetting = %q, want the cached owner", role)
	}
	r.ForgetOrgRole(orgPermUser, orgPermOrg)
	if role, _ := r.OrgRole(ctx, orgPermUser, orgPermOrg); role != tenancy.OrgRoleViewer {
		t.Fatalf("OrgRole after forgetting = %q, want viewer", role)
	}

	var nilResolver *PermissionResolver
	nilResolver.ForgetOrgRole(orgPermUser, orgPermOrg)
}

// orgRoutePermissions is the permission each org route requires. Every
// registered /organizations/:org_id route must be listed here or in
// orgRoutesWithoutPermission.
var orgRoutePermissions = map[string]rbac.Permission{
	"GET /api/v1/organizations/:org_id":                             rbac.PermissionOrganizationsRead,
	"PUT /api/v1/organizations/:org_id":                             rbac.PermissionOrganizationsWrite,
	"GET /api/v1/organizations/:org_id/roles":                       rbac.PermissionOrganizationsRead,
	"GET /api/v1/organizations/:org_id/tenants":                     rbac.PermissionOrgTenantsRead,
	"GET /api/v1/organizations/:org_id/tenants/:tenant_id/roles":    rbac.PermissionOrgTenantsRead,
	"POST /api/v1/organizations/:org_id/tenants":                    rbac.PermissionOrgTenantsWrite,
	"PUT /api/v1/organizations/:org_id/tenants/:tenant_id":          rbac.PermissionOrgTenantsWrite,
	"DELETE /api/v1/organizations/:org_id/tenants/:tenant_id":       rbac.PermissionOrgTenantsWrite,
	"POST /api/v1/organizations/:org_id/tenants/:tenant_id/restore": rbac.PermissionOrgTenantsWrite,
	"POST /api/v1/organizations/:org_id/tenants/:tenant_id/purge":   rbac.PermissionOrgTenantsWrite,
	"GET /api/v1/organizations/:org_id/members":                     rbac.PermissionOrgTenantsRead,
	"POST /api/v1/organizations/:org_id/tenants/:tenant_id/members": rbac.PermissionOrgTenantsWrite,
	"GET /api/v1/organizations/:org_id/settings":                    rbac.PermissionOrgSettingsRead,
	"PUT /api/v1/organizations/:org_id/settings":                    rbac.PermissionOrgSettingsWrite,
	"PATCH /api/v1/organizations/:org_id/settings":                  rbac.PermissionOrgSettingsWrite,
	"GET /api/v1/organizations/:org_id/entitlements":                rbac.PermissionEntitlementsRead,
	"GET /api/v1/organizations/:org_id/audit-events":                rbac.PermissionOrgAuditRead,
	"GET /api/v1/organizations/:org_id/activity":                    rbac.PermissionOrgAuditRead,
	"GET /api/v1/organizations/:org_id/security/blocked-artifacts":  rbac.PermissionOrgSecurityRead,
	"GET /api/v1/organizations/:org_id/job-queues":                  rbac.PermissionOrgJobsRead,
	"POST /api/v1/organizations/:org_id/job-queues/:queue/pause":    rbac.PermissionOrgJobsWrite,
	"POST /api/v1/organizations/:org_id/job-queues/:queue/resume":   rbac.PermissionOrgJobsWrite,
	"GET /api/v1/organizations/:org_id/job-kinds":                   rbac.PermissionOrgJobsRead,
	"GET /api/v1/organizations/:org_id/jobs":                        rbac.PermissionOrgJobsRead,
	"GET /api/v1/organizations/:org_id/jobs/:job_id":                rbac.PermissionOrgJobsRead,
	"POST /api/v1/organizations/:org_id/jobs/:job_id/retry":         rbac.PermissionOrgJobsWrite,
	"POST /api/v1/organizations/:org_id/jobs/:job_id/cancel":        rbac.PermissionOrgJobsWrite,
	"GET /api/v1/organizations/:org_id/periodic-jobs":               rbac.PermissionOrgJobsRead,
	"POST /api/v1/organizations/:org_id/periodic-jobs/:kind/runs":   rbac.PermissionOrgJobsWrite,
	"GET /api/v1/organizations/:org_id/memberships":                 rbac.PermissionOrgMembershipsRead,
	"POST /api/v1/organizations/:org_id/memberships":                rbac.PermissionOrgMembershipsWrite,
	"DELETE /api/v1/organizations/:org_id/memberships/:user_id":     rbac.PermissionOrgMembershipsWrite,
	"GET /api/v1/organizations/:org_id/billing/plans":               rbac.PermissionOrganizationsRead,
	"GET /api/v1/organizations/:org_id/billing/subscription":        rbac.PermissionOrganizationsRead,
}

// orgRoutesWithoutPermission are org routes any member of the organization
// may call.
var orgRoutesWithoutPermission = map[string]string{
	"GET /api/v1/organizations/:org_id/tenants/mine": "lists only the tenants the caller itself belongs to",
}

type orgRouteEnv struct {
	engine *gin.Engine
	tokens *fakeTokenStore
}

// newOrgRouteEnv builds the router with orgPermUser holding orgRole in
// orgPermOrg ("" for none) and authenticating with orgPermToken as
// principal.
func newOrgRouteEnv(t *testing.T, orgRole tenancy.OrgRole, principal auth.Principal) *orgRouteEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	memberships := newFakeOrgMemberships()
	if orgRole != "" {
		memberships.m[orgPermUser+"/"+orgPermOrg] = orgRole
	}
	tokens := newFakeTokenStore()
	tokens.tokens[orgPermToken] = principal
	deps := Deps{
		Tokens:             tokens,
		RBAC:               rbactest.NewStore(),
		PermissionResolver: NewPermissionResolver(rbactest.NewStore(), nil, WithOrgMemberships(memberships)),
		Sessions:           &fakeAdminSessionStore{sessions: map[string]session.Session{}},
		Org:                &fakeAdminOrgStore{organizations: map[string]org.Organization{orgPermOrg: {ID: orgPermOrg, Name: "Acme"}}},
		Tenancy: &fakeAdminTenancyStore{
			tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: orgPermOrg}},
			users: map[string]tenancy.User{
				orgPermUser:   {ID: orgPermUser, OrganizationID: orgPermOrg},
				orgPermTarget: {ID: orgPermTarget, OrganizationID: orgPermOrg},
			},
		},
		AuditStore:     &fakeAuditStore{},
		OrgMemberships: memberships,
		Entitlement:    &fakeEntitlementChecker{},

		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:  1000, RateLimitDefaultBurst: 1000, RateLimitDefaultConcurrency: 100,

		ExtendRoutes: func(_ *gin.Engine, admin *gin.RouterGroup, deps Deps) {
			RegisterBillingNotAvailable(admin, deps)
		},
	}
	engine, ok := NewRouter(deps).(*gin.Engine)
	if !ok {
		t.Fatal("NewRouter did not return a *gin.Engine")
	}
	return &orgRouteEnv{engine: engine, tokens: tokens}
}

func (e *orgRouteEnv) call(method, path string) *httptest.ResponseRecorder {
	return e.callAs(orgPermToken, method, path, "")
}

func (e *orgRouteEnv) callAs(token, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

// A membership granted or removed through the API applies to the member's
// next request in this process, not after the cache expires.
func TestOrgMemberships_ChangesApplyImmediately(t *testing.T) {
	env := newOrgRouteEnv(t, tenancy.OrgRoleOwner, tenantAdminPrincipalFor(orgPermUser))
	const targetToken = "kurra_target"
	env.tokens.tokens[targetToken] = tenantAdminPrincipalFor(orgPermTarget)
	settings := "/api/v1/organizations/o1/settings"

	if rec := env.callAs(targetToken, http.MethodGet, settings, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("before the grant: status %d, want 403", rec.Code)
	}
	grant := `{"user_id":"` + orgPermTarget + `","role":"owner"}`
	if rec := env.callAs(orgPermToken, http.MethodPost, "/api/v1/organizations/o1/memberships", grant); rec.Code != http.StatusCreated {
		t.Fatalf("grant: status %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	if rec := env.callAs(targetToken, http.MethodGet, settings, ""); rec.Code != http.StatusOK {
		t.Fatalf("after the grant: status %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if rec := env.callAs(orgPermToken, http.MethodDelete, "/api/v1/organizations/o1/memberships/"+orgPermTarget, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: status %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}
	if rec := env.callAs(targetToken, http.MethodGet, settings, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("after the removal: status %d, want 403", rec.Code)
	}
}

// orgRoutes returns every registered org route but the exempt ones, failing
// on one that is not classified.
func (e *orgRouteEnv) orgRoutes(t *testing.T) []gin.RouteInfo {
	t.Helper()
	var out []gin.RouteInfo
	registered := map[string]bool{}
	for _, r := range e.engine.Routes() {
		if !strings.HasPrefix(r.Path, "/api/v1/organizations/:org_id") {
			continue
		}
		key := routeKey(r)
		registered[key] = true
		if _, exempt := orgRoutesWithoutPermission[key]; exempt {
			continue
		}
		if _, ok := orgRoutePermissions[key]; !ok {
			t.Errorf("org route %s has no expected permission; add it to orgRoutePermissions", key)
			continue
		}
		out = append(out, r)
	}
	for key := range orgRoutePermissions {
		if !registered[key] {
			t.Errorf("orgRoutePermissions lists %s, which is not registered", key)
		}
	}
	if len(out) == 0 {
		t.Fatal("no org routes registered")
	}
	return out
}

func tenantAdminPrincipalFor(userID string) auth.Principal {
	return auth.Principal{TenantID: "t1", OrganizationID: orgPermOrg, UserID: userID, Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)}
}

// A tenant admin holds every tenant permission, yet without an organization
// role reaches no org route.
func TestOrgRoutes_TenantAdminWithoutMembershipRefused(t *testing.T) {
	env := newOrgRouteEnv(t, "", tenantAdminPrincipalFor(orgPermUser))
	for _, r := range env.orgRoutes(t) {
		rec := env.call(r.Method, fillParams(r.Path, "", "x"))
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), string(CodeForbidden)) {
			t.Errorf("%s answered %d, want 403 (body: %s)", routeKey(r), rec.Code, strings.TrimSpace(rec.Body.String()))
		}
	}
}

// Each organization role reaches exactly the routes its bundle's
// permissions cover: viewer reads the organization but not its audit trail,
// auditor reads everything and writes nothing, owner does everything.
func TestOrgRoutes_RoleMatrix(t *testing.T) {
	for _, role := range []tenancy.OrgRole{tenancy.OrgRoleViewer, tenancy.OrgRoleAuditor, tenancy.OrgRoleOwner} {
		t.Run(string(role), func(t *testing.T) {
			held := orgaccess.Permissions(role)
			// A reader tenant role, so nothing below comes from the tenant.
			principal := auth.Principal{TenantID: "t1", OrganizationID: orgPermOrg, UserID: orgPermUser, Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)}
			for _, r := range newOrgRouteEnv(t, role, principal).orgRoutes(t) {
				// A fresh router per route: an allowed DELETE must not
				// change what the next route sees.
				env := newOrgRouteEnv(t, role, principal)
				perm := orgRoutePermissions[routeKey(r)]
				rec := env.call(r.Method, fillParams(r.Path, "", "x"))
				denied := rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "insufficient permission")
				if want := !slices.Contains(held, perm); denied != want {
					t.Errorf("%s (needs %s): status %d, denied = %v, want denied = %v (body: %s)",
						routeKey(r), perm, rec.Code, denied, want, strings.TrimSpace(rec.Body.String()))
				}
				if !denied && (rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden) {
					t.Errorf("%s: allowed role answered %d (body: %s)", routeKey(r), rec.Code, strings.TrimSpace(rec.Body.String()))
				}
			}
		})
	}

	t.Run("viewer reads org settings but not the audit trail", func(t *testing.T) {
		env := newOrgRouteEnv(t, tenancy.OrgRoleViewer, tenantAdminPrincipalFor(orgPermUser))
		if rec := env.call(http.MethodGet, "/api/v1/organizations/o1/settings"); rec.Code != http.StatusOK {
			t.Fatalf("settings: status %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		for _, path := range []string{"/api/v1/organizations/o1/audit-events", "/api/v1/organizations/o1/activity", "/api/v1/organizations/o1/memberships"} {
			if rec := env.call(http.MethodGet, path); rec.Code != http.StatusForbidden {
				t.Fatalf("%s: status %d, want 403", path, rec.Code)
			}
		}
	})

	t.Run("auditor reads the audit trail and memberships but writes nothing", func(t *testing.T) {
		env := newOrgRouteEnv(t, tenancy.OrgRoleAuditor, tenantAdminPrincipalFor(orgPermUser))
		for _, path := range []string{"/api/v1/organizations/o1/audit-events", "/api/v1/organizations/o1/activity", "/api/v1/organizations/o1/memberships"} {
			if rec := env.call(http.MethodGet, path); rec.Code != http.StatusOK {
				t.Fatalf("%s: status %d, want 200 (body: %s)", path, rec.Code, rec.Body.String())
			}
		}
		for _, r := range []struct{ method, path string }{
			{http.MethodPut, "/api/v1/organizations/o1/settings"},
			{http.MethodPost, "/api/v1/organizations/o1/memberships"},
			{http.MethodPatch, "/api/v1/organizations/o1/settings"},
			{http.MethodPut, "/api/v1/organizations/o1"},
		} {
			if rec := env.call(r.method, r.path); rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s: status %d, want 403", r.method, r.path, rec.Code)
			}
		}
	})
}

// A token is bounded by the org keys it was minted with, whatever its
// owner's organization role.
func TestOrgRoutes_ScopedTokenNeedsTheOrgKey(t *testing.T) {
	token := func(perms ...rbac.Permission) auth.Principal {
		p := tenantAdminPrincipalFor(orgPermUser)
		p.TokenID = "tok"
		p.OwnerRoleID = p.RoleID
		p.TokenPermissions = permissionSet(perms...)
		p.RegistryScope = auth.RegistryScopeAll
		return p
	}

	allTenant := slices.DeleteFunc(rbac.AllPermissions(), func(p rbac.Permission) bool { return rbac.IsOrgScoped(string(p)) })
	env := newOrgRouteEnv(t, tenancy.OrgRoleOwner, token(allTenant...))
	for _, r := range env.orgRoutes(t) {
		if rec := env.call(r.Method, fillParams(r.Path, "", "x")); rec.Code != http.StatusForbidden {
			t.Errorf("%s with an owner's token minted without org keys: status %d, want 403", routeKey(r), rec.Code)
		}
	}

	env = newOrgRouteEnv(t, tenancy.OrgRoleOwner, token(rbac.PermissionOrgSettingsRead))
	if rec := env.call(http.MethodGet, "/api/v1/organizations/o1/settings"); rec.Code != http.StatusOK {
		t.Fatalf("GET settings with org settings read: status %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if rec := env.call(http.MethodPut, "/api/v1/organizations/o1/settings"); rec.Code != http.StatusForbidden {
		t.Fatalf("PUT settings without org settings write: status %d, want 403", rec.Code)
	}

	env = newOrgRouteEnv(t, tenancy.OrgRoleViewer, token(rbac.PermissionOrgSettingsRead, rbac.PermissionOrgAuditRead))
	if rec := env.call(http.MethodGet, "/api/v1/organizations/o1/audit-events"); rec.Code != http.StatusForbidden {
		t.Fatalf("a viewer's token minted with org audit read: status %d, want 403", rec.Code)
	}
}

// A personal token may carry an org-scoped key only when its creator holds
// it through an organization role.
func TestCreateMyToken_OrgKeysOnlyWhenHeld(t *testing.T) {
	cases := []struct {
		name    string
		orgRole tenancy.OrgRole
		request []rbac.Permission
		want    int
	}{
		{"owner mints org settings write", tenancy.OrgRoleOwner, []rbac.Permission{rbac.PermissionOrgSettingsWrite, rbac.PermissionUsersRead}, http.StatusCreated},
		{"auditor mints org audit read", tenancy.OrgRoleAuditor, []rbac.Permission{rbac.PermissionOrgAuditRead}, http.StatusCreated},
		{"auditor cannot mint org settings write", tenancy.OrgRoleAuditor, []rbac.Permission{rbac.PermissionOrgSettingsWrite}, http.StatusForbidden},
		{"viewer cannot mint org audit read", tenancy.OrgRoleViewer, []rbac.Permission{rbac.PermissionOrgAuditRead}, http.StatusForbidden},
		{"tenant admin without a membership cannot mint org settings read", "", []rbac.Permission{rbac.PermissionOrgSettingsRead}, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			memberships := orgaccesstest.Reader{}
			if tc.orgRole != "" {
				memberships = orgaccesstest.Role(orgPermOrg, orgPermUser, tc.orgRole)
			}
			caller := resolveWith(memberships, tenantAdminPrincipalFor(orgPermUser))
			requested := make([]string, len(tc.request))
			for i, p := range tc.request {
				requested[i] = string(p)
			}
			tokens := &fakeMyTokenStore{}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens", adminJSONBody(map[string]any{"name": "n", "permissions": requested}))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(principalContextKey, caller)
			createMyTokenHandler(Deps{Tokens: tokens})(c)

			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d (body: %s)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusForbidden {
				if decodeErr(t, rec).Error.Code != CodePermissionEscalation {
					t.Fatalf("body %s, want permission_escalation", rec.Body.String())
				}
				if len(tokens.tokens) != 0 {
					t.Fatal("a token was minted on an escalation")
				}
				return
			}
			if len(tokens.tokens) != 1 || !slices.Equal(tokens.tokens[0].Scope.Permissions, sortedPermissionKeys(tc.request)) {
				t.Fatalf("minted %+v, want one token holding %v", tokens.tokens, tc.request)
			}
		})
	}
}

func TestOrgRoutePermissions_AreOrgScoped(t *testing.T) {
	for key, perm := range orgRoutePermissions {
		if !rbac.IsOrgScoped(string(perm)) {
			t.Errorf("%s requires %s, which is not org-scoped", key, perm)
		}
	}
}
