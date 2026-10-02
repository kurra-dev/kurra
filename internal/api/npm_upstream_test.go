package api

import (
	"bytes"
	"context"
	"encoding/json"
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

// doNpmRequest is a small generic httptest helper — no npm-publish
// specifics — used across this package's npm tests.
func doNpmRequest(router http.Handler, method, path, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// TestResolveNpmAdapter_DefaultsToRegisteredPublicAdapter checks that a
// tenant with no npm_upstream_url configured (or Gateway.Settings unset
// entirely) gets the shared registry.npmjs.org adapter — unchanged
// behavior for every tenant that never touches this setting.
func TestResolveNpmAdapter_DefaultsToRegisteredPublicAdapter(t *testing.T) {
	reg := registry.NewManager()
	def := npm.New()
	reg.Register(def)
	deps := Deps{Registry: reg, Gateway: cache.New(reg, memstore.New())}

	adapter, base, isDefault := resolveNpmAdapter(context.Background(), deps, "t1")
	if adapter != def {
		t.Fatalf("expected the registered default adapter, got a different instance")
	}
	if base != npmUpstream {
		t.Fatalf("base = %q, want %q", base, npmUpstream)
	}
	if !isDefault {
		t.Fatalf("expected isDefault = true for a tenant with no npm_upstream_url configured")
	}
}

// TestResolveNpmAdapter_UsesTenantConfiguredUpstream checks that a
// tenant's npm_upstream_url setting produces a distinct *npm.Adapter
// pointed at that URL instead of the shared default.
func TestResolveNpmAdapter_UsesTenantConfiguredUpstream(t *testing.T) {
	reg := registry.NewManager()
	reg.Register(npm.New())
	deps := Deps{Registry: reg, Gateway: cache.New(reg, memstore.New())}
	deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{
		npmUpstreamSettingsKey: "https://npm.mycompany.com/",
	}}

	adapter, base, isDefault := resolveNpmAdapter(context.Background(), deps, "t1")
	if adapter == nil {
		t.Fatal("expected a non-nil adapter")
	}
	// Trailing slash is trimmed — see resolveNpmAdapter.
	if adapter.Upstream != "https://npm.mycompany.com" {
		t.Fatalf("Upstream = %q, want the tenant's configured URL", adapter.Upstream)
	}
	if base != "https://npm.mycompany.com" {
		t.Fatalf("base = %q, want the tenant's configured URL", base)
	}
	if adapter.UpstreamHost() == (npm.New()).UpstreamHost() {
		t.Fatal("expected a distinct UpstreamHost from the public default, for separate rate-limit budgets")
	}
	if isDefault {
		t.Fatalf("expected isDefault = false for a tenant with npm_upstream_url configured")
	}
}

// TestNpmMetadataGET_UsesTenantConfiguredUpstream is an end-to-end check
// that a GET for a tenant with npm_upstream_url configured is actually
// fetched from that upstream, with dist.tarball rewritten relative to it
// — not the hardcoded registry.npmjs.org default.
func TestNpmMetadataGET_UsesTenantConfiguredUpstream(t *testing.T) {
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/left-pad" {
			http.NotFound(w, r)
			return
		}
		doc := map[string]any{
			"name": "left-pad",
			"versions": map[string]any{
				"1.0.0": map[string]any{
					// r.Host, not private.URL: httptest.NewServer's own
					// URL isn't known until after this handler is built.
					"dist": map[string]any{"tarball": "http://" + r.Host + "/left-pad/-/left-pad-1.0.0.tgz"},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(doc)
	}))
	defer private.Close()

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
	deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{npmUpstreamSettingsKey: private.URL}}

	router := NewRouter(withNpmRegistries(deps))
	rec := doNpmRequest(router, http.MethodGet, "/npm/npmjs/left-pad", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	tarball := doc["versions"].(map[string]any)["1.0.0"].(map[string]any)["dist"].(map[string]any)["tarball"].(string)
	if want := "http://example.com/npm/npmjs/left-pad/-/left-pad-1.0.0.tgz"; tarball != want {
		t.Fatalf("tarball = %q, want %q (rewritten relative to the tenant's own upstream, not registry.npmjs.org)", tarball, want)
	}
}

// TestNpmTarballGET_RejectsPathTraversal is a regression test for the
// path-traversal fix (Finding 8, the 2026-09-22 security audit):
// name/tarball come straight off the *pkg wildcard route with no
// traversal check before this fix, even though they flow into a
// storage key the same way maven's/apt's already-guarded routes do.
func TestNpmTarballGET_RejectsPathTraversal(t *testing.T) {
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
	router := NewRouter(withNpmRegistries(deps))

	cases := []struct {
		name string
		path string
	}{
		{"traversal in tarball", "/npm/npmjs/left-pad/-/..%2f..%2f..%2fetc%2fpasswd"},
		{"traversal in package name", "/npm/npmjs/..%2f..%2fetc%2fpasswd/-/passwd-1.0.0.tgz"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doNpmRequest(router, http.MethodGet, tc.path, "cg_test", nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestNpmMetadataGET_RewriteFailureIs502 checks that a packument kurra
// can't rewrite is a 502, never the raw upstream body.
func TestNpmMetadataGET_RewriteFailureIs502(t *testing.T) {
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"name":"left-pad","versions":{"1.0.0":{"dist":{"tarball":"http://` + r.Host + `/left-pad/-/left-pad-1.0.0.tgz"}}}`))
	}))
	defer private.Close()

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
	deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{npmUpstreamSettingsKey: private.URL}}

	rec := doNpmRequest(NewRouter(withNpmRegistries(deps)), http.MethodGet, "/npm/npmjs/left-pad", "cg_test", nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body = %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), strings.TrimPrefix(private.URL, "http://")) {
		t.Fatalf("response leaked the upstream URL: %s", rec.Body.String())
	}
}
