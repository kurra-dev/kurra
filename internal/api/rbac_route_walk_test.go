package api

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	walkTenant = "t1"
	walkOrg    = "o1"
	walkToken  = "kurra_walk_empty"
)

// adminRoutesWithoutPermission are the /api/v1 routes that deliberately carry
// no RequireAdminPermission: any authenticated principal may call them, so
// the walk never expects a 403 from them. Keyed "METHOD /registered/path".
var adminRoutesWithoutPermission = map[string]string{
	"GET /api/v1/me":                                 "the caller's own identity, needed to render anything after sign-in",
	"GET /api/v1/delivery-capabilities":              "the delivery capability table is the same for every tenant and non-sensitive",
	"GET /api/v1/control-coverage":                   "the control coverage table is the same for every tenant and non-sensitive",
	"GET /api/v1/discovery":                          "the registry base domain is the same for every tenant and non-sensitive",
	"GET /api/v1/permissions":                        "the permission catalog is non-sensitive and shown to every role",
	"GET /api/v1/organizations":                      "lists only the caller's own memberships",
	"GET /api/v1/me/tokens":                          "lists only the caller's own tokens",
	"DELETE /api/v1/me/tokens/:token_id":             "revokes only a token the caller owns",
	"GET /api/v1/me/sessions":                        "lists only the caller's own sessions",
	"DELETE /api/v1/me/sessions":                     "revokes only the caller's own other sessions",
	"DELETE /api/v1/me/sessions/:session_id":         "revokes only a session the caller owns",
	"POST /api/v1/me/organizations/onboarding-token": "mints a token for creating a new organization of the caller's own",
	"GET /api/v1/me/invites":                         "lists invites addressed to the caller",
	"POST /api/v1/me/invites/:invite_id/accept":      "answers an invite addressed to the caller",
	"POST /api/v1/me/invites/:invite_id/decline":     "answers an invite addressed to the caller",
	"GET /api/v1/me/activity":                        "the caller's own recent activity",
	"POST /api/v1/tenants/:tenant_id/sessions":       "switches the caller's own session to a sibling tenant; the handler checks identity",
	"GET /api/v1/organizations/:org_id/tenants/mine": "lists only the tenants of the organization the caller belongs to",
}

// ecosystemException is a route and registry kind that is expected to answer
// something other than 403 to a principal holding no permission at all. The
// exact status is asserted, so a change in behavior fails the walk.
type ecosystemException struct {
	name   string
	reason string
	status int
	match  func(method, path string, kind registries.Kind) bool
}

func isReadVerb(method string) bool { return method == http.MethodGet || method == http.MethodHead }

// ecosystemExceptions is the allowlist of the ecosystem walk. Every rule must
// match at least one registered route, so it cannot rot.
var ecosystemExceptions = []ecosystemException{
	{
		name:   "nuget unsupported verbs",
		reason: "a verb the route does not have is refused with 405 and changes nothing; only the push, unlist and relist routes take writes",
		status: http.StatusMethodNotAllowed,
		match: func(method, path string, _ registries.Kind) bool {
			if !strings.HasPrefix(path, "/nuget/") || isReadVerb(method) {
				return false
			}
			switch method + " " + path {
			case "PUT /nuget/:slug/v3/push", "PUT /nuget/:slug/v3/push/",
				"DELETE /nuget/:slug/v3/push/:id/:version", "POST /nuget/:slug/v3/push/:id/:version":
				return false
			}
			return true
		},
	},
	{
		name:   "helm unsupported verbs",
		reason: "a verb the route does not have is refused with 405 and changes nothing",
		status: http.StatusMethodNotAllowed,
		match: func(method, path string, _ registries.Kind) bool {
			switch {
			case strings.HasSuffix(path, "/index.yaml"), strings.HasSuffix(path, "/charts/:name/:file"):
				return !isReadVerb(method)
			case strings.HasSuffix(path, "/api/charts"):
				return method != http.MethodPost && !isReadVerb(method)
			case strings.HasSuffix(path, "/api/charts/:name/:version"):
				return method != http.MethodDelete && !isReadVerb(method)
			}
			return false
		},
	},
	{
		name:   "helm hosted write without a hosted handler",
		reason: "the permission check lives inside deps.HelmHosted, whose implementation imports this package and so cannot be wired here; the route answers 404 until it is",
		status: http.StatusNotFound,
		match: func(method, path string, kind registries.Kind) bool {
			return kind == registries.KindHosted && (method == http.MethodPost && strings.HasSuffix(path, "/helm/:slug/api/charts") ||
				method == http.MethodDelete && strings.HasSuffix(path, "/helm/:slug/api/charts/:name/:version"))
		},
	},
}

func ecosystemExceptionFor(method, path string, kind registries.Kind) (int, int, bool) {
	for i, e := range ecosystemExceptions {
		if e.match(method, path, kind) {
			return e.status, i, true
		}
	}
	return 0, 0, false
}

// pathEcosystems are the path-addressed ecosystems the second walk covers.
var pathEcosystems = []string{
	registries.NPM, registries.PyPI, registries.NuGet, registries.Maven, registries.Cargo,
	registries.RubyGems, registries.Go, registries.Composer, registries.RPM, registries.Apk,
	registries.Apt, registries.Helm,
}

// routeWalkEnv is a router built with every fake Deps the existing tests
// offer, and a token whose principal resolves to a non-nil, empty permission
// set.
type routeWalkEnv struct {
	engine *gin.Engine
}

func newRouteWalkEnv(t *testing.T) *routeWalkEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	rbacStore := rbactest.NewStore()
	role, err := rbacStore.CreateRole(t.Context(), walkTenant, "no-permissions", "", nil)
	if err != nil {
		t.Fatalf("create empty role: %v", err)
	}
	principal := auth.Principal{
		TenantID: walkTenant, OrganizationID: walkOrg, UserID: "u-walk",
		Role: tenancy.RolePublisher, RoleID: role.ID,
	}
	permissions := NewPermissionResolver(rbacStore, nil)

	// Guard the premise: the walk is only meaningful when the principal
	// really resolves to an empty, non-nil set.
	probe := principal
	resolvePrincipalPermissions(t.Context(), permissions, &probe)
	if probe.Permissions == nil || len(probe.Permissions) != 0 {
		t.Fatalf("probe principal permissions = %#v, want a non-nil empty set", probe.Permissions)
	}

	tokens := newFakeTokenStore()
	tokens.tokens[walkToken] = principal

	engine, ok := NewRouter(routeWalkDeps(t, tokens, permissions, newFakeRegistryStore())).(*gin.Engine)
	if !ok {
		t.Fatal("NewRouter did not return a *gin.Engine")
	}
	return &routeWalkEnv{engine: engine}
}

// routeWalkDeps is every fake Deps the walk wires, with a mirror and a hosted
// registry of each path ecosystem in store.
func routeWalkDeps(t *testing.T, tokens auth.TokenStore, permissions *PermissionResolver, store *fakeRegistryStore) Deps {
	t.Helper()
	for _, eco := range pathEcosystems {
		for _, kind := range []registries.Kind{registries.KindMirror, registries.KindHosted} {
			slug := string(kind)
			r := registries.Registry{TenantID: walkTenant, Ecosystem: eco, Kind: kind, Slug: slug, DisplayName: slug}
			if kind == registries.KindMirror {
				r.UpstreamURL = "https://upstream.invalid"
			}
			if _, err := store.Create(context.Background(), r); err != nil {
				t.Fatalf("create %s %s registry: %v", eco, kind, err)
			}
		}
	}

	return Deps{
		Tokens:               tokens,
		PermissionResolver:   permissions,
		Sessions:             &fakeAdminSessionStore{sessions: map[string]session.Session{}},
		Registries:           store,
		RegistryResolver:     registries.NewResolver(store, registries.WithResolverTTL(time.Hour)),
		Entitlement:          &fakeEntitlement{licensed: true},
		OrgMemberships:       newFakeOrgMemberships(),
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),

		RateLimitDefaultRPS: 1000, RateLimitDefaultBurst: 1000, RateLimitDefaultConcurrency: 100,

		// What the OSS binary registers through ExtendRoutes.
		ExtendRoutes: func(_ *gin.Engine, admin *gin.RouterGroup, deps Deps) {
			RegisterBillingNotAvailable(admin, deps)
		},
	}
}

// ecosystemAuthorization is the Authorization value the ecosystem's real
// client sends for the walk token.
func ecosystemAuthorization(eco string) string {
	switch eco {
	case registries.Cargo:
		return walkToken
	case registries.PyPI, registries.RPM, registries.Apk, registries.Apt:
		return "Basic " + base64.StdEncoding.EncodeToString([]byte("walk:"+walkToken))
	default:
		return "Bearer " + walkToken
	}
}

func (e *routeWalkEnv) call(method, path, authorization string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", authorization)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

// fillParams substitutes dummy values for a registered route's parameters.
// The tenant and organization match the principal so the tenant checks cannot
// mask a missing permission check.
func fillParams(pattern, slug, wildcard string) string {
	segs := strings.Split(pattern, "/")
	for i, s := range segs {
		switch {
		case s == ":tenant_id":
			segs[i] = walkTenant
		case s == ":org_id":
			segs[i] = walkOrg
		case s == ":slug":
			segs[i] = slug
		case strings.HasPrefix(s, ":"):
			segs[i] = "x-" + strings.TrimPrefix(s, ":")
		case strings.HasPrefix(s, "*"):
			segs[i] = wildcard
		}
	}
	return strings.Join(segs, "/")
}

func routeKey(r gin.RouteInfo) string { return r.Method + " " + r.Path }

func TestRouteWalk_AdminRoutesDenyEmptyPermissions(t *testing.T) {
	env := newRouteWalkEnv(t)
	registered := map[string]bool{}
	var failures []string
	walked := 0

	for _, r := range env.engine.Routes() {
		if !strings.HasPrefix(r.Path, "/api/v1") {
			continue
		}
		registered[routeKey(r)] = true
		if _, allowed := adminRoutesWithoutPermission[routeKey(r)]; allowed {
			continue
		}
		walked++
		rec := env.call(r.Method, fillParams(r.Path, "", "x"), "Bearer "+walkToken)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), string(CodeForbidden)) {
			failures = append(failures, fmt.Sprintf("%s answered %d, want 403 %s (body: %s)", routeKey(r), rec.Code, CodeForbidden, strings.TrimSpace(rec.Body.String())))
		}
	}

	if walked == 0 {
		t.Fatal("walked no /api/v1 routes")
	}
	sort.Strings(failures)
	for _, f := range failures {
		t.Error(f)
	}
	for key := range adminRoutesWithoutPermission {
		if !registered[key] {
			t.Errorf("allowlisted route %s is not registered; drop it from the allowlist", key)
		}
	}
	for _, key := range mustWalkAdminRoutes {
		if !registered[key] {
			t.Errorf("route %s is not registered, so the walk does not cover it", key)
		}
	}
}

// mustWalkAdminRoutes are routes the walk must reach, so registering one
// conditionally on a Deps field the walk leaves unset fails loudly.
var mustWalkAdminRoutes = []string{
	"POST /api/v1/tenants/:tenant_id/service-principals",
	"GET /api/v1/tenants/:tenant_id/service-principals",
	"GET /api/v1/tenants/:tenant_id/service-principals/:service_principal_id",
	"PATCH /api/v1/tenants/:tenant_id/service-principals/:service_principal_id",
	"DELETE /api/v1/tenants/:tenant_id/service-principals/:service_principal_id",
	"POST /api/v1/tenants/:tenant_id/service-principals/:service_principal_id/tokens",
	"GET /api/v1/tenants/:tenant_id/service-principals/:service_principal_id/tokens",
	"DELETE /api/v1/tenants/:tenant_id/service-principals/:service_principal_id/tokens/:token_id",
	"GET /api/v1/tenants/:tenant_id/entitlements",
}

func TestRouteWalk_EcosystemRoutesDenyEmptyPermissions(t *testing.T) {
	env := newRouteWalkEnv(t)
	prefixes := map[string]bool{}
	for _, eco := range pathEcosystems {
		prefixes["/"+eco+"/"] = true
	}
	reached := map[string]int{}
	ruleHits := make([]int, len(ecosystemExceptions))
	var failures []string

	for _, r := range env.engine.Routes() {
		eco, ok := pathEcosystemOf(r.Path, prefixes)
		if !ok {
			continue
		}
		reached[eco]++
		// Both a mirror and a hosted registry: the write verbs take
		// different branches in each.
		for _, kind := range []registries.Kind{registries.KindMirror, registries.KindHosted} {
			slug := string(kind)
			wildcard := "x/y"
			if eco == registries.Apt {
				wildcard = slug + "/dists/x"
			}
			want := http.StatusForbidden
			if status, rule, ok := ecosystemExceptionFor(r.Method, r.Path, kind); ok {
				want = status
				ruleHits[rule]++
			}
			rec := env.call(r.Method, fillParams(r.Path, slug, wildcard), ecosystemAuthorization(eco))
			if rec.Code != want {
				failures = append(failures, fmt.Sprintf("%s (%s registry) answered %d, want %d (body: %s)", routeKey(r), kind, rec.Code, want, strings.TrimSpace(rec.Body.String())))
			}
		}
	}

	sort.Strings(failures)
	for _, f := range failures {
		t.Error(f)
	}
	for _, eco := range pathEcosystems {
		if reached[eco] == 0 {
			t.Logf("skipped %s: no routes registered with the fake Deps", eco)
		}
	}
	if len(reached) == 0 {
		t.Fatal("walked no ecosystem routes")
	}
	for i, hits := range ruleHits {
		if hits == 0 {
			t.Errorf("allowlist rule %q matches no registered route; drop it", ecosystemExceptions[i].name)
		}
	}
}

// pathEcosystemOf reports which path-addressed ecosystem a route belongs to.
func pathEcosystemOf(path string, prefixes map[string]bool) (string, bool) {
	for p := range prefixes {
		if strings.HasPrefix(path, p) {
			return strings.Trim(p, "/"), true
		}
	}
	return "", false
}
