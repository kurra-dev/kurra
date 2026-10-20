package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// countingTokens is a token store that can count; countingMembers a member store that can.
type countingTokens struct {
	*fakeTokenStore
	n   int
	err error
}

func (c countingTokens) CountTokens(context.Context, string) (int, error) { return c.n, c.err }

type countingMembers struct {
	*fakeMemberTenancy
	n int
}

func (c countingMembers) CountMembers(context.Context, string) (int, error) { return c.n, nil }

type countsEnv struct {
	router  http.Handler
	regs    *fakeRegistryStore
	tokens  *fakeTokenStore
	counted countingTokens
}

func newCountsEnv(t *testing.T, tokens func(*fakeTokenStore) auth.TokenStore) *countsEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	ft := newFakeMemberTenancy()
	ft.tenants = map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1"},
		"t2": {ID: "t2", OrganizationID: "org1"},
	}
	rbacStore := rbactest.NewStore()
	nothing, err := rbacStore.CreateRole(t.Context(), "t1", "nothing", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Reads the plan and registries, and nothing else.
	registriesOnly, err := rbacStore.CreateRole(t.Context(), "t1", "registries-only", "",
		[]string{string(rbac.PermissionTenantsRead), string(rbac.PermissionRegistriesRead)})
	if err != nil {
		t.Fatal(err)
	}

	fakeTokens := newFakeTokenStore()
	principal := func(tenantID string, role tenancy.Role, roleID string) auth.Principal {
		return auth.Principal{TenantID: tenantID, OrganizationID: "org1", UserID: "u-" + roleID, Role: role, RoleID: roleID}
	}
	fakeTokens.tokens["kurra_admin"] = principal("t1", tenancy.RoleAdmin, string(tenancy.RoleAdmin))
	fakeTokens.tokens["kurra_other_tenant"] = principal("t2", tenancy.RoleAdmin, string(tenancy.RoleAdmin))
	fakeTokens.tokens["kurra_nothing"] = principal("t1", tenancy.RolePublisher, nothing.ID)
	fakeTokens.tokens["kurra_registries"] = principal("t1", tenancy.RolePublisher, registriesOnly.ID)

	regs := newFakeRegistryStore()
	for _, r := range []registries.Registry{
		{ID: "m1", TenantID: "t1", Ecosystem: "npm", Kind: registries.KindMirror, State: registries.StateActive},
		{ID: "m2", TenantID: "t1", Ecosystem: "pypi", Kind: registries.KindMirror, State: registries.StateActive},
		{ID: "m3", TenantID: "t1", Ecosystem: "cargo", Kind: registries.KindMirror, State: registries.StateRemoved},
		{ID: "m4", TenantID: "t2", Ecosystem: "npm", Kind: registries.KindMirror, State: registries.StateActive},
		{ID: "h1", TenantID: "t1", Ecosystem: "npm", Kind: registries.KindHosted, State: registries.StateActive},
	} {
		regs.rows[r.ID] = r
	}

	creds := newFakeUpstreamCredStore()
	for _, name := range []string{"a", "b", "c"} {
		if _, err := creds.Create(t.Context(), "t1", upstreamcred.New{
			Name: name, Scheme: "bearer", Secret: "s", AllowedUpstreams: []string{"https://registry.example.com"},
		}); err != nil {
			t.Fatal(err)
		}
	}

	env := &countsEnv{regs: regs, tokens: fakeTokens, counted: countingTokens{fakeTokenStore: fakeTokens, n: 4}}
	deps := Deps{
		Tokens:              tokens(fakeTokens),
		RBAC:                rbacStore,
		PermissionResolver:  NewPermissionResolver(rbacStore, nil, WithOrgMemberships(newFakeOrgMemberships())),
		Tenancy:             countingMembers{fakeMemberTenancy: ft, n: 7},
		Registries:          regs,
		UpstreamCredentials: creds,
		RateLimitTokens:     ratelimit.NewTokenBucket(), RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS: 1000, RateLimitDefaultBurst: 1000, RateLimitDefaultConcurrency: 100,
	}
	env.router = NewRouter(deps)
	return env
}

func (e *countsEnv) get(token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/counts", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func decodeCounts(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return got
}

func withTokenCounter(f *fakeTokenStore) auth.TokenStore {
	return countingTokens{fakeTokenStore: f, n: 4}
}

func TestTenantCounts_AnAdminSeesEveryCount(t *testing.T) {
	env := newCountsEnv(t, withTokenCounter)
	got := decodeCounts(t, env.get("kurra_admin"))
	want := map[string]any{"mirrors": 2.0, "hosted": 1.0, "credentials": 3.0, "members": 7.0, "tokens": 4.0}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v (body %v)", k, got[k], v, got)
		}
	}
}

func TestTenantCounts_OnlyWhatTheCallerMayRead(t *testing.T) {
	env := newCountsEnv(t, withTokenCounter)
	got := decodeCounts(t, env.get("kurra_registries"))
	if got["mirrors"] != 2.0 || got["hosted"] != 1.0 {
		t.Errorf("registry counts = %v, want 2 and 1", got)
	}
	for _, k := range []string{"credentials", "members", "tokens"} {
		if _, ok := got[k]; ok {
			t.Errorf("body %v carries %s, which this caller may not read", got, k)
		}
	}
}

func TestTenantCounts_ARefusedCallerGetsNothing(t *testing.T) {
	env := newCountsEnv(t, withTokenCounter)
	for _, token := range []string{"kurra_other_tenant", "kurra_nothing"} {
		if rec := env.get(token); rec.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403 (body: %s)", token, rec.Code, rec.Body.String())
		}
	}
}

// A count is decoration: a source that fails or cannot count leaves its field out and the rest are still answered.
func TestTenantCounts_AFailingSourceLeavesOnlyItsOwnFieldOut(t *testing.T) {
	env := newCountsEnv(t, func(f *fakeTokenStore) auth.TokenStore {
		return countingTokens{fakeTokenStore: f, err: errors.New("db down")}
	})
	env.regs.failWith = errors.New("db down")
	got := decodeCounts(t, env.get("kurra_admin"))
	for _, k := range []string{"mirrors", "hosted", "tokens"} {
		if _, ok := got[k]; ok {
			t.Errorf("body %v carries %s although its source failed", got, k)
		}
	}
	if got["credentials"] != 3.0 || got["members"] != 7.0 {
		t.Errorf("counts = %v, want credentials 3 and members 7", got)
	}
}

func TestTenantCounts_AStoreThatCannotCountLeavesTheFieldOut(t *testing.T) {
	env := newCountsEnv(t, func(f *fakeTokenStore) auth.TokenStore { return f })
	got := decodeCounts(t, env.get("kurra_admin"))
	if _, ok := got["tokens"]; ok {
		t.Errorf("body %v carries tokens from a store that cannot count", got)
	}
	if got["mirrors"] != 2.0 {
		t.Errorf("mirrors = %v, want 2", got["mirrors"])
	}
}

func TestTenantCounts_ZeroIsReportedNotOmitted(t *testing.T) {
	env := newCountsEnv(t, withTokenCounter)
	env.regs.rows = map[string]registries.Registry{}
	got := decodeCounts(t, env.get("kurra_admin"))
	if v, ok := got["hosted"]; !ok || v != 0.0 {
		t.Errorf("hosted = %v (present %v), want 0", v, ok)
	}
}
