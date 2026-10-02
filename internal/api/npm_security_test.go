package api

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// npmSecurityTestDeps builds a Deps wired against a fake npm registry
// wired the same way npm_upstream_test.go's tests are, for the
// npmSecurityHandler tests below.
func npmSecurityTestDeps(settings map[string]any) Deps {
	reg := registry.NewManager()
	reg.Register(npm.New())
	deps := Deps{
		Registry: reg,
		Gateway:  cache.New(reg, memstore.New()),
		Tokens: &fakeOCITokenStore{
			validToken: "cg_test",
			principal:  auth.Principal{TenantID: "t1"},
		},
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
	if settings != nil {
		deps.Gateway.Settings = fakeSettingsResolver{settings: settings}
	}
	return withNpmRegistries(deps)
}

// TestNpmSecurityAdvisoriesBulk_PassesThroughVerbatim checks a 200 from
// upstream is relayed with the same body, against the public default
// upstream.
func TestNpmSecurityAdvisoriesBulk_PassesThroughVerbatim(t *testing.T) {
	var gotPath string
	var gotBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"lodash":[{"id":1106900,"severity":"moderate"}]}`))
	}))
	defer upstream.Close()

	deps := npmSecurityTestDeps(map[string]any{npmUpstreamSettingsKey: upstream.URL})
	router := NewRouter(deps)

	reqBody := []byte(`{"lodash":["4.17.4"]}`)
	rec := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "cg_test", reqBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if want := `{"lodash":[{"id":1106900,"severity":"moderate"}]}`; rec.Body.String() != want {
		t.Fatalf("body = %q, want %q", rec.Body.String(), want)
	}
	if want := "/-/npm/v1/security/advisories/bulk"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
	if string(gotBody) != string(reqBody) {
		t.Fatalf("upstream received body %q, want %q", gotBody, reqBody)
	}
}

// TestNpmSecurityAuditsQuick_PassesThroughVerbatim mirrors the bulk test
// for the audits/quick endpoint.
func TestNpmSecurityAuditsQuick_PassesThroughVerbatim(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/-/npm/v1/security/audits/quick" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"actions":[],"advisories":{},"muted":[],"metadata":{"vulnerabilities":{"info":0,"low":0,"moderate":0,"high":0,"critical":0},"dependencies":1,"devDependencies":0,"optionalDependencies":0,"totalDependencies":1}}`))
	}))
	defer upstream.Close()

	deps := npmSecurityTestDeps(map[string]any{npmUpstreamSettingsKey: upstream.URL})
	router := NewRouter(deps)

	reqBody := []byte(`{"name":"test","version":"1.0.0","requires":{"left-pad":"1.3.0"},"dependencies":{"left-pad":{"version":"1.3.0"}}}`)
	rec := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/audits/quick", "cg_test", reqBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"totalDependencies":1`) {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

// TestNpmSecurity_UpstreamNonOKRelayedAsIs checks upstream's own non-200
// status and body are relayed verbatim, not treated as a kurra-side error.
func TestNpmSecurity_UpstreamNonOKRelayedAsIs(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"invalid request"}`))
	}))
	defer upstream.Close()

	deps := npmSecurityTestDeps(map[string]any{npmUpstreamSettingsKey: upstream.URL})
	router := NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "cg_test", []byte(`{}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if rec.Body.String() != `{"error":"invalid request"}` {
		t.Fatalf("body = %q, want upstream's body relayed verbatim", rec.Body.String())
	}
}

// TestNpmSecurity_BodyTooLargeReturns413 checks a body over
// npmSecurityMaxBodyBytes is rejected before ever reaching upstream.
func TestNpmSecurity_BodyTooLargeReturns413(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.Write([]byte(`{}`))
	}))
	defer upstream.Close()

	deps := npmSecurityTestDeps(map[string]any{npmUpstreamSettingsKey: upstream.URL})
	router := NewRouter(deps)

	oversized := bytes.Repeat([]byte("a"), npmSecurityMaxBodyBytes+1)
	rec := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "cg_test", oversized)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	if called {
		t.Fatal("expected upstream not to be hit for an oversized body")
	}
}

// TestNpmSecurity_UsesTenantConfiguredUpstream checks a tenant with
// npm_upstream_url configured hits that URL, not the public default.
func TestNpmSecurity_UsesTenantConfiguredUpstream(t *testing.T) {
	// npmUpstream (the public default, registry.npmjs.org) isn't
	// reachable/mockable here, so this test's real assertion is that the
	// private upstream below — not the default — is the one that answers
	// the request at all: resolveNpmAdapter only returns an adapter
	// pointed at private.URL when npm_upstream_url resolution is working.
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/-/npm/v1/security/advisories/bulk" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"lodash":[]}`))
	}))
	defer private.Close()

	deps := npmSecurityTestDeps(map[string]any{npmUpstreamSettingsKey: private.URL})
	router := NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", "cg_test", []byte(`{"lodash":["4.17.4"]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != `{"lodash":[]}` {
		t.Fatalf("body = %q, want the private upstream's response", rec.Body.String())
	}
}

// TestNpmSecurity_MissingAuthReturns401 confirms the route sits behind
// withNpmAuth like every other npm route — not retesting withNpmAuth's own
// behavior, just that it's wired in here.
func TestNpmSecurity_MissingAuthReturns401(t *testing.T) {
	deps := npmSecurityTestDeps(nil)
	router := NewRouter(deps)

	req := httptest.NewRequest(http.MethodPost, "/npm/npmjs/-/npm/v1/security/advisories/bulk", bytes.NewReader([]byte(`{}`)))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestNpmSecurity_UnknownSubpathReturns404 checks an unrecognized POST
// path under /npm/ (not one of the two known security subpaths) 404s.
func TestNpmSecurity_UnknownSubpathReturns404(t *testing.T) {
	deps := npmSecurityTestDeps(nil)
	router := NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPost, "/npm/npmjs/-/npm/v1/security/something-else", "cg_test", []byte(`{}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}
