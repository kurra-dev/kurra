package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	cargoreg "github.com/kurra-dev/kurra/internal/registry/cargo"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

const cargoMirrorBase = "https://kurra.example.com"

// fakeCargoUpstream is a sparse registry with its index on one host and its
// crates on another, as index.crates.io and static.crates.io are. It has the
// crates "foo" (1.0.0) and "bar" (1.0.0), tags crate bytes with its name, and
// records what each host saw.
type fakeCargoUpstream struct {
	name      string
	index, dl *httptest.Server

	mu         sync.Mutex
	indexAuths []string
	dlAuths    []string
	indexHits  atomic.Int32
	dlHits     atomic.Int32
}

func cargoCrateBytes(upstream, crate, version string) []byte {
	return []byte("crate-from-" + upstream + ":" + crate + "-" + version)
}

func cargoCksum(upstream, crate, version string) string {
	sum := sha256.Sum256(cargoCrateBytes(upstream, crate, version))
	return hex.EncodeToString(sum[:])
}

func newFakeCargoUpstream(t *testing.T, name string) *fakeCargoUpstream {
	t.Helper()
	u := &fakeCargoUpstream{name: name}
	u.dl = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.dlHits.Add(1)
		u.mu.Lock()
		u.dlAuths = append(u.dlAuths, r.Header.Get("Authorization"))
		u.mu.Unlock()
		switch r.URL.Path {
		case "/dl/foo/1.0.0/download", "/dl/bar/1.0.0/download":
			parts := strings.Split(r.URL.Path, "/")
			_, _ = w.Write(cargoCrateBytes(u.name, parts[2], parts[3]))
		default:
			http.NotFound(w, r)
		}
	}))
	u.index = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.indexHits.Add(1)
		u.mu.Lock()
		u.indexAuths = append(u.indexAuths, r.Header.Get("Authorization"))
		u.mu.Unlock()
		switch r.URL.Path {
		case "/config.json":
			_, _ = w.Write([]byte(`{"dl":"` + u.dl.URL + `/dl","api":"https://crates.io"}`))
		case "/3/f/foo", "/3/b/bar":
			crate := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			line, _ := json.Marshal(map[string]any{"name": crate, "vers": "1.0.0", "cksum": cargoCksum(u.name, crate, "1.0.0"), "deps": []any{}, "features": map[string]any{}, "yanked": false})
			_, _ = w.Write(append(line, '\n'))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.index.Close)
	t.Cleanup(u.dl.Close)
	return u
}

func (u *fakeCargoUpstream) sawIndexAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.indexAuths...)
}

func (u *fakeCargoUpstream) sawDownloadAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.dlAuths...)
}

func (u *fakeCargoUpstream) totalHits() int32 { return u.indexHits.Load() + u.dlHits.Load() }

// cargoMirrorEnv is tenant t1 with two cargo mirrors of different upstreams
// and credentials.
type cargoMirrorEnv struct {
	deps     Deps
	store    *fakeRegistryStore
	storage  *memstore.Store
	resolver *registries.Resolver
	creds    *fakeUpstreamCreds
	a, b     *fakeCargoUpstream
	regA     registries.Registry
	regB     registries.Registry
}

func newCargoMirrorEnv(t *testing.T) *cargoMirrorEnv {
	t.Helper()
	env := &cargoMirrorEnv{
		store:   newFakeRegistryStore(),
		storage: memstore.New(),
		creds:   &fakeUpstreamCreds{},
		a:       newFakeCargoUpstream(t, "a"),
		b:       newFakeCargoUpstream(t, "b"),
	}
	env.creds.put("t1", "cred-a", "raw", "secret-a")
	env.creds.put("t1", "cred-b", "raw", "secret-b")
	create := func(r registries.Registry) registries.Registry {
		out, err := env.store.Create(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	env.regA = create(registries.Registry{TenantID: "t1", Ecosystem: registries.Cargo, Kind: registries.KindMirror, Slug: "mirror-a", DisplayName: "a", UpstreamURL: "sparse+" + env.a.index.URL + "/", UpstreamCredentialID: "cred-a"})
	env.regB = create(registries.Registry{TenantID: "t1", Ecosystem: registries.Cargo, Kind: registries.KindMirror, Slug: "mirror-b", DisplayName: "b", UpstreamURL: env.b.index.URL, UpstreamCredentialID: "cred-b"})
	env.resolver = registries.NewResolver(env.store, registries.WithResolverTTL(time.Hour))

	reg := registry.NewManager()
	reg.Register(cargoreg.New())
	gw := cache.New(reg, storagetest.Shared{Store: env.storage})
	gw.UpstreamCredentials = env.creds
	env.deps = Deps{
		Registry: reg,
		Gateway:  gw,
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RegistryResolver:     env.resolver,
		BaseURL:              cargoMirrorBase,
	}
	return env
}

func (e *cargoMirrorEnv) do(method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "kurra_test")
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	return rec
}

func (e *cargoMirrorEnv) get(path string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, path)
}

// Two mirrors of one tenant fetch from their own upstream with their own
// credential, and the credential reaches the index host only, never the host
// crates are downloaded from.
func TestCargoMirrors_AreIndependent(t *testing.T) {
	env := newCargoMirrorEnv(t)

	for _, tc := range []struct {
		slug string
		up   *fakeCargoUpstream
		auth string
	}{
		{"mirror-a", env.a, "secret-a"},
		{"mirror-b", env.b, "secret-b"},
	} {
		rec := env.get("/cargo/" + tc.slug + "/config.json")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s config: status = %d, body = %s", tc.slug, rec.Code, rec.Body.String())
		}
		var cfg map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg["dl"] != cargoMirrorBase+"/cargo/"+tc.slug+"/api/v1/crates" || cfg["api"] != cargoMirrorBase+"/cargo/"+tc.slug || cfg["auth-required"] != true {
			t.Fatalf("%s config = %v", tc.slug, cfg)
		}
		if strings.Contains(rec.Body.String(), "crates.io") || strings.Contains(rec.Body.String(), tc.up.dl.URL) {
			t.Fatalf("%s config names the upstream: %s", tc.slug, rec.Body.String())
		}

		rec = env.get("/cargo/" + tc.slug + "/3/f/foo")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), cargoCksum(tc.up.name, "foo", "1.0.0")) {
			t.Fatalf("%s index: status = %d, body = %s", tc.slug, rec.Code, rec.Body.String())
		}
		rec = env.get("/cargo/" + tc.slug + "/api/v1/crates/foo/1.0.0/download")
		if rec.Code != http.StatusOK || rec.Body.String() != string(cargoCrateBytes(tc.up.name, "foo", "1.0.0")) {
			t.Fatalf("%s download: status = %d, body = %q", tc.slug, rec.Code, rec.Body.String())
		}

		for _, got := range tc.up.sawIndexAuth() {
			if got != tc.auth {
				t.Fatalf("%s index host saw Authorization %q, want %q", tc.slug, got, tc.auth)
			}
		}
		if tc.up.dlHits.Load() == 0 {
			t.Fatalf("%s: the crate was not fetched from the download host", tc.slug)
		}
		for _, got := range tc.up.sawDownloadAuth() {
			if got != "" {
				t.Fatalf("%s download host saw Authorization %q: the credential must stay on the index host", tc.slug, got)
			}
		}
	}
}

// An index file is cached per registry: the same crate through the second
// mirror is that mirror's own copy, not the first mirror's.
func TestCargoMirrors_IndexCacheIsPerRegistry(t *testing.T) {
	env := newCargoMirrorEnv(t)
	env.get("/cargo/mirror-a/3/f/foo")
	env.a.index.Close() // only a stale copy can answer from here on

	rec := env.get("/cargo/mirror-b/3/f/foo")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), cargoCksum("b", "foo", "1.0.0")) {
		t.Fatalf("mirror-b: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// Crates are stored under the registry's own prefix, so removing the registry
// removes its cache, and a second request is a cache hit.
func TestCargoMirror_CratesAreStoredUnderTheRegistryPrefix(t *testing.T) {
	env := newCargoMirrorEnv(t)
	for i := 0; i < 2; i++ {
		if rec := env.get("/cargo/mirror-a/api/v1/crates/foo/1.0.0/download"); rec.Code != http.StatusOK {
			t.Fatalf("download %d: status = %d", i, rec.Code)
		}
	}
	if n := env.a.dlHits.Load(); n != 1 {
		t.Fatalf("download host hit %d times, want 1 (the second is a cache hit)", n)
	}
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 1 || env.storage.Len() != 1 {
		t.Fatalf("objects under the registry prefix = %v, store holds %d, want exactly the one crate", page.Objects, env.storage.Len())
	}
}

func TestCargoMirror_RemovedMirrorIs404(t *testing.T) {
	env := newCargoMirrorEnv(t)
	if rec := env.get("/cargo/mirror-a/api/v1/crates/foo/1.0.0/download"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	removed, err := env.store.Remove(context.Background(), "t1", env.regA.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(removed)

	before := env.a.totalHits()
	for _, path := range []string{"/cargo/mirror-a/config.json", "/cargo/mirror-a/3/f/foo", "/cargo/mirror-a/api/v1/crates/foo/1.0.0/download"} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.totalHits() != before {
		t.Fatal("a removed mirror still contacted its upstream")
	}
	if rec := env.get("/cargo/mirror-b/3/f/foo"); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// A mirror whose credential cannot be resolved fails closed: no anonymous
// request reaches its upstream, on any route.
func TestCargoMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	env := newCargoMirrorEnv(t)
	// The credential belongs to another tenant, as if the row pointed at it.
	env.creds.creds = map[string]upstreamcred.Resolved{}
	env.creds.put("t2", "cred-a", "raw", "secret-a")

	for _, path := range []string{
		"/cargo/mirror-a/config.json",
		"/cargo/mirror-a/3/f/foo",
		"/cargo/mirror-a/api/v1/crates/foo/1.0.0/download",
	} {
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream without its credential", env.a.totalHits())
	}
}

// A mirror with no credential fetches anonymously: no Authorization header
// reaches the upstream, not even the client's own token.
func TestCargoMirror_NoCredentialIsAnonymous(t *testing.T) {
	env := newCargoMirrorEnv(t)
	anon := newFakeCargoUpstream(t, "anon")
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.Cargo, Kind: registries.KindMirror, Slug: "anon", DisplayName: "anon", UpstreamURL: anon.index.URL}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/cargo/anon/config.json", "/cargo/anon/3/f/foo", "/cargo/anon/api/v1/crates/foo/1.0.0/download"} {
		if rec := env.get(path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
	}
	for _, got := range append(anon.sawIndexAuth(), anon.sawDownloadAuth()...) {
		if got != "" {
			t.Fatalf("anonymous mirror sent Authorization %q", got)
		}
	}
}

// A credential is sent to a download host only when it is the index's own
// origin (a private registry serving crates itself).
func TestCargoMirror_CredentialGoesToTheSameOriginDownloadHost(t *testing.T) {
	env := newCargoMirrorEnv(t)
	var gotAuth atomic.Value
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/config.json":
			_, _ = w.Write([]byte(`{"dl":"` + srv.URL + `/crates/{crate}/{crate}-{version}.crate"}`))
		case "/3/f/foo":
			sum := sha256.Sum256([]byte("private-crate"))
			_, _ = w.Write([]byte(`{"name":"foo","vers":"1.0.0","cksum":"` + hex.EncodeToString(sum[:]) + `"}` + "\n"))
		case "/crates/foo/foo-1.0.0.crate":
			gotAuth.Store(r.Header.Get("Authorization"))
			_, _ = w.Write([]byte("private-crate"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.Cargo, Kind: registries.KindMirror, Slug: "private", DisplayName: "p", UpstreamURL: srv.URL, UpstreamCredentialID: "cred-a"}); err != nil {
		t.Fatal(err)
	}
	rec := env.get("/cargo/private/api/v1/crates/foo/1.0.0/download")
	if rec.Code != http.StatusOK || rec.Body.String() != "private-crate" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if got, _ := gotAuth.Load().(string); got != "secret-a" {
		t.Fatalf("same-origin download host saw Authorization %q, want the registry credential", got)
	}
}

// The crate and version in a download path become a URL and a storage key, so
// anything that is not a crate name and a version is refused before any fetch.
func TestCargoMirror_RefusesMalformedNames(t *testing.T) {
	env := newCargoMirrorEnv(t)
	for _, path := range []string{
		"/cargo/mirror-a/api/v1/crates/fo%3Fo/1.0.0/download",
		"/cargo/mirror-a/api/v1/crates/fo%23o/1.0.0/download",
		"/cargo/mirror-a/api/v1/crates/foo/1.0.0%3Fx=1/download",
		"/cargo/mirror-a/api/v1/crates/foo/1.0.0%2F..%2Fx/download",
		"/cargo/mirror-a/api/v1/crates/foo/1.0.0:x/download",
	} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream", env.a.totalHits())
	}
}

// A crate the index does not know is a 404; the download host is not asked.
func TestCargoMirror_UnknownCrateIs404(t *testing.T) {
	env := newCargoMirrorEnv(t)
	if rec := env.get("/cargo/mirror-a/api/v1/crates/nosuch/1.0.0/download"); rec.Code != http.StatusNotFound {
		t.Fatalf("download: status = %d, want 404", rec.Code)
	}
	if rec := env.get("/cargo/mirror-a/no/su/nosuch"); rec.Code != http.StatusNotFound {
		t.Fatalf("index: status = %d, want 404", rec.Code)
	}
	if env.a.dlHits.Load() != 0 {
		t.Fatal("the download host was asked for an unknown crate")
	}
}

// A crate refused by name costs the upstream nothing: its checksum and
// download location are not looked up first.
func TestCargoMirror_RefusedCrateIsNotLookedUpUpstream(t *testing.T) {
	env := newCargoMirrorEnv(t)
	env.deps.Gateway.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"one edit from a popular package"}}}

	rec := env.get("/cargo/mirror-a/api/v1/crates/foo/1.0.0/download")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("the upstream was asked %d time(s) for a refused crate", env.a.totalHits())
	}
}

// An upstream that refuses kurra's credential does not make cargo think its
// own token is bad.
func TestCargoMirror_UpstreamUnauthorizedIs502(t *testing.T) {
	env := newCargoMirrorEnv(t)
	deny := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(deny.Close)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.Cargo, Kind: registries.KindMirror, Slug: "deny", DisplayName: "d", UpstreamURL: deny.URL}); err != nil {
		t.Fatal(err)
	}
	if rec := env.get("/cargo/deny/3/f/foo"); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
}

// A config.json that is not JSON is a 502, and the upstream's document is
// never returned as it is.
func TestCargoMirror_UnparseableConfigIs502(t *testing.T) {
	env := newCargoMirrorEnv(t)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"dl": "https://static.example/crates", "api":`))
	}))
	t.Cleanup(bad.Close)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.Cargo, Kind: registries.KindMirror, Slug: "bad", DisplayName: "bad", UpstreamURL: bad.URL}); err != nil {
		t.Fatal(err)
	}
	rec := env.get("/cargo/bad/config.json")
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "static.example") {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

// With the upstream down, an index file served before is served again, marked
// stale.
func TestCargoMirror_ServesStaleWhenUpstreamDown(t *testing.T) {
	env := newCargoMirrorEnv(t)
	if rec := env.get("/cargo/mirror-a/3/f/foo"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.index.Close()

	rec := env.get("/cargo/mirror-a/3/f/foo")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("status = %d, X-Kurra-Stale = %q, want a stale 200", rec.Code, rec.Header().Get("X-Kurra-Stale"))
	}
	if !strings.Contains(rec.Body.String(), cargoCksum("a", "foo", "1.0.0")) {
		t.Fatalf("stale body is not the index file: %s", rec.Body.String())
	}
}

// Mirror writes stay refused, in cargo's error shape, without touching the
// upstream. Yank and unyank need cargo:delete, which a publisher lacks, so they
// are a 403 before the 405.
func TestCargoMirror_WritesAreRefused(t *testing.T) {
	env := newCargoMirrorEnv(t)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodPut, "/cargo/mirror-a/api/v1/crates/new", http.StatusMethodNotAllowed},
		{http.MethodPut, "/cargo/mirror-a/api/v1/crates/foo/1.0.0/unyank", http.StatusForbidden},
		{http.MethodDelete, "/cargo/mirror-a/api/v1/crates/foo/1.0.0/yank", http.StatusForbidden},
		{http.MethodPut, "/cargo/mirror-a/api/v1/crates/foo/owners", http.StatusMethodNotAllowed},
	} {
		rec := env.do(tc.method, tc.path)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), `"errors":[{"detail"`) {
			t.Errorf("%s %s: status = %d, want %d, body = %s", tc.method, tc.path, rec.Code, tc.status, rec.Body.String())
		}
		if tc.status == http.StatusForbidden && !strings.Contains(rec.Body.String(), string(rbac.PermissionCargoDelete)) {
			t.Errorf("%s %s: body = %s, want it to name %s", tc.method, tc.path, rec.Body.String(), rbac.PermissionCargoDelete)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream", env.a.totalHits())
	}
}
