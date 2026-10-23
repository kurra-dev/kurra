package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

var systemRoles = []tenancy.Role{
	tenancy.RoleAdmin, tenancy.RolePublisher, tenancy.RoleReader,
	tenancy.RoleAuditor, tenancy.RoleSecurityManager,
}

// systemRoleEnv is the full admin router with one bearer token ("tok-<role>")
// and one browser session ("sess-<role>") per system role.
type systemRoleEnv struct {
	router http.Handler
	tester *fakeBucketTester
}

func newSystemRoleEnv(t *testing.T) *systemRoleEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tokens := newFakeTokenStore()
	sessions := newFakeSwitchSessionStore()
	for _, role := range systemRoles {
		p := auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "u-" + string(role), Role: role, RoleID: string(role)}
		sessions.seed("sess-"+string(role), p)
		p.TokenID = "id-" + string(role)
		tokens.tokens["tok-"+string(role)] = p
	}
	tester := &fakeBucketTester{}
	configured := bucket.Bucket{TenantID: "t1", Name: "acme-cache", Region: "us-east-1"}
	return &systemRoleEnv{
		tester: tester,
		router: NewRouter(Deps{
			Tokens:             tokens,
			Sessions:           sessions,
			PermissionResolver: NewPermissionResolver(rbactest.NewStore(), nil),
			Tenancy:            &fakeAdminTenancyStore{},
			Usage:              &usagetest.Store{},
			Buckets:            &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": configured}},
			BucketTester:       tester,

			RateLimitTokens:             ratelimit.NewTokenBucket(),
			RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
			RateLimitDefaultRPS:         1000,
			RateLimitDefaultBurst:       1000,
			RateLimitDefaultConcurrency: 100,
		}),
	}
}

// bearer serves one request authenticated with role's API token.
func (e *systemRoleEnv) bearer(method, path string, role tenancy.Role, body any) *httptest.ResponseRecorder {
	req := newJSONRequest(method, path, body)
	req.Header.Set("Authorization", "Bearer tok-"+string(role))
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

// session serves one request authenticated with role's browser session.
func (e *systemRoleEnv) session(method, path string, role tenancy.Role, body any) *httptest.ResponseRecorder {
	req := newJSONRequest(method, path, body)
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: "sess-" + string(role)})
	req.Header.Set(session.CSRFHeaderName, "1")
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func newJSONRequest(method, path string, body any) *http.Request {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	return req
}

// Only roles holding tokens:self mint a personal token, signed in or not.
func TestSystemRoles_MintPersonalToken(t *testing.T) {
	env := newSystemRoleEnv(t)
	body := map[string]any{"name": "laptop", "permissions": rbactest.Keys(rbac.PermissionTenantsRead)}
	allowed := map[tenancy.Role]bool{tenancy.RoleAdmin: true, tenancy.RolePublisher: true, tenancy.RoleReader: true}
	for _, role := range systemRoles {
		rec := env.session(http.MethodPost, "/api/v1/me/tokens", role, body)
		if allowed[role] && rec.Code != http.StatusCreated {
			t.Errorf("%s session: status = %d body %s, want 201", role, rec.Code, rec.Body)
		}
		if !allowed[role] && rec.Code != http.StatusForbidden {
			t.Errorf("%s session: status = %d, want 403", role, rec.Code)
		}
	}
	// A bearer token also needs tokens:write, so only admin's token mints.
	for _, role := range systemRoles {
		rec := env.bearer(http.MethodPost, "/api/v1/me/tokens", role, body)
		if want := map[bool]int{true: http.StatusCreated, false: http.StatusForbidden}[role == tenancy.RoleAdmin]; rec.Code != want {
			t.Errorf("%s token: status = %d body %s, want %d", role, rec.Code, rec.Body, want)
		}
	}
}

// Listing and revoking one's own tokens needs no permission.
func TestSystemRoles_ListOwnTokensUngated(t *testing.T) {
	env := newSystemRoleEnv(t)
	for _, role := range systemRoles {
		if rec := env.session(http.MethodGet, "/api/v1/me/tokens", role, nil); rec.Code != http.StatusOK {
			t.Errorf("%s: GET /me/tokens: status = %d body %s, want 200", role, rec.Code, rec.Body)
		}
	}
}

// Testing the bucket makes an outbound request, so it needs bucket:test,
// which only admin holds; bucket:read alone is not enough.
func TestSystemRoles_BucketTestConnectionNeedsBucketTest(t *testing.T) {
	env := newSystemRoleEnv(t)
	for _, role := range systemRoles {
		rec := env.bearer(http.MethodPost, "/api/v1/tenants/t1/bucket/test-connection", role, nil)
		want := http.StatusForbidden
		if role == tenancy.RoleAdmin {
			want = http.StatusOK
		}
		if rec.Code != want {
			t.Errorf("%s: status = %d body %s, want %d", role, rec.Code, rec.Body, want)
		}
	}
	if rec := env.bearer(http.MethodGet, "/api/v1/tenants/t1/bucket", tenancy.RoleAuditor, nil); rec.Code != http.StatusOK {
		t.Errorf("auditor GET bucket: status = %d, want 200", rec.Code)
	}
}

// reader and publisher see content, not tenant configuration or usage;
// security_manager does not see people.
func TestSystemRoles_TenantReadBoundaries(t *testing.T) {
	env := newSystemRoleEnv(t)
	denied := map[string][]tenancy.Role{
		"/api/v1/tenants/t1/settings": {tenancy.RoleReader, tenancy.RolePublisher},
		"/api/v1/tenants/t1/usage":    {tenancy.RoleReader, tenancy.RolePublisher},
		"/api/v1/tenants/t1/users":    {tenancy.RoleReader, tenancy.RolePublisher, tenancy.RoleSecurityManager},
		"/api/v1/tenants/t1/bucket":   {tenancy.RoleReader, tenancy.RolePublisher, tenancy.RoleSecurityManager},
	}
	for path, roles := range denied {
		for _, role := range roles {
			if rec := env.bearer(http.MethodGet, path, role, nil); rec.Code != http.StatusForbidden {
				t.Errorf("%s GET %s: status = %d, want 403", role, path, rec.Code)
			}
		}
	}
	if rec := env.bearer(http.MethodGet, "/api/v1/tenants/t1/usage", tenancy.RoleAuditor, nil); rec.Code != http.StatusOK {
		t.Errorf("auditor GET usage: status = %d, want 200", rec.Code)
	}
}

// auditor and security_manager pull from no registry; reader and publisher
// pull from every one.
func TestSystemRoles_Pull(t *testing.T) {
	ecosystems := []string{
		registries.NPM, registries.PyPI, registries.Maven, registries.NuGet, registries.Go,
		registries.Cargo, registries.RubyGems, registries.Composer, registries.Apt,
		registries.RPM, registries.Apk, registries.Helm,
	}
	e := newResolutionEnv(t)
	engine := gin.New()
	tokens := newFakeTokenStore()
	for _, role := range systemRoles {
		tokens.tokens["tok-"+string(role)] = auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: role, RoleID: string(role)}
	}
	permissions := testPermissionResolver()
	for _, eco := range ecosystems {
		e.create(t, "t1", ecosystem.Ecosystem(eco), "main")
		g := engine.Group("/"+eco+"/:slug", withNpmAuth(tokens, permissions), ResolveRegistry(e.resolver, ecosystem.Ecosystem(eco), "slug"))
		g.GET("/*path", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	}
	for _, eco := range ecosystems {
		for _, role := range systemRoles {
			want := http.StatusOK
			if role == tenancy.RoleAuditor || role == tenancy.RoleSecurityManager {
				want = http.StatusForbidden
			}
			if rec := e.request(engine, http.MethodGet, "/"+eco+"/main/x", "tok-"+string(role)); rec.Code != want {
				t.Errorf("%s as %s: status = %d, want %d", eco, role, rec.Code, want)
			}
		}
	}
}
