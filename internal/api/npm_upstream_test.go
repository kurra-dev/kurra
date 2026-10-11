package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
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

// TestNpmMirrorAdapter_UsesRegistryUpstream checks the adapter is built
// from the registry row's upstream URL, with a distinct rate-limit host per
// upstream.
func TestNpmMirrorAdapter_UsesRegistryUpstream(t *testing.T) {
	adapter, base, ok := npmMirrorAdapter(Deps{}, registries.Registry{UpstreamURL: "https://npm.mycompany.com/"})
	if !ok {
		t.Fatal("expected an adapter")
	}
	// Trailing slash is trimmed.
	if adapter.Upstream != "https://npm.mycompany.com" || base != "https://npm.mycompany.com" {
		t.Fatalf("Upstream = %q, base = %q, want the registry's URL without the slash", adapter.Upstream, base)
	}
	if adapter.UpstreamHost() == (npm.New()).UpstreamHost() {
		t.Fatal("expected a distinct UpstreamHost from the public default, for separate rate-limit budgets")
	}
	if _, _, ok := npmMirrorAdapter(Deps{}, registries.Registry{}); ok {
		t.Fatal("a mirror without an upstream must not get an adapter")
	}
}

// TestNpmMetadataGET_UsesRegistryUpstream is an end-to-end check that a GET
// is fetched from the mirror row's upstream, with dist.tarball rewritten
// relative to it — not the registry.npmjs.org default.
func TestNpmMetadataGET_UsesRegistryUpstream(t *testing.T) {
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
		Registry:           reg,
		Gateway:            cache.New(reg, storagetest.Shared{Store: memstore.New()}),
		PermissionResolver: testPermissionResolver(),
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  asMember(auth.Principal{TenantID: "t1"}),
		},
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}

	router := NewRouter(withNpmMirrorUpstream(deps, private.URL))
	rec := doNpmRequest(router, http.MethodGet, "/npm/npmjs/left-pad", "kurra_test", nil)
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
		Registry:           reg,
		Gateway:            cache.New(reg, storagetest.Shared{Store: memstore.New()}),
		PermissionResolver: testPermissionResolver(),
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  asMember(auth.Principal{TenantID: "t1"}),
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
			rec := doNpmRequest(router, http.MethodGet, tc.path, "kurra_test", nil)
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
		Registry:           reg,
		Gateway:            cache.New(reg, storagetest.Shared{Store: memstore.New()}),
		PermissionResolver: testPermissionResolver(),
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  asMember(auth.Principal{TenantID: "t1"}),
		},
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}

	rec := doNpmRequest(NewRouter(withNpmMirrorUpstream(deps, private.URL)), http.MethodGet, "/npm/npmjs/left-pad", "kurra_test", nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body = %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), strings.TrimPrefix(private.URL, "http://")) {
		t.Fatalf("response leaked the upstream URL: %s", rec.Body.String())
	}
}
