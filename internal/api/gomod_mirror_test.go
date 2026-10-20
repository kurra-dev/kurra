package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

var fakeGoPath = regexp.MustCompile(`^/(.+)/(?:@latest|@v/list|@v/([^/]+)\.(info|mod|zip))$`)

// fakeGoUpstream is a Go module proxy that serves every version of every
// module except missing.example/m (404) and gone.example/m (410). It tags
// file bytes with its name and records what it saw.
type fakeGoUpstream struct {
	name string
	srv  *httptest.Server

	mu    sync.Mutex
	auths []string
	paths []string
	hits  atomic.Int32
	// status, when non-zero, answers every request with it.
	status atomic.Int32
}

func goFileBytes(upstream, module, file string) []byte {
	return []byte(upstream + ":" + module + ":" + file)
}

func newFakeGoUpstream(t *testing.T, name string) *fakeGoUpstream {
	t.Helper()
	u := &fakeGoUpstream{name: name}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		u.mu.Lock()
		u.auths = append(u.auths, r.Header.Get("Authorization"))
		u.paths = append(u.paths, r.URL.Path)
		u.mu.Unlock()
		if s := int(u.status.Load()); s != 0 {
			w.WriteHeader(s)
			return
		}
		m := fakeGoPath.FindStringSubmatch(r.URL.Path)
		if m == nil {
			http.NotFound(w, r)
			return
		}
		switch m[1] {
		case "missing.example/m":
			http.NotFound(w, r)
			return
		case "gone.example/m":
			w.WriteHeader(http.StatusGone)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/@latest"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Version":"v1.0.0","Origin":"` + u.name + `"}`))
		case strings.HasSuffix(r.URL.Path, "/@v/list"):
			_, _ = w.Write([]byte("v1.0.0\n"))
		default:
			if m[3] == "info" {
				w.Header().Set("Content-Type", "application/json")
			}
			_, _ = w.Write(goFileBytes(u.name, m[1], m[2]+"."+m[3]))
		}
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *fakeGoUpstream) sawAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.auths...)
}

func (u *fakeGoUpstream) sawPaths() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.paths...)
}

// goMirrorEnv is tenant t1 with two Go mirrors of different upstreams and
// credentials.
type goMirrorEnv struct {
	deps     Deps
	store    *fakeRegistryStore
	storage  *memstore.Store
	resolver *registries.Resolver
	creds    *fakeUpstreamCreds
	a, b     *fakeGoUpstream
	regA     registries.Registry
	regB     registries.Registry
}

func newGoMirrorEnv(t *testing.T) *goMirrorEnv {
	t.Helper()
	env := &goMirrorEnv{
		store:   newFakeRegistryStore(),
		storage: memstore.New(),
		creds:   &fakeUpstreamCreds{},
		a:       newFakeGoUpstream(t, "a"),
		b:       newFakeGoUpstream(t, "b"),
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
	env.regA = create(registries.Registry{TenantID: "t1", Ecosystem: registries.Go, Kind: registries.KindMirror, Slug: "mirror-a", DisplayName: "a", UpstreamURL: env.a.srv.URL + "/", UpstreamCredentialID: "cred-a"})
	env.regB = create(registries.Registry{TenantID: "t1", Ecosystem: registries.Go, Kind: registries.KindMirror, Slug: "mirror-b", DisplayName: "b", UpstreamURL: env.b.srv.URL, UpstreamCredentialID: "cred-b"})
	env.resolver = registries.NewResolver(env.store, registries.WithResolverTTL(time.Hour))

	gw := cache.New(registry.NewManager(), storagetest.Shared{Store: env.storage})
	gw.UpstreamCredentials = env.creds
	env.deps = Deps{
		Registry: registry.NewManager(),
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
	}
	return env
}

func (e *goMirrorEnv) get(path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	return rec
}

// goHostedStub answers every hosted request with a 404 marker, so a test can
// tell a hosted answer from a mirror's.
type goHostedStub struct{}

func (goHostedStub) ServeMeta(c *gin.Context, _ registries.Registry, _, _ string) {
	c.String(http.StatusNotFound, "hosted")
}

func (goHostedStub) ServeContent(c *gin.Context, _ registries.Registry, _, _, _ string) {
	c.String(http.StatusNotFound, "hosted")
}

func (goHostedStub) ServeUnsupported(c *gin.Context, _ registries.Registry) {
	c.String(http.StatusMethodNotAllowed, "hosted")
}

func goMirrorURLs(slug, module string) []string {
	base := "/go/" + slug + "/" + module
	return []string{base + "/@latest", base + "/@v/list", base + "/@v/v1.0.0.info", base + "/@v/v1.0.0.mod", base + "/@v/v1.0.0.zip"}
}

// Two mirrors of one tenant fetch from their own upstream with their own
// credential, and share no cached file.
func TestGoMirrors_AreIndependent(t *testing.T) {
	env := newGoMirrorEnv(t)
	for _, tc := range []struct {
		slug string
		up   *fakeGoUpstream
		auth string
	}{
		{"mirror-a", env.a, "Bearer secret-a"},
		{"mirror-b", env.b, "Bearer secret-b"},
	} {
		for _, p := range goMirrorURLs(tc.slug, "example.com/m") {
			if rec := env.get(p); rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status = %d, body = %q", p, rec.Code, rec.Body.String())
			}
		}
		rec := env.get("/go/" + tc.slug + "/example.com/m/@v/v1.0.0.zip")
		if rec.Body.String() != string(goFileBytes(tc.up.name, "example.com/m", "v1.0.0.zip")) {
			t.Fatalf("%s zip = %q, want its own upstream's bytes", tc.slug, rec.Body.String())
		}
		if got := tc.up.sawAuth(); len(got) == 0 {
			t.Fatalf("%s upstream saw no request", tc.slug)
		}
		for _, got := range tc.up.sawAuth() {
			if got != tc.auth {
				t.Fatalf("%s upstream saw Authorization %q, want %q", tc.slug, got, tc.auth)
			}
		}
	}
}

// A file cached for one mirror is not served by another, and neither is a
// remembered list.
func TestGoMirrors_CacheIsPerRegistry(t *testing.T) {
	env := newGoMirrorEnv(t)
	for _, p := range goMirrorURLs("mirror-a", "example.com/m") {
		env.get(p)
	}
	env.b.srv.Close()

	for _, p := range goMirrorURLs("mirror-b", "example.com/m") {
		if rec := env.get(p); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502 (not mirror-a's copy)", p, rec.Code)
		}
	}
}

// Files are stored under the registry's own prefix, so removing the registry
// removes its cache, and a second request is a cache hit.
func TestGoMirror_FilesAreStoredUnderTheRegistryPrefix(t *testing.T) {
	env := newGoMirrorEnv(t)
	for i := 0; i < 2; i++ {
		if rec := env.get("/go/mirror-a/example.com/m/@v/v1.0.0.zip"); rec.Code != http.StatusOK {
			t.Fatalf("zip %d: status = %d", i, rec.Code)
		}
	}
	if n := env.a.hits.Load(); n != 1 {
		t.Fatalf("upstream hits = %d, want 1 (second request is a cache hit)", n)
	}
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 1 || env.storage.Len() != 1 {
		t.Fatalf("objects under the registry prefix = %v, store holds %d, want exactly the one file", page.Objects, env.storage.Len())
	}
}

func TestGoMirror_RemovedMirrorIs404(t *testing.T) {
	env := newGoMirrorEnv(t)
	if rec := env.get("/go/mirror-a/example.com/m/@v/v1.0.0.zip"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	removed, err := env.store.Remove(context.Background(), "t1", env.regA.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(removed)

	before := env.a.hits.Load()
	paths := append(goMirrorURLs("mirror-a", "example.com/m"), "/go/mirror-a/sumdb/sum.golang.org/latest")
	for _, p := range paths {
		if rec := env.get(p); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", p, rec.Code)
		}
	}
	if env.a.hits.Load() != before {
		t.Fatal("a removed mirror still contacted its upstream")
	}
	if rec := env.get("/go/mirror-b/example.com/m/@v/list"); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// A mirror whose credential cannot be resolved fails closed: no anonymous
// request reaches its upstream, on any route.
func TestGoMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	env := newGoMirrorEnv(t)
	// The credential belongs to another tenant, as if the row pointed at it.
	env.creds.creds = map[string]upstreamcred.Resolved{}
	env.creds.put("t2", "cred-a", "bearer", "secret-a")

	for _, p := range goMirrorURLs("mirror-a", "example.com/m") {
		if rec := env.get(p); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", p, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("%d requests reached the upstream without its credential", env.a.hits.Load())
	}
}

// A mirror with no credential fetches anonymously: no Authorization header
// reaches the upstream, not even the client's own token.
func TestGoMirror_NoCredentialIsAnonymous(t *testing.T) {
	env := newGoMirrorEnv(t)
	anon := newFakeGoUpstream(t, "anon")
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.Go, Kind: registries.KindMirror, Slug: "anon", DisplayName: "anon", UpstreamURL: anon.srv.URL}); err != nil {
		t.Fatal(err)
	}
	for _, p := range goMirrorURLs("anon", "example.com/m") {
		if rec := env.get(p); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body = %s", p, rec.Code, rec.Body.String())
		}
	}
	if len(anon.sawAuth()) == 0 {
		t.Fatal("no request reached the upstream")
	}
	for _, got := range anon.sawAuth() {
		if got != "" {
			t.Fatalf("anonymous mirror sent Authorization %q", got)
		}
	}
}

// The credential goes to the upstream only: a file the upstream redirects to
// another host is fetched without it.
func TestGoMirror_CredentialIsNotSentToASecondHost(t *testing.T) {
	var cdnAuth atomic.Value
	cdnAuth.Store("unset")
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnAuth.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte("zip-from-cdn"))
	}))
	defer cdn.Close()
	cdnURL, err := url.Parse(cdn.URL)
	if err != nil {
		t.Fatal(err)
	}
	// Same machine, different host name.
	cdnTarget := "http://localhost:" + cdnURL.Port() + "/file.zip"

	env := newGoMirrorEnv(t)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cdnTarget, http.StatusFound)
	}))
	defer redirecting.Close()
	env.store.mu.Lock()
	for id, r := range env.store.rows {
		if r.Slug == "mirror-a" {
			r.UpstreamURL = redirecting.URL
			env.store.rows[id] = r
		}
	}
	env.store.mu.Unlock()
	env.resolver.Invalidate(env.regA)

	rec := env.get("/go/mirror-a/example.com/m/@v/v1.0.0.zip")
	if rec.Code != http.StatusOK || rec.Body.String() != "zip-from-cdn" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if got := cdnAuth.Load(); got != "" {
		t.Fatalf("the second host saw Authorization %q", got)
	}
}

// An upstream 404 or 410 is relayed as itself on every route, so a GOPROXY
// list moves on; any other failure (including a refused credential) is a 502
// that does not tell the client its own token is bad.
func TestGoMirror_UpstreamStatusMapping(t *testing.T) {
	env := newGoMirrorEnv(t)
	for _, tc := range []struct {
		module string
		want   int
	}{
		{"missing.example/m", http.StatusNotFound},
		{"gone.example/m", http.StatusGone},
	} {
		for _, p := range goMirrorURLs("mirror-a", tc.module) {
			rec := env.get(p)
			if rec.Code != tc.want {
				t.Fatalf("GET %s: status = %d, want %d", p, rec.Code, tc.want)
			}
			if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
				t.Fatalf("GET %s: Content-Type = %q, want plain text", p, rec.Header().Get("Content-Type"))
			}
		}
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		env.b.status.Store(int32(status))
		for _, p := range goMirrorURLs("mirror-b", "other.example/m") {
			if rec := env.get(p); rec.Code != http.StatusBadGateway {
				t.Fatalf("upstream %d, GET %s: status = %d, want 502", status, p, rec.Code)
			}
		}
	}
}

// With the upstream down, a list or latest document served before is served
// again stale; one never fetched is a 502, and a 404 is never stale.
func TestGoMirror_ListAndLatestAreServedStale(t *testing.T) {
	env := newGoMirrorEnv(t)
	for _, suffix := range []string{"/@latest", "/@v/list"} {
		if rec := env.get("/go/mirror-a/example.com/m" + suffix); rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", suffix, rec.Code)
		}
	}
	env.a.srv.Close()
	for _, suffix := range []string{"/@latest", "/@v/list"} {
		rec := env.get("/go/mirror-a/example.com/m" + suffix)
		if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
			t.Fatalf("%s: status = %d, stale = %q, want a stale 200", suffix, rec.Code, rec.Header().Get("X-Kurra-Stale"))
		}
	}
	if rec := env.get("/go/mirror-a/other.example/m/@v/list"); rec.Code != http.StatusBadGateway {
		t.Fatalf("never fetched: status = %d, want 502", rec.Code)
	}
}

// A mirror with no upstream configured is a 502, not a request to anywhere.
func TestGoMirror_NoUpstreamIs502(t *testing.T) {
	env := newGoMirrorEnv(t)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.Go, Kind: registries.KindMirror, Slug: "empty", DisplayName: "empty"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range goMirrorURLs("empty", "example.com/m") {
		if rec := env.get(p); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", p, rec.Code)
		}
	}
}

// A "/" in a version would let one module's cache key be read as another's,
// so it is refused before any cache or upstream access.
func TestGoMirror_VersionCannotCarryAPath(t *testing.T) {
	env := newGoMirrorEnv(t)
	for _, p := range []string{
		"/go/mirror-a/example.com/@v/m/v1.0.0.info",
		"/go/mirror-a/example.com/@v/m/v1.0.0.zip",
	} {
		if rec := env.get(p); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", p, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("%d requests reached the upstream", env.a.hits.Load())
	}
}

func goDenyEnv(t *testing.T, denied ...string) (*goMirrorEnv, *fakeMirrorDenier) {
	t.Helper()
	env := newGoMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied(denied...)
	env.deps.MirrorDenier = den
	return env, den
}

// A denied module path is a 403 with a plain-text reason on every route, not
// a 404 (which would let a GOPROXY list fall through to the next entry), and
// without any request to the upstream.
func TestGoMirrorDeny_RefusesEveryRoute(t *testing.T) {
	env, den := goDenyEnv(t, "github.com/Acme/Priv")

	// The lookup is made for the module path the client escaped.
	paths := goMirrorURLs("mirror-a", "github.com/!acme/!priv")
	paths = append(paths, "/go/mirror-a/sumdb/sum.golang.org/lookup/github.com/!acme/!priv@v1.0.0")
	for _, p := range paths {
		rec := env.get(p)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403 (body: %s)", p, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Fatalf("GET %s: Content-Type = %q, want plain text", p, ct)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "reserved by a hosted registry") {
			t.Fatalf("GET %s: body %q does not say the module is reserved", p, body)
		}
		if strings.Contains(body, "t1") || strings.Contains(body, "mirror-a") {
			t.Fatalf("GET %s: body %q names a tenant or registry", p, body)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("a denied module reached the upstream %d times", env.a.hits.Load())
	}
	if len(den.calls) != len(paths) {
		t.Fatalf("deny lookups = %d, want one per request", len(den.calls))
	}
	for _, c := range den.calls {
		if c.tenantID != "t1" || c.ecosystem != registries.Go || c.name != "github.com/Acme/Priv" || c.addressing != registries.AddressingPath {
			t.Fatalf("deny lookup = %+v", c)
		}
	}
}

// A file cached before its path was reserved is not served afterwards, and is
// served again once the denial is lifted. A remembered list is blocked the
// same way.
func TestGoMirrorDeny_BlocksCachedContent(t *testing.T) {
	env, den := goDenyEnv(t)
	paths := goMirrorURLs("mirror-a", "example.com/m")
	for _, p := range paths {
		if rec := env.get(p); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", p, rec.Code)
		}
	}
	env.a.srv.Close()

	den.setDenied("example.com/m")
	for _, p := range paths {
		if rec := env.get(p); rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s while denied: status = %d, want 403", p, rec.Code)
		}
	}
	den.setDenied()
	if rec := env.get("/go/mirror-a/example.com/m/@v/v1.0.0.zip"); rec.Code != http.StatusOK {
		t.Fatalf("zip after release: status = %d, want 200", rec.Code)
	}
	if rec := env.get("/go/mirror-a/example.com/m/@v/list"); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("list after release: status = %d, want the stale copy", rec.Code)
	}
}

// With the upstream down, a path that is not denied is still served stale
// while a denied one is refused.
func TestGoMirrorDeny_StaleListStillServedForOtherModules(t *testing.T) {
	env, _ := goDenyEnv(t, "other.example/m")
	if rec := env.get("/go/mirror-a/example.com/m/@v/list"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.srv.Close()

	if rec := env.get("/go/mirror-a/example.com/m/@v/list"); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("example.com/m: status = %d, want a stale 200", rec.Code)
	}
	if rec := env.get("/go/mirror-a/other.example/m/@v/list"); rec.Code != http.StatusForbidden {
		t.Fatalf("other.example/m: status = %d, want 403", rec.Code)
	}
}

// A failed lookup refuses (502) instead of serving a path that might be
// hosted here.
func TestGoMirrorDeny_LookupFailureIs502(t *testing.T) {
	env, den := goDenyEnv(t)
	den.err = errors.New("db down")
	paths := append(goMirrorURLs("mirror-a", "example.com/m"), "/go/mirror-a/sumdb/sum.golang.org/lookup/example.com/m@v1.0.0")
	for _, p := range paths {
		if rec := env.get(p); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", p, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("%d requests reached the upstream after a failed lookup", env.a.hits.Load())
	}
}

// golang.org/toolchain is never checked against the deny list: the go
// command downloads its toolchains through the proxy.
func TestGoMirrorDeny_ToolchainIsExempt(t *testing.T) {
	env, den := goDenyEnv(t, "golang.org/toolchain", "golang.org/toolchain/x")
	for _, module := range []string{"golang.org/toolchain", "golang.org/toolchain/x"} {
		for _, p := range goMirrorURLs("mirror-a", module) {
			if rec := env.get(p); rec.Code != http.StatusOK {
				t.Fatalf("GET %s: status = %d, want 200", p, rec.Code)
			}
		}
	}
	if len(den.calls) != 0 {
		t.Fatalf("deny lookups for the toolchain: %+v", den.calls)
	}
}

// The module in the path is the only name a file belongs to, so another
// module's path cannot be used to read a denied module's file.
func TestGoMirrorDeny_VersionCannotBeUsedToReachAnotherModule(t *testing.T) {
	env, _ := goDenyEnv(t, "acme.example/priv")
	if rec := env.get("/go/mirror-a/acme.example/priv/@v/v1.0.0.zip"); rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	env.deps.MirrorDenier.(*fakeMirrorDenier).setDenied()
	if rec := env.get("/go/mirror-a/acme.example/priv/@v/v1.0.0.zip"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.deps.MirrorDenier.(*fakeMirrorDenier).setDenied("acme.example/priv")
	// "acme.example" with the version "priv/v1.0.0" is the same cache key as
	// the module above; it is refused before the cache is consulted.
	if rec := env.get("/go/mirror-a/acme.example/@v/priv/v1.0.0.info"); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// fakeSumDB is a checksum database. It records the credentials it sees.
func fakeSumDB(t *testing.T) (srv *httptest.Server, auths *[]string, down *atomic.Bool) {
	t.Helper()
	var mu sync.Mutex
	auths = &[]string{}
	down = &atomic.Bool{}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*auths = append(*auths, r.Header.Get("Authorization"))
		mu.Unlock()
		if down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch {
		case r.URL.Path == "/latest":
			_, _ = w.Write([]byte("go.sum database tree\n1\nhash\n"))
		case strings.HasPrefix(r.URL.Path, "/lookup/"):
			_, _ = w.Write([]byte("lookup " + strings.TrimPrefix(r.URL.Path, "/lookup/")))
		case strings.HasPrefix(r.URL.Path, "/tile/"):
			_, _ = w.Write([]byte{0, 1, 2, 3})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	goSumDBBaseURL = func(string) string { return srv.URL }
	t.Cleanup(func() { goSumDBBaseURL = nil })
	return srv, auths, down
}

// A mirror proxies the public checksum databases, never with a credential,
// and says it supports them.
func TestGoMirror_ProxiesTheChecksumDatabase(t *testing.T) {
	env := newGoMirrorEnv(t)
	_, auths, _ := fakeSumDB(t)

	for _, host := range []string{"sum.golang.org", "sum.golang.google.cn"} {
		if rec := env.get("/go/mirror-a/sumdb/" + host + "/supported"); rec.Code != http.StatusOK {
			t.Fatalf("%s supported: status = %d", host, rec.Code)
		}
	}
	for path, want := range map[string]string{
		"latest":                           "go.sum database tree\n1\nhash\n",
		"lookup/example.com/m@v1.0.0":      "lookup example.com/m@v1.0.0",
		"lookup/github.com/!acme/x@v1.0.0": "lookup github.com/!acme/x@v1.0.0",
		"tile/8/0/x001/234":                "\x00\x01\x02\x03",
		"tile/8/1/000.p/2":                 "\x00\x01\x02\x03",
		"tile/8/data/x002/x001/000":        "\x00\x01\x02\x03",
	} {
		rec := env.get("/go/mirror-a/sumdb/sum.golang.org/" + path)
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("%s: status = %d, body = %q", path, rec.Code, rec.Body.String())
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("a checksum database request reached the mirror's upstream")
	}
	if len(*auths) == 0 {
		t.Fatal("no request reached the checksum database")
	}
	for _, got := range *auths {
		if got != "" {
			t.Fatalf("the checksum database saw Authorization %q", got)
		}
	}
}

// Only the known databases and the protocol's own requests are proxied.
func TestGoMirror_ChecksumDatabaseRefusesOtherRequests(t *testing.T) {
	env := newGoMirrorEnv(t)
	_, auths, _ := fakeSumDB(t)
	for _, p := range []string{
		"/go/mirror-a/sumdb/evil.example/latest",
		"/go/mirror-a/sumdb/sum.golang.org",
		"/go/mirror-a/sumdb/sum.golang.org/",
		"/go/mirror-a/sumdb/sum.golang.org/other",
		"/go/mirror-a/sumdb/sum.golang.org/lookup/example.com/m",
		"/go/mirror-a/sumdb/sum.golang.org/lookup/example.com/m@master",
		"/go/mirror-a/sumdb/sum.golang.org/lookup/example.com/m@v1.0.0/x",
		"/go/mirror-a/sumdb/sum.golang.org/lookup/example.com//m@v1.0.0",
		"/go/mirror-a/sumdb/sum.golang.org/tile/8/0/1",
		"/go/mirror-a/sumdb/sum.golang.org/tile/8/0/x001/234/../../x",
		"/go/mirror-a/sumdb/sum.golang.org/latest/x",
	} {
		if rec := env.get(p); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", p, rec.Code)
		}
	}
	if len(*auths) != 0 {
		t.Fatalf("%d refused requests reached the checksum database", len(*auths))
	}
}

// A hosted registry has no checksum database: it says so with a 404, so the
// client asks the next proxy or the database itself.
func TestGoHostedRegistry_ChecksumDatabaseIs404(t *testing.T) {
	env := newGoMirrorEnv(t)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.Go, Kind: registries.KindHosted, Slug: "corp", DisplayName: "corp"}); err != nil {
		t.Fatal(err)
	}
	env.deps.GoModuleHosted = goHostedStub{}
	for _, p := range []string{"supported", "latest", "lookup/example.com/m@v1.0.0"} {
		if rec := env.get("/go/corp/sumdb/sum.golang.org/" + p); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", p, rec.Code)
		}
	}
}

// With the database down, a response served before is served again stale.
func TestGoMirror_ChecksumDatabaseIsServedStale(t *testing.T) {
	env := newGoMirrorEnv(t)
	_, _, down := fakeSumDB(t)
	if rec := env.get("/go/mirror-a/sumdb/sum.golang.org/latest"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	down.Store(true)
	rec := env.get("/go/mirror-a/sumdb/sum.golang.org/latest")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("status = %d, want a stale 200", rec.Code)
	}
	if rec := env.get("/go/mirror-a/sumdb/sum.golang.org/lookup/example.com/m@v1.0.0"); rec.Code != http.StatusBadGateway {
		t.Fatalf("never fetched: status = %d, want 502", rec.Code)
	}
}

// A lookup of a denied module path is refused, except golang.org/toolchain,
// which the go command always asks the database about.
func TestGoMirrorDeny_ChecksumLookups(t *testing.T) {
	env, den := goDenyEnv(t, "acme.example/priv", "golang.org/toolchain")
	fakeSumDB(t)
	if rec := env.get("/go/mirror-a/sumdb/sum.golang.org/lookup/acme.example/priv@v1.0.0"); rec.Code != http.StatusForbidden {
		t.Fatalf("denied lookup: status = %d, want 403", rec.Code)
	}
	if rec := env.get("/go/mirror-a/sumdb/sum.golang.org/lookup/golang.org/toolchain@v0.0.1-go1.23.0.linux-amd64"); rec.Code != http.StatusOK {
		t.Fatalf("toolchain lookup: status = %d, want 200", rec.Code)
	}
	if rec := env.get("/go/mirror-a/sumdb/sum.golang.org/latest"); rec.Code != http.StatusOK {
		t.Fatalf("latest: status = %d, want 200", rec.Code)
	}
	for _, c := range den.calls {
		if c.name == "golang.org/toolchain" {
			t.Fatal("the toolchain was checked against the deny list")
		}
	}
}

// Modules of other tenants' mirrors are not reachable: the registry row, the
// credential and the cache are all tenant-scoped.
func TestGoMirror_OtherTenantsRegistryIs404(t *testing.T) {
	env := newGoMirrorEnv(t)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t2", Ecosystem: registries.Go, Kind: registries.KindMirror, Slug: "theirs", DisplayName: "theirs", UpstreamURL: env.a.srv.URL}); err != nil {
		t.Fatal(err)
	}
	before := env.a.hits.Load()
	if rec := env.get("/go/theirs/example.com/m/@v/list"); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if env.a.hits.Load() != before {
		t.Fatal("another tenant's mirror was fetched through")
	}
}
