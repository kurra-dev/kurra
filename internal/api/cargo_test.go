package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	cargoreg "github.com/kurra-dev/kurra/internal/registry/cargo"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestCargoAuthToken(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/cargo/crates/config.json", nil)
	if _, ok := cargoAuthToken(req); ok {
		t.Fatal("expected no token when Authorization header is absent")
	}

	req.Header.Set("Authorization", "kurra_sometoken")
	token, ok := cargoAuthToken(req)
	if !ok || token != "kurra_sometoken" {
		t.Fatalf("cargoAuthToken = %q, %v; want \"kurra_sometoken\", true", token, ok)
	}

	// Cargo sends the raw token with no scheme prefix (RFC 3139) — unlike
	// bearerToken, a "Bearer " prefix should NOT be stripped here.
	req.Header.Set("Authorization", "Bearer kurra_sometoken")
	if token, _ := cargoAuthToken(req); token != "Bearer kurra_sometoken" {
		t.Fatalf("cargoAuthToken should return the header verbatim, got %q", token)
	}
}

func TestRewriteCargoConfig(t *testing.T) {
	body := []byte(`{"dl":"https://static.crates.io/crates","api":"https://crates.io"}`)

	rewritten, err := rewriteCargoConfig(body, "http://kurra.example/cargo/crates")
	if err != nil {
		t.Fatalf("rewriteCargoConfig: %v", err)
	}
	got := string(rewritten)

	if !strings.Contains(got, `"dl":"http://kurra.example/cargo/crates/api/v1/crates"`) {
		t.Fatalf("dl not rewritten as expected: %s", got)
	}
	if !strings.Contains(got, `"auth-required":true`) {
		t.Fatalf("auth-required not forced to true: %s", got)
	}
}

// TestRewriteCargoConfig_ApiAlwaysSelf pins that cargo sends the
// kurra token to whatever host "api" names (publish, yank, owner,
// search), so it must never be left pointing at crates.io.
func TestRewriteCargoConfig_ApiAlwaysSelf(t *testing.T) {
	body := []byte(`{"dl":"https://static.crates.io/crates","api":"https://crates.io"}`)

	rewritten, err := rewriteCargoConfig(body, "http://kurra.example/cargo/crates")
	if err != nil {
		t.Fatalf("rewriteCargoConfig: %v", err)
	}
	got := string(rewritten)
	if !strings.Contains(got, `"api":"http://kurra.example/cargo/crates"`) {
		t.Fatalf("api should always be the registry's own URL: %s", got)
	}
	if strings.Contains(got, "crates.io") {
		t.Fatalf("rewritten config still names crates.io: %s", got)
	}
}

func TestRewriteCargoConfig_InvalidJSON(t *testing.T) {
	if _, err := rewriteCargoConfig([]byte("not json"), "http://kurra.example/cargo/crates"); err == nil {
		t.Fatal("expected an error for invalid upstream JSON")
	}
}

// TestCargoConfigHandler_RewriteFailureIs502 checks that a config.json
// kurra can't rewrite is a 502, never the raw upstream body
// (its "dl"/"api" would send cargo straight upstream).
func TestCargoConfigHandler_RewriteFailureIs502(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"dl":"https://static.crates.io/crates","api":"https://crates.io"`))
	}))
	defer upstream.Close()
	reg := registry.NewManager()
	deps := Deps{Registry: reg, Gateway: cache.New(reg, storagetest.Shared{Store: memstore.New()})}

	rec := httptest.NewRecorder()
	c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/cargo/crates/config.json", nil))
	withTestPrincipal(c)
	cargoConfigHandler(c, deps, registries.Registry{ID: "r1", TenantID: "t1", Ecosystem: registries.Cargo, Kind: registries.KindMirror, UpstreamURL: upstream.URL}, "http://kurra.example/cargo/crates")

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body = %q", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "crates.io") {
		t.Fatalf("response leaked the upstream URL: %s", rec.Body.String())
	}
}

// TestCargoParseDownloadPath_RejectsTraversal is a regression test for
// the path-traversal fix: Cut only splits on the *first* "/", so version
// could otherwise absorb extra "/"/".." segments that flow into a
// storage key.
func TestCargoParseDownloadPath_RejectsTraversal(t *testing.T) {
	cases := []struct {
		name        string
		path        string
		wantCrate   string
		wantVersion string
		wantOK      bool
	}{
		{"well-formed", "api/v1/crates/serde/1.0.0/download", "serde", "1.0.0", true},
		{"traversal absorbed into version", "api/v1/crates/foo/../../bar/download", "", "", false},
		{"traversal in crate", "api/v1/crates/../etc/1.0.0/download", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			crate, version, ok := cargoParseDownloadPath(tc.path)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (crate=%q version=%q)", ok, tc.wantOK, crate, version)
			}
			if ok && (crate != tc.wantCrate || version != tc.wantVersion) {
				t.Fatalf("got crate=%q version=%q, want crate=%q version=%q", crate, version, tc.wantCrate, tc.wantVersion)
			}
		})
	}
}

// TestCargoParseYankPath_RejectsTraversal is
// TestCargoParseDownloadPath_RejectsTraversal's yank/unyank sibling —
// same first-"/"-only Cut issue.
func TestCargoParseYankPath_RejectsTraversal(t *testing.T) {
	crate, version, ok := cargoParseYankPath("api/v1/crates/foo/../../bar/yank", "yank")
	if ok {
		t.Fatalf("expected traversal to be rejected, got crate=%q version=%q", crate, version)
	}
}

const cargoPublicBase = "https://kurra.example.com"

// cargoRouterEnv is tenant t1 with a Cargo mirror "crates" and a hosted Cargo
// registry "hosted" but no hosted implementation wired, and a fake crates.io.
type cargoRouterEnv struct {
	deps     Deps
	upstream *httptest.Server
	hits     atomic.Int32
}

func newCargoRouterEnv(t *testing.T) *cargoRouterEnv {
	t.Helper()
	env := &cargoRouterEnv{}
	env.upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.hits.Add(1)
		switch r.URL.Path {
		case "/config.json":
			_, _ = w.Write([]byte(`{"dl":"https://static.crates.io/crates","api":"https://crates.io"}`))
		case "/3/f/foo":
			_, _ = w.Write([]byte(`{"name":"foo","vers":"1.0.0","cksum":"ff","deps":[],"features":{},"yanked":false}` + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(env.upstream.Close)

	store := newFakeRegistryStore()
	for _, r := range []registries.Registry{
		{TenantID: "t1", Ecosystem: registries.Cargo, Kind: registries.KindMirror, Slug: "crates", DisplayName: "crates", UpstreamURL: env.upstream.URL},
		{TenantID: "t1", Ecosystem: registries.Cargo, Kind: registries.KindHosted, Slug: "hosted", DisplayName: "hosted"},
	} {
		if _, err := store.Create(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	reg := registry.NewManager()
	reg.Register(cargoreg.New())
	env.deps = Deps{
		Registry: reg,
		Gateway:  cache.New(reg, storagetest.Shared{Store: memstore.New()}),
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RegistryResolver:     registries.NewResolver(store, registries.WithResolverTTL(time.Hour)),
		BaseURL:              cargoPublicBase,
	}
	return env
}

func (e *cargoRouterEnv) do(method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Host = "evil.example"
	req.Header.Set("Authorization", "kurra_test")
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	return rec
}

// A mirror's config.json is its upstream's with dl and api rewritten to the
// registry's own URL, built on the configured base URL and never on the Host
// header.
func TestCargoMirror_ConfigPointsAtTheRegistry(t *testing.T) {
	env := newCargoRouterEnv(t)
	rec := env.do(http.MethodGet, "/cargo/crates/config.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var cfg map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["dl"] != cargoPublicBase+"/cargo/crates/api/v1/crates" || cfg["api"] != cargoPublicBase+"/cargo/crates" || cfg["auth-required"] != true {
		t.Fatalf("config = %v", cfg)
	}
	if strings.Contains(rec.Body.String(), "evil.example") {
		t.Fatalf("the request's Host reached a generated URL: %s", rec.Body.String())
	}
}

func TestCargoMirror_ServesIndexUnderThePrefix(t *testing.T) {
	env := newCargoRouterEnv(t)
	rec := env.do(http.MethodGet, "/cargo/crates/3/f/foo")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"vers":"1.0.0"`) {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// The unprefixed routes of earlier versions are gone.
func TestCargo_UnprefixedRoutesAreNotServed(t *testing.T) {
	env := newCargoRouterEnv(t)
	for _, path := range []string{"/cargo/config.json", "/cargo/3/f/foo", "/cargo/api/v1/crates/foo/1.0.0/download"} {
		if rec := env.do(http.MethodGet, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if n := env.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the upstream", n)
	}
	if rec := env.do(http.MethodPut, "/cargo/api/v1/crates/new"); rec.Code != http.StatusNotFound {
		t.Fatalf("PUT status = %d, want 404", rec.Code)
	}
}

func TestCargo_UnknownRegistryIs404InCargoErrorShape(t *testing.T) {
	env := newCargoRouterEnv(t)
	rec := env.do(http.MethodGet, "/cargo/nope/config.json")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"errors":[{"detail"`) {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// Without a hosted implementation wired, a hosted registry reads as 404 and
// takes no writes; a mirror takes none either. Nothing reaches the upstream.
// The publisher token lacks cargo:delete, so a yank is a 403 before the 405.
func TestCargo_NoHostedHandler(t *testing.T) {
	env := newCargoRouterEnv(t)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/cargo/hosted/config.json", http.StatusNotFound},
		{http.MethodGet, "/cargo/hosted/3/f/foo", http.StatusNotFound},
		{http.MethodPut, "/cargo/hosted/api/v1/crates/new", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/cargo/hosted/api/v1/crates/foo/1.0.0/yank", http.StatusForbidden},
		{http.MethodPut, "/cargo/crates/api/v1/crates/new", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/cargo/crates/api/v1/crates/foo/1.0.0/yank", http.StatusForbidden},
	} {
		rec := env.do(tc.method, tc.path)
		if rec.Code != tc.want || !strings.Contains(rec.Body.String(), `"errors":[{"detail"`) {
			t.Errorf("%s %s: status = %d, body = %s; want %d in cargo's error shape", tc.method, tc.path, rec.Code, rec.Body.String(), tc.want)
		}
	}
	if n := env.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the upstream", n)
	}
}

// Without a registry resolver no Cargo route is registered.
func TestCargo_NoRoutesWithoutResolver(t *testing.T) {
	router := NewRouter(Deps{Registry: registry.NewManager()})
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		req := httptest.NewRequest(method, "/cargo/crates/api/v1/crates/new", nil)
		req.Header.Set("Authorization", "kurra_sometoken")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", method, rec.Code)
		}
	}
}
