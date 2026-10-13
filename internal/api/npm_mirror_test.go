package api

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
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
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// fakeUpstreamCreds resolves credentials by tenant and id.
type fakeUpstreamCreds struct {
	mu    sync.Mutex
	creds map[string]upstreamcred.Resolved
}

func (f *fakeUpstreamCreds) put(tenantID, id, scheme, secret string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.creds == nil {
		f.creds = map[string]upstreamcred.Resolved{}
	}
	f.creds[tenantID+"/"+id] = upstreamcred.Resolved{Credential: upstreamcred.Credential{ID: id, TenantID: tenantID, Scheme: scheme}, Secret: secret}
}

func (f *fakeUpstreamCreds) Resolve(_ context.Context, tenantID, id string) (upstreamcred.Resolved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.creds[tenantID+"/"+id]; ok {
		return r, nil
	}
	return upstreamcred.Resolved{}, upstreamcred.ErrNotFound
}

// fakeNpmUpstream is an npm registry that serves one package, "lodash" (and
// @acme/widget), tags its tarball bytes with name, and records what it saw.
type fakeNpmUpstream struct {
	srv   *httptest.Server
	name  string
	mu    sync.Mutex
	auths []string
	paths []string
	hits  atomic.Int32
	// tarballHost, when set, is the host dist.tarball advertises instead of
	// the upstream's own.
	tarballHost string
	// integrity, when set (a string), is the dist.integrity the packument
	// states for every version.
	integrity atomic.Value
}

func newFakeNpmUpstream(t *testing.T, name string) *fakeNpmUpstream {
	t.Helper()
	u := &fakeNpmUpstream{name: name}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		u.mu.Lock()
		u.auths = append(u.auths, r.Header.Get("Authorization"))
		u.paths = append(u.paths, r.URL.Path)
		u.mu.Unlock()
		host := u.tarballHost
		if host == "" {
			host = "http://" + r.Host
		}
		switch r.URL.Path {
		case "/lodash", "/@acme/widget":
			pkg := strings.TrimPrefix(r.URL.Path, "/")
			base := strings.TrimPrefix(pkg, "@acme/")
			dist := map[string]any{"tarball": host + "/" + pkg + "/-/" + base + "-1.0.0.tgz"}
			if integrity, ok := u.integrity.Load().(string); ok {
				dist["integrity"] = integrity
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":     pkg,
				"versions": map[string]any{"1.0.0": map[string]any{"dist": dist}},
			})
		case "/lodash/1.0.0", "/@acme/widget/1.0.0":
			pkg := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/1.0.0")
			base := strings.TrimPrefix(pkg, "@acme/")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": pkg, "version": "1.0.0",
				"dist": map[string]any{"tarball": host + "/" + pkg + "/-/" + base + "-1.0.0.tgz"},
			})
		case "/lodash/-/lodash-1.0.0.tgz", "/@acme/widget/-/widget-1.0.0.tgz":
			_, _ = w.Write([]byte("bytes-from-" + u.name))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *fakeNpmUpstream) sawAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.auths...)
}

func (u *fakeNpmUpstream) sawPaths() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.paths...)
}

// npmMirrorEnv is tenant t1 with two npm mirrors of different upstreams and
// credentials, plus an npm mirror in tenant t2 under the same slug as t1's
// first.
type npmMirrorEnv struct {
	deps     Deps
	storage  *memstore.Store
	store    *fakeRegistryStore
	resolver *registries.Resolver
	creds    *fakeUpstreamCreds
	a, b     *fakeNpmUpstream
	regA     registries.Registry
	regB     registries.Registry
}

func newNpmMirrorEnv(t *testing.T) *npmMirrorEnv {
	t.Helper()
	env := &npmMirrorEnv{
		store:   newFakeRegistryStore(),
		storage: memstore.New(),
		creds:   &fakeUpstreamCreds{},
		a:       newFakeNpmUpstream(t, "a"),
		b:       newFakeNpmUpstream(t, "b"),
	}
	env.creds.put("t1", "cred-a", "bearer", "secret-a")
	env.creds.put("t1", "cred-b", "bearer", "secret-b")
	create := func(r registries.Registry) registries.Registry {
		out, err := env.store.Create(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	env.regA = create(registries.Registry{TenantID: "t1", Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: "mirror-a", DisplayName: "a", UpstreamURL: env.a.srv.URL, UpstreamCredentialID: "cred-a"})
	env.regB = create(registries.Registry{TenantID: "t1", Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: "mirror-b", DisplayName: "b", UpstreamURL: env.b.srv.URL + "/", UpstreamCredentialID: "cred-b"})
	env.resolver = registries.NewResolver(env.store, registries.WithResolverTTL(time.Hour))

	reg := registry.NewManager()
	reg.Register(npm.New())
	gw := cache.New(reg, storagetest.Shared{Store: env.storage})
	gw.UpstreamCredentials = env.creds
	env.deps = Deps{
		Registry:           reg,
		Gateway:            gw,
		PermissionResolver: testPermissionResolver(),
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  asMember(auth.Principal{TenantID: "t1", OrganizationID: "o1"}),
		},
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RegistryResolver:     env.resolver,
		BaseURL:              "https://kurra.example.com",
	}
	return env
}

func (e *npmMirrorEnv) get(path string) *httptest.ResponseRecorder {
	return doNpmRequest(NewRouter(e.deps), http.MethodGet, path, "kurra_test", nil)
}

func tarballOf(t *testing.T, body []byte, version string) string {
	t.Helper()
	var doc struct {
		Dist     struct{ Tarball string } `json:"dist"`
		Versions map[string]struct {
			Dist struct{ Tarball string } `json:"dist"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("invalid JSON %q: %v", body, err)
	}
	if version == "" {
		return doc.Dist.Tarball
	}
	return doc.Versions[version].Dist.Tarball
}

// Two mirrors of one tenant fetch from their own upstream with their own
// credential, and share no cache entry even for the same package.
func TestNpmMirrors_AreIndependent(t *testing.T) {
	env := newNpmMirrorEnv(t)

	for _, tc := range []struct {
		slug string
		up   *fakeNpmUpstream
		auth string
	}{
		{"mirror-a", env.a, "Bearer secret-a"},
		{"mirror-b", env.b, "Bearer secret-b"},
	} {
		rec := env.get("/npm/" + tc.slug + "/lodash")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s packument: status = %d, body = %s", tc.slug, rec.Code, rec.Body.String())
		}
		if got, want := tarballOf(t, rec.Body.Bytes(), "1.0.0"), "https://kurra.example.com/npm/"+tc.slug+"/lodash/-/lodash-1.0.0.tgz"; got != want {
			t.Fatalf("%s tarball = %q, want %q", tc.slug, got, want)
		}

		rec = env.get("/npm/" + tc.slug + "/lodash/-/lodash-1.0.0.tgz")
		if rec.Code != http.StatusOK || rec.Body.String() != "bytes-from-"+tc.up.name {
			t.Fatalf("%s tarball: status = %d, body = %q, want bytes from its own upstream", tc.slug, rec.Code, rec.Body.String())
		}
		for _, got := range tc.up.sawAuth() {
			if got != tc.auth {
				t.Fatalf("%s upstream saw Authorization %q, want only %q", tc.slug, got, tc.auth)
			}
		}
	}

	// A repeat tarball fetch is a cache hit on each mirror's own entry.
	beforeA, beforeB := env.a.hits.Load(), env.b.hits.Load()
	for _, slug := range []string{"mirror-a", "mirror-b"} {
		want := "bytes-from-" + strings.TrimPrefix(slug, "mirror-")
		if rec := env.get("/npm/" + slug + "/lodash/-/lodash-1.0.0.tgz"); rec.Body.String() != want {
			t.Fatalf("%s cached tarball = %q, want %q", slug, rec.Body.String(), want)
		}
	}
	if env.a.hits.Load() != beforeA || env.b.hits.Load() != beforeB {
		t.Fatal("a cached tarball went back to its upstream")
	}
}

// A tarball is held to the dist.integrity its packument states: bytes that are
// not those are refused and nothing is stored; bytes that are, are served.
func TestNpmMirror_TarballIsHeldToThePackumentIntegrity(t *testing.T) {
	sri := func(content string) string {
		sum := sha512.Sum512([]byte(content))
		return "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
	}
	const path = "/npm/mirror-a/lodash/-/lodash-1.0.0.tgz"

	t.Run("a tarball that is not the stated bytes", func(t *testing.T) {
		env := newNpmMirrorEnv(t)
		env.a.integrity.Store(sri("what the publisher uploaded"))
		for i := 0; i < 2; i++ {
			if rec := env.get(path); rec.Code != http.StatusBadGateway {
				t.Fatalf("download %d: status = %d, want 502; body = %q", i, rec.Code, rec.Body.String())
			}
		}
		if n := env.storage.Len(); n != 0 {
			t.Fatalf("store holds %d objects after a refused tarball, want none", n)
		}
	})

	t.Run("a tarball that is", func(t *testing.T) {
		env := newNpmMirrorEnv(t)
		env.a.integrity.Store(sri("bytes-from-a"))
		rec := env.get(path)
		if rec.Code != http.StatusOK || rec.Body.String() != "bytes-from-a" {
			t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
		}
		if n := env.storage.Len(); n != 1 {
			t.Fatalf("store holds %d objects, want the tarball", n)
		}
	})
}

// A mirror's own upstream is the only one asked for a package, whatever
// path the packument and version routes take.
func TestNpmMirrors_PackumentCacheKeyIncludesRegistry(t *testing.T) {
	env := newNpmMirrorEnv(t)
	// Stop upstream a: its mirror can only answer from a copy it already has,
	// and must never answer with b's copy of the same name.
	env.get("/npm/mirror-b/lodash")
	env.a.srv.Close()
	rec := env.get("/npm/mirror-a/lodash")
	if rec.Code == http.StatusOK {
		t.Fatalf("mirror-a answered from another mirror's copy: %s", rec.Body.String())
	}
}

// A tenant that disabled npm gets a 403 on a package document, as it does on a
// tarball, without the upstream being contacted.
func TestNpmMirror_DisabledEcosystemIs403OnPackageDocuments(t *testing.T) {
	env := newNpmMirrorEnv(t)
	env.deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{"disabled_ecosystems": []any{"npm"}}}

	if rec := env.get("/npm/mirror-a/left-pad"); rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("a disabled ecosystem reached the upstream")
	}
}

func TestNpmMirror_RemovedMirrorIs404(t *testing.T) {
	env := newNpmMirrorEnv(t)
	if rec := env.get("/npm/mirror-a/lodash"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	removed, err := env.store.Remove(context.Background(), "t1", env.regA.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(removed)

	before := env.a.hits.Load()
	for _, path := range []string{"/npm/mirror-a/lodash", "/npm/mirror-a/lodash/-/lodash-1.0.0.tgz", "/npm/mirror-a/lodash/1.0.0"} {
		rec := env.get(path)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
		if npmErrorBody(t, rec) == "" {
			t.Fatalf("GET %s: empty npm error", path)
		}
	}
	if env.a.hits.Load() != before {
		t.Fatal("a removed mirror still contacted its upstream")
	}
	// The other mirror is untouched.
	if rec := env.get("/npm/mirror-b/lodash"); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// A mirror whose credential cannot be resolved fails closed: no anonymous
// request reaches its upstream.
func TestNpmMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	env := newNpmMirrorEnv(t)
	// The credential belongs to another tenant, as if the row pointed at it.
	env.creds.creds = map[string]upstreamcred.Resolved{}
	env.creds.put("t2", "cred-a", "bearer", "secret-a")

	for _, path := range []string{"/npm/mirror-a/lodash", "/npm/mirror-a/lodash/1.0.0", "/npm/mirror-a/lodash/-/lodash-1.0.0.tgz"} {
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	rec := doNpmRequest(NewRouter(env.deps), http.MethodPost, "/npm/mirror-a/-/npm/v1/security/advisories/bulk", "kurra_test", []byte(`{"lodash":["1.0.0"]}`))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("audit: status = %d, want 502", rec.Code)
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("upstream contacted %d times without its credential", env.a.hits.Load())
	}
	if env.b.hits.Load() != 0 {
		t.Fatal("the other mirror's upstream was contacted")
	}
}

// A mirror with no credential fetches anonymously.
func TestNpmMirror_NoCredentialIsAnonymous(t *testing.T) {
	env := newNpmMirrorEnv(t)
	up := newFakeNpmUpstream(t, "open")
	anon := registries.Registry{TenantID: "t1", Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: "open", DisplayName: "open", UpstreamURL: up.srv.URL}
	if _, err := env.store.Create(context.Background(), anon); err != nil {
		t.Fatal(err)
	}
	if rec := env.get("/npm/open/lodash"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	for _, a := range up.sawAuth() {
		if a != "" {
			t.Fatalf("anonymous mirror sent Authorization %q", a)
		}
	}
}

func TestNpmMirror_VersionRoute(t *testing.T) {
	env := newNpmMirrorEnv(t)

	for _, tc := range []struct{ path, upstreamPath, want string }{
		{"/npm/mirror-a/lodash/1.0.0", "/lodash/1.0.0", "https://kurra.example.com/npm/mirror-a/lodash/-/lodash-1.0.0.tgz"},
		{"/npm/mirror-a/@acme/widget/1.0.0", "/@acme/widget/1.0.0", "https://kurra.example.com/npm/mirror-a/@acme/widget/-/widget-1.0.0.tgz"},
	} {
		rec := env.get(tc.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body = %s", tc.path, rec.Code, rec.Body.String())
		}
		if got := tarballOf(t, rec.Body.Bytes(), ""); got != tc.want {
			t.Fatalf("GET %s: top-level tarball = %q, want %q", tc.path, got, tc.want)
		}
		if paths := env.a.sawPaths(); paths[len(paths)-1] != tc.upstreamPath {
			t.Fatalf("GET %s: upstream path = %q, want %q", tc.path, paths[len(paths)-1], tc.upstreamPath)
		}
	}

	// Shapes that are neither a name nor name/version are not proxied.
	before := env.a.hits.Load()
	for _, path := range []string{"/npm/mirror-a/lodash/1.0.0/extra", "/npm/mirror-a/@acme/widget/1.0.0/extra", "/npm/mirror-a/@acme"} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.hits.Load() != before {
		t.Fatal("a malformed package path reached the upstream")
	}
}

// An upstream that advertises tarballs on another host or scheme is still
// rewritten to this registry, and never contacted for the tarball itself.
func TestNpmMirror_RewritesTarballsOnOtherHosts(t *testing.T) {
	env := newNpmMirrorEnv(t)
	for _, host := range []string{"https://cdn.example.net", "http://registry.invalid:8080"} {
		env.a.tarballHost = host
		rec := env.get("/npm/mirror-a/lodash")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if got, want := tarballOf(t, rec.Body.Bytes(), "1.0.0"), "https://kurra.example.com/npm/mirror-a/lodash/-/lodash-1.0.0.tgz"; got != want {
			t.Fatalf("host %s: tarball = %q, want %q", host, got, want)
		}
	}
}

func TestNpmTarballRelPath(t *testing.T) {
	for _, tc := range []struct {
		name, tarball, upstream, pkg, want string
		ok                                 bool
	}{
		{"same prefix", "https://registry.npmjs.org/a/-/a-1.tgz", "https://registry.npmjs.org", "a", "a/-/a-1.tgz", true},
		{"scheme differs", "http://up.example/a/-/a-1.tgz", "https://up.example", "a", "a/-/a-1.tgz", true},
		{"upstream path prefix", "https://up.example/repo/a/-/a-1.tgz", "https://up.example/repo", "a", "a/-/a-1.tgz", true},
		{"other host", "https://cdn.example/a/-/a-1.tgz", "https://up.example", "a", "a/-/a-1.tgz", true},
		{"scoped other host", "https://cdn.example/@s/a/-/a-1.tgz", "https://up.example", "@s/a", "@s/a/-/a-1.tgz", true},
		{"other host other package", "https://cdn.example/b/-/b-1.tgz", "https://up.example", "a", "", false},
		{"other host without a tarball path", "https://cdn.example/a", "https://up.example", "a", "", false},
		{"not a url", "a-1.tgz", "https://up.example", "a", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := npmTarballRelPath(tc.tarball, tc.upstream, tc.pkg)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("npmTarballRelPath = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// With the upstream unreachable a mirror still answers from the last
// packument it fetched.
func TestNpmMirror_UnreachableUpstreamServesStale(t *testing.T) {
	env := newNpmMirrorEnv(t)
	first := env.get("/npm/mirror-a/lodash")
	if first.Code != http.StatusOK {
		t.Fatalf("status = %d", first.Code)
	}
	env.a.srv.Close()

	second := env.get("/npm/mirror-a/lodash")
	if second.Code != http.StatusOK || second.Body.String() != first.Body.String() {
		t.Fatalf("stale serve: status = %d, body = %q, want the earlier body", second.Code, second.Body.String())
	}
	// A package never fetched has nothing to serve.
	if rec := env.get("/npm/mirror-a/@acme/widget"); rec.Code != http.StatusBadGateway {
		t.Fatalf("uncached package: status = %d, want 502", rec.Code)
	}
}

// Writes to a mirror are refused (405) and never reach its upstream.
func TestNpmMirror_WriteRoutesStay405(t *testing.T) {
	env := newNpmMirrorEnv(t)
	deps := env.deps
	tokens := newFakeTokenStore()
	tokens.tokens["tok-admin"] = auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), UserID: "u"}
	deps.Tokens = tokens
	deps.PermissionResolver = NewPermissionResolver(rbactest.NewStore(), nil)
	router := NewRouter(deps)

	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		rec := doNpmRequest(router, method, "/npm/mirror-a/lodash", "tok-admin", []byte(`{}`))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: status = %d, want 405", method, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("a write reached the upstream")
	}
}

// Another tenant's registry of the same slug is a different registry.
func TestNpmMirror_SlugOfAnotherTenantIsNotServed(t *testing.T) {
	env := newNpmMirrorEnv(t)
	other := newFakeNpmUpstream(t, "other")
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t2", Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: "t2-only", DisplayName: "x", UpstreamURL: other.srv.URL}); err != nil {
		t.Fatal(err)
	}
	if rec := env.get("/npm/t2-only/lodash"); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if other.hits.Load() != 0 {
		t.Fatal("another tenant's upstream was contacted")
	}
}
