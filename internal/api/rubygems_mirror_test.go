package api

import (
	"context"
	"crypto/md5" //nolint:gosec // the compact index's ETag is the quoted MD5 of the body
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	rubygemsreg "github.com/kurra-dev/kurra/internal/registry/rubygems"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// fakeRubyGemsUpstream is a compact-index source with the gems "foo" 1.0.0,
// "bar" 1.0.0 and "my-gem" 2.0.0. It tags gem bytes with its name, answers
// conditional requests on `versions`, and records what it saw.
type fakeRubyGemsUpstream struct {
	name string
	srv  *httptest.Server

	mu    sync.Mutex
	auths []string
	hits  atomic.Int32
	// yankedFoo makes the versions document list foo's 1.0.0 as yanked (and
	// drops it from foo's info).
	yankedFoo atomic.Bool
}

func rubygemsGemBytes(upstream, file string) []byte {
	return []byte("gem-from-" + upstream + ":" + file)
}

func rubygemsGemSum(upstream, file string) string {
	sum := sha256.Sum256(rubygemsGemBytes(upstream, file))
	return hex.EncodeToString(sum[:])
}

func (u *fakeRubyGemsUpstream) versionsBody() string {
	foo := "1.0.0"
	if u.yankedFoo.Load() {
		foo = "-1.0.0"
	}
	return "created_at: 2024-01-01T00:00:00Z\n---\nbar 1.0.0 aaaa\nfoo " + foo + " bbbb\nmy-gem 2.0.0 cccc\n"
}

func newFakeRubyGemsUpstream(t *testing.T, name string) *fakeRubyGemsUpstream {
	t.Helper()
	u := &fakeRubyGemsUpstream{name: name}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		u.mu.Lock()
		u.auths = append(u.auths, r.Header.Get("Authorization"))
		u.mu.Unlock()
		switch p := r.URL.Path; {
		case p == "/versions":
			body := u.versionsBody()
			sum := md5.Sum([]byte(body)) //nolint:gosec // see the import
			etag := `"` + hex.EncodeToString(sum[:]) + `"`
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			_, _ = w.Write([]byte(body))
		case p == "/names":
			_, _ = w.Write([]byte("---\nbar\nfoo\nmy-gem\n"))
		case strings.HasPrefix(p, "/info/"):
			gem := strings.TrimPrefix(p, "/info/")
			version := map[string]string{"foo": "1.0.0", "bar": "1.0.0", "my-gem": "2.0.0"}[gem]
			if version == "" || (gem == "foo" && u.yankedFoo.Load()) {
				http.NotFound(w, r)
				return
			}
			_, _ = fmt.Fprintf(w, "---\n%s |checksum:%s,ruby:>= 2.0\n", version, rubygemsGemSum(u.name, gem+"-"+version+".gem"))
		case strings.HasPrefix(p, "/gems/"):
			file := strings.TrimPrefix(p, "/gems/")
			switch file {
			case "foo-1.0.0.gem", "bar-1.0.0.gem", "my-gem-2.0.0.gem":
				_, _ = w.Write(rubygemsGemBytes(u.name, file))
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *fakeRubyGemsUpstream) sawAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.auths...)
}

// rubygemsMirrorEnv is tenant t1 with two RubyGems mirrors of different
// upstreams and credentials.
type rubygemsMirrorEnv struct {
	deps     Deps
	store    *fakeRegistryStore
	storage  *memstore.Store
	resolver *registries.Resolver
	creds    *fakeUpstreamCreds
	a, b     *fakeRubyGemsUpstream
	regA     registries.Registry
	regB     registries.Registry
}

func newRubyGemsMirrorEnv(t *testing.T) *rubygemsMirrorEnv {
	t.Helper()
	env := &rubygemsMirrorEnv{
		store:   newFakeRegistryStore(),
		storage: memstore.New(),
		creds:   &fakeUpstreamCreds{},
		a:       newFakeRubyGemsUpstream(t, "a"),
		b:       newFakeRubyGemsUpstream(t, "b"),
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
	env.regA = create(registries.Registry{TenantID: "t1", Ecosystem: registries.RubyGems, Kind: registries.KindMirror, Slug: "mirror-a", DisplayName: "a", UpstreamURL: env.a.srv.URL + "/", UpstreamCredentialID: "cred-a"})
	env.regB = create(registries.Registry{TenantID: "t1", Ecosystem: registries.RubyGems, Kind: registries.KindMirror, Slug: "mirror-b", DisplayName: "b", UpstreamURL: env.b.srv.URL, UpstreamCredentialID: "cred-b"})
	env.resolver = registries.NewResolver(env.store, registries.WithResolverTTL(time.Hour))

	reg := registry.NewManager()
	reg.Register(rubygemsreg.New())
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
	}
	return env
}

func (e *rubygemsMirrorEnv) do(method, path string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "kurra_test")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	return rec
}

func (e *rubygemsMirrorEnv) get(path string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, path)
}

func quotedMD5(s string) string {
	sum := md5.Sum([]byte(s)) //nolint:gosec // see the import
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// Two mirrors of one tenant fetch from their own upstream with their own
// credential, and share no cached document or gem.
func TestRubyGemsMirrors_AreIndependent(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	for _, tc := range []struct {
		slug string
		up   *fakeRubyGemsUpstream
		auth string
	}{
		{"mirror-a", env.a, "secret-a"},
		{"mirror-b", env.b, "secret-b"},
	} {
		if rec := env.get("/rubygems/" + tc.slug + "/versions"); rec.Code != http.StatusOK || rec.Body.String() != tc.up.versionsBody() {
			t.Fatalf("%s versions: status = %d, body = %q", tc.slug, rec.Code, rec.Body.String())
		}
		if rec := env.get("/rubygems/" + tc.slug + "/info/foo"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), rubygemsGemSum(tc.up.name, "foo-1.0.0.gem")) {
			t.Fatalf("%s info: status = %d, body = %q", tc.slug, rec.Code, rec.Body.String())
		}
		if rec := env.get("/rubygems/" + tc.slug + "/gems/foo-1.0.0.gem"); rec.Code != http.StatusOK || rec.Body.String() != string(rubygemsGemBytes(tc.up.name, "foo-1.0.0.gem")) {
			t.Fatalf("%s gem: status = %d, body = %q", tc.slug, rec.Code, rec.Body.String())
		}
		for _, got := range tc.up.sawAuth() {
			if got != tc.auth {
				t.Fatalf("%s upstream saw Authorization %q, want %q", tc.slug, got, tc.auth)
			}
		}
	}
}

// An index document is cached per registry: after mirror-a fetched foo's info,
// mirror-b with its upstream down has nothing to serve for it.
func TestRubyGemsMirrors_IndexCacheIsPerRegistry(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	env.get("/rubygems/mirror-a/info/foo")
	env.b.srv.Close()

	if rec := env.get("/rubygems/mirror-b/info/foo"); rec.Code != http.StatusBadGateway {
		t.Fatalf("mirror-b: status = %d, want 502 (not mirror-a's copy)", rec.Code)
	}
}

// Gems are stored under the registry's own prefix, so removing the registry
// removes its cache, and a second request is a cache hit.
func TestRubyGemsMirror_GemsAreStoredUnderTheRegistryPrefix(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	for i := 0; i < 2; i++ {
		if rec := env.get("/rubygems/mirror-a/gems/foo-1.0.0.gem"); rec.Code != http.StatusOK {
			t.Fatalf("gem %d: status = %d", i, rec.Code)
		}
	}
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 1 || env.storage.Len() != 1 {
		t.Fatalf("objects under the registry prefix = %v, store holds %d, want exactly the one gem", page.Objects, env.storage.Len())
	}
}

func TestRubyGemsMirror_RemovedMirrorIs404(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	if rec := env.get("/rubygems/mirror-a/gems/foo-1.0.0.gem"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	removed, err := env.store.Remove(context.Background(), "t1", env.regA.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(removed)

	before := env.a.hits.Load()
	for _, path := range []string{"/rubygems/mirror-a/versions", "/rubygems/mirror-a/names", "/rubygems/mirror-a/info/foo", "/rubygems/mirror-a/gems/foo-1.0.0.gem"} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.hits.Load() != before {
		t.Fatal("a removed mirror still contacted its upstream")
	}
	if rec := env.get("/rubygems/mirror-b/versions"); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// A mirror whose credential cannot be resolved fails closed: no anonymous
// request reaches its upstream, on any route.
func TestRubyGemsMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	// The credential belongs to another tenant, as if the row pointed at it.
	env.creds.creds = map[string]upstreamcred.Resolved{}
	env.creds.put("t2", "cred-a", "raw", "secret-a")

	for _, path := range []string{
		"/rubygems/mirror-a/versions",
		"/rubygems/mirror-a/names",
		"/rubygems/mirror-a/info/foo",
		"/rubygems/mirror-a/gems/foo-1.0.0.gem",
	} {
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("%d requests reached the upstream without its credential", env.a.hits.Load())
	}
}

// A cached gem is not served when the mirror's credential can no longer be
// resolved: the yank check cannot be made, so the request fails closed.
func TestRubyGemsMirror_CachedGemWithUnresolvableCredentialFailsClosed(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	if rec := env.get("/rubygems/mirror-a/gems/foo-1.0.0.gem"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.creds.creds = map[string]upstreamcred.Resolved{}
	before := env.a.hits.Load()
	if rec := env.get("/rubygems/mirror-a/gems/foo-1.0.0.gem"); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if env.a.hits.Load() != before {
		t.Fatal("a request reached the upstream without its credential")
	}
}

// A mirror with no credential fetches anonymously: no Authorization header
// reaches the upstream, not even the client's own token.
func TestRubyGemsMirror_NoCredentialIsAnonymous(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	anon := newFakeRubyGemsUpstream(t, "anon")
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.RubyGems, Kind: registries.KindMirror, Slug: "anon", DisplayName: "anon", UpstreamURL: anon.srv.URL}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/rubygems/anon/versions", "/rubygems/anon/names", "/rubygems/anon/info/foo", "/rubygems/anon/gems/foo-1.0.0.gem"} {
		if rec := env.get(path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
	}
	for _, got := range anon.sawAuth() {
		if got != "" {
			t.Fatalf("anonymous mirror sent Authorization %q", got)
		}
	}
}

// The ETag of versions is the quoted MD5 of the body served, a matching
// If-None-Match is a 304, and a changed upstream document changes the ETag.
func TestRubyGemsMirror_VersionsETagIsTheBodyMD5(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	rec := env.get("/rubygems/mirror-a/versions")
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") != quotedMD5(rec.Body.String()) {
		t.Fatalf("status = %d, ETag = %q, want the md5 of the body", rec.Code, rec.Header().Get("ETag"))
	}
	if rec.Body.String() != env.a.versionsBody() {
		t.Fatalf("the document was not passed through: %q", rec.Body.String())
	}
	etag := rec.Header().Get("ETag")

	rec = env.do(http.MethodGet, "/rubygems/mirror-a/versions", "If-None-Match", etag)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 || rec.Header().Get("ETag") != etag {
		t.Fatalf("conditional: status = %d, body = %q, ETag = %q", rec.Code, rec.Body.String(), rec.Header().Get("ETag"))
	}

	env.a.yankedFoo.Store(true)
	rec = env.do(http.MethodGet, "/rubygems/mirror-a/versions", "If-None-Match", etag)
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") == etag || rec.Header().Get("ETag") != quotedMD5(rec.Body.String()) {
		t.Fatalf("after a change: status = %d, ETag = %q", rec.Code, rec.Header().Get("ETag"))
	}
}

// With the upstream down, documents served before are served again, marked
// stale.
func TestRubyGemsMirror_ServesStaleWhenUpstreamDown(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	for _, path := range []string{"/rubygems/mirror-a/versions", "/rubygems/mirror-a/info/foo"} {
		if rec := env.get(path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", path, rec.Code)
		}
	}
	env.a.srv.Close()
	for _, path := range []string{"/rubygems/mirror-a/versions", "/rubygems/mirror-a/info/foo"} {
		rec := env.get(path)
		if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
			t.Fatalf("GET %s: status = %d, X-Kurra-Stale = %q, want a stale 200", path, rec.Code, rec.Header().Get("X-Kurra-Stale"))
		}
	}
}

// Mirror writes stay refused without touching the upstream. A yank needs
// rubygems:delete, which a publisher lacks, so it is a 403 before the 405.
func TestRubyGemsMirror_WritesAreRefused(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodPost, "/rubygems/mirror-a/api/v1/gems", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/rubygems/mirror-a/api/v1/gems/yank", http.StatusForbidden},
		{http.MethodPost, "/rubygems/mirror-a/api/v1/gems/foo/owners", http.StatusMethodNotAllowed},
		{http.MethodPost, "/rubygems/mirror-a/api/v1/api_key", http.StatusMethodNotAllowed},
	} {
		if rec := env.do(tc.method, tc.path); rec.Code != tc.want {
			t.Errorf("%s %s: status = %d, want %d", tc.method, tc.path, rec.Code, tc.want)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("%d requests reached the upstream", env.a.hits.Load())
	}
}

// Names and file names become upstream URLs and storage keys, so anything that
// is not a gem name or a .gem file name is refused before any fetch.
func TestRubyGemsMirror_RefusesMalformedNames(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	for _, path := range []string{
		"/rubygems/mirror-a/info/fo%3Fo",
		"/rubygems/mirror-a/info/..%2Fversions",
		"/rubygems/mirror-a/info/-foo",
		"/rubygems/mirror-a/gems/foo%3Fx-1.0.0.gem",
		"/rubygems/mirror-a/gems/foo-1.0.0.gem%3Fx=1",
		"/rubygems/mirror-a/gems/..%2Ffoo-1.0.0.gem",
		"/rubygems/mirror-a/gems/foo..1-1.0.0.gem",
		"/rubygems/mirror-a/gems/foo-1.0.0.tgz",
		"/rubygems/mirror-a/gems/nodigits.gem",
	} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("%d requests reached the upstream", env.a.hits.Load())
	}
}

// A gem the upstream does not have is a 404.
func TestRubyGemsMirror_UnknownGemIs404(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	for _, path := range []string{"/rubygems/mirror-a/info/nosuch", "/rubygems/mirror-a/gems/nosuch-1.0.0.gem"} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
}

// A gem refused by name costs the upstream nothing: its checksum is not
// looked up first.
func TestRubyGemsMirror_RefusedGemIsNotLookedUpUpstream(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	env.deps.Gateway.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"one edit from a popular package"}}}

	rec := env.get("/rubygems/mirror-a/gems/foo-1.0.0.gem")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if got := env.a.hits.Load(); got != 0 {
		t.Fatalf("the upstream was asked %d time(s) for a refused gem", got)
	}
}

// An upstream that refuses kurra's credential does not make the client think
// its own token is bad.
func TestRubyGemsMirror_UpstreamUnauthorizedIs502(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	deny := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(deny.Close)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.RubyGems, Kind: registries.KindMirror, Slug: "deny", DisplayName: "d", UpstreamURL: deny.URL}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/rubygems/deny/versions", "/rubygems/deny/names", "/rubygems/deny/info/foo"} {
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
}

// A cached gem the upstream has since yanked is a 404; other cached gems are
// still served, and so is a cached gem when the upstream cannot be asked.
func TestRubyGemsMirror_YankedCachedGemIs404(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	for _, f := range []string{"foo-1.0.0.gem", "bar-1.0.0.gem"} {
		if rec := env.get("/rubygems/mirror-a/gems/" + f); rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", f, rec.Code)
		}
	}
	if rec := env.get("/rubygems/mirror-a/gems/foo-1.0.0.gem"); rec.Code != http.StatusOK {
		t.Fatalf("before the yank: status = %d", rec.Code)
	}

	env.a.yankedFoo.Store(true)
	if rec := env.get("/rubygems/mirror-a/gems/foo-1.0.0.gem"); rec.Code != http.StatusNotFound {
		t.Fatalf("yanked: status = %d, want 404", rec.Code)
	}
	if rec := env.get("/rubygems/mirror-a/gems/bar-1.0.0.gem"); rec.Code != http.StatusOK {
		t.Fatalf("not yanked: status = %d, want 200", rec.Code)
	}

}

// When the upstream cannot be asked, a cached gem is served.
func TestRubyGemsMirror_CachedGemIsServedWhenTheUpstreamIsDown(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	if rec := env.get("/rubygems/mirror-a/gems/foo-1.0.0.gem"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.srv.Close()
	if rec := env.get("/rubygems/mirror-a/gems/foo-1.0.0.gem"); rec.Code != http.StatusOK {
		t.Fatalf("upstream unreachable: status = %d, want the cached gem", rec.Code)
	}
}

// With the versions memory on, the yank check does not ask the upstream for
// every cached download.
func TestRubyGemsMirror_YankCheckUsesTheVersionsMemory(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	env.deps.RubyGemsVersions = NewRubyGemsVersionsCache(time.Minute, 4)
	for _, f := range []string{"foo-1.0.0.gem", "bar-1.0.0.gem"} {
		env.get("/rubygems/mirror-a/gems/" + f)
	}
	env.get("/rubygems/mirror-a/gems/foo-1.0.0.gem") // loads the memory
	before := env.a.hits.Load()
	for i := 0; i < 3; i++ {
		if rec := env.get("/rubygems/mirror-a/gems/bar-1.0.0.gem"); rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
	}
	if env.a.hits.Load() != before {
		t.Fatalf("cached downloads made %d upstream requests, want none", env.a.hits.Load()-before)
	}

	// Serving versions refreshes the memory, so a yank is seen at once.
	env.a.yankedFoo.Store(true)
	env.get("/rubygems/mirror-a/versions")
	if rec := env.get("/rubygems/mirror-a/gems/foo-1.0.0.gem"); rec.Code != http.StatusNotFound {
		t.Fatalf("yanked: status = %d, want 404", rec.Code)
	}
}

func TestRubyGemsVersionsCache(t *testing.T) {
	c := NewRubyGemsVersionsCache(time.Hour, 2)
	c.put("a", []byte("1"))
	c.put("b", []byte("2"))
	c.put("c", []byte("3"))
	if len(c.entries) != 2 {
		t.Fatalf("%d entries, want the bound of 2", len(c.entries))
	}
	if _, ok := c.get("c"); !ok {
		t.Fatal("the newest entry was evicted")
	}
	expired := NewRubyGemsVersionsCache(time.Nanosecond, 2)
	expired.put("a", []byte("1"))
	time.Sleep(time.Millisecond)
	if _, ok := expired.get("a"); ok {
		t.Fatal("an expired entry was served")
	}
	var none *RubyGemsVersionsCache
	none.put("a", nil)
	if _, ok := none.get("a"); ok {
		t.Fatal("a nil cache returned an entry")
	}
}

func TestRubyGemsYankedIn(t *testing.T) {
	versions := []byte("created_at: x\n---\nfoo 1.0.0,-1.1.0,-1.2.0-java,2.0.0 aa\nfoo-bar -0.1.0 bb\n")
	for _, tc := range []struct {
		name, file string
		want       bool
	}{
		{"foo", "foo-1.0.0.gem", false},
		{"foo", "foo-1.1.0.gem", true},
		{"foo", "foo-1.2.0-java.gem", true},
		{"foo", "foo-2.0.0.gem", false},
		{"foo", "foo-3.0.0.gem", false},
		{"foo-bar", "foo-bar-0.1.0.gem", true},
		{"foo", "foo-bar-0.1.0.gem", false},
		{"nosuch", "nosuch-1.0.0.gem", false},
		{"foo", "other-1.1.0.gem", false},
	} {
		if got := rubygemsYankedIn(versions, tc.name, tc.file); got != tc.want {
			t.Errorf("rubygemsYankedIn(%q, %q) = %v, want %v", tc.name, tc.file, got, tc.want)
		}
	}
}

func TestRubyGemsNameCandidates(t *testing.T) {
	for _, tc := range []struct {
		base string
		want []string
		ok   bool
	}{
		{"foo-1.0.0", []string{"foo"}, true},
		{"my-gem-2.0.0-x86_64-linux", []string{"my-gem"}, true},
		{"a-1-2.0", []string{"a", "a-1"}, true},
		{"nodigits", nil, false},
		{"a-1-2-3-4-5-6-7-8-9-1", nil, false},
	} {
		got, ok := rubygemsNameCandidates(tc.base)
		if ok != tc.ok || (ok && strings.Join(got, ",") != strings.Join(tc.want, ",")) {
			t.Errorf("rubygemsNameCandidates(%q) = %v, %v; want %v, %v", tc.base, got, ok, tc.want, tc.ok)
		}
	}
}

func TestFilterCompactIndex(t *testing.T) {
	deny := func(name string) bool { return name == "foo" || name == "my-gem" }
	for _, tc := range []struct {
		name, in, want string
	}{
		{"versions", "created_at: x\n---\nbar 1.0.0 a\nfoo 1.0.0 b\nmy-gem 2.0.0 c\nzed 1 d\n", "created_at: x\n---\nbar 1.0.0 a\nzed 1 d\n"},
		{"names", "---\nbar\nfoo\nmy-gem\n", "---\nbar\n"},
		{"nothing denied", "---\nbar 1\nzed 2\n", "---\nbar 1\nzed 2\n"},
		{"no trailing newline", "---\nbar 1\nfoo 2", "---\nbar 1\n"},
		{"all denied", "---\nfoo 1\n", "---\n"},
	} {
		got, ok := filterCompactIndex([]byte(tc.in), deny)
		if !ok || string(got) != tc.want {
			t.Errorf("%s: got %q, %v; want %q", tc.name, got, ok, tc.want)
		}
	}
	// A header-only line that merely starts like a name is not filtered.
	if got, _ := filterCompactIndex([]byte("foo: x\n---\nbar 1\n"), deny); string(got) != "foo: x\n---\nbar 1\n" {
		t.Errorf("the header was filtered: %q", got)
	}
	if _, ok := filterCompactIndex([]byte("bar 1\nfoo 2\n"), deny); ok {
		t.Error("a document without the separator was accepted")
	}
}

// --- deny list ---

func rubygemsDenyEnv(t *testing.T, denied ...string) (*rubygemsMirrorEnv, *fakeMirrorDenier) {
	t.Helper()
	env := newRubyGemsMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied(denied...)
	env.deps.MirrorDenier = den
	return env, den
}

// A denied gem is a 403 with a plain-text reason on the info and download
// routes, without any request to the upstream.
func TestRubyGemsMirrorDeny_RefusesEveryGemRoute(t *testing.T) {
	env, den := rubygemsDenyEnv(t, "foo")
	for _, path := range []string{"/rubygems/mirror-a/info/foo", "/rubygems/mirror-a/gems/foo-1.0.0.gem"} {
		rec := env.get(path)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403 (body: %s)", path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Fatalf("GET %s: Content-Type = %q, want plain text", path, ct)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "reserved by a hosted registry") || strings.Contains(body, "t1") || strings.Contains(body, "mirror-a") {
			t.Fatalf("GET %s: body %q", path, body)
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("a denied gem reached the upstream %d times", env.a.hits.Load())
	}
	for _, c := range den.calls {
		if c.tenantID != "t1" || c.ecosystem != registries.RubyGems || c.name != "foo" || c.addressing != registries.AddressingPath {
			t.Fatalf("deny lookup = %+v", c)
		}
	}
}

// The name in a file name is checked under every gem name it can belong to, so
// a reserved name cannot be fetched through another name's path.
func TestRubyGemsMirrorDeny_BindsEveryNameAFileCanBelongTo(t *testing.T) {
	env, _ := rubygemsDenyEnv(t, "a")
	if rec := env.get("/rubygems/mirror-a/gems/a-1-2.0.gem"); rec.Code != http.StatusForbidden {
		t.Fatalf("a-1-2.0.gem with a denied: status = %d, want 403", rec.Code)
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("the denied name reached the upstream")
	}
}

// A gem cached before its name was reserved is not served afterwards, and is
// served again once the denial is lifted. A stale info document is blocked the
// same way.
func TestRubyGemsMirrorDeny_BlocksCachedContent(t *testing.T) {
	env, den := rubygemsDenyEnv(t)
	gem := "/rubygems/mirror-a/gems/foo-1.0.0.gem"
	info := "/rubygems/mirror-a/info/foo"
	for _, p := range []string{gem, info} {
		if rec := env.get(p); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", p, rec.Code)
		}
	}
	env.a.srv.Close()

	den.setDenied("foo")
	for _, p := range []string{gem, info} {
		if rec := env.get(p); rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s while denied: status = %d, want 403", p, rec.Code)
		}
	}
	den.setDenied()
	if rec := env.get(gem); rec.Code != http.StatusOK {
		t.Fatalf("gem after release: status = %d, want 200", rec.Code)
	}
	if rec := env.get(info); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("info after release: status = %d, want the stale copy", rec.Code)
	}
}

// With the upstream down, a name that is not denied is still served stale
// while a denied one is refused.
func TestRubyGemsMirrorDeny_StaleInfoStillServedForOtherNames(t *testing.T) {
	env, _ := rubygemsDenyEnv(t, "bar")
	if rec := env.get("/rubygems/mirror-a/info/foo"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.srv.Close()
	if rec := env.get("/rubygems/mirror-a/info/foo"); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("foo: status = %d, want a stale 200", rec.Code)
	}
	if rec := env.get("/rubygems/mirror-a/info/bar"); rec.Code != http.StatusForbidden {
		t.Fatalf("bar: status = %d, want 403", rec.Code)
	}
}

// A failed lookup refuses (502) instead of serving a name that might be
// hosted here, on every route.
func TestRubyGemsMirrorDeny_LookupFailureIs502(t *testing.T) {
	env, den := rubygemsDenyEnv(t)
	den.err = errors.New("db down")
	for _, path := range []string{
		"/rubygems/mirror-a/info/foo",
		"/rubygems/mirror-a/gems/foo-1.0.0.gem",
		"/rubygems/mirror-a/versions",
		"/rubygems/mirror-a/names",
	} {
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
}

// versions and names have the denied gems removed, with an ETag for the body
// actually served.
func TestRubyGemsMirrorDeny_FiltersVersionsAndNames(t *testing.T) {
	env, _ := rubygemsDenyEnv(t, "foo", "my-gem")
	rec := env.get("/rubygems/mirror-a/versions")
	if want := "created_at: 2024-01-01T00:00:00Z\n---\nbar 1.0.0 aaaa\n"; rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("versions: status = %d, body = %q, want %q", rec.Code, rec.Body.String(), want)
	}
	if rec.Header().Get("ETag") != quotedMD5(rec.Body.String()) {
		t.Fatalf("versions ETag = %q, want the md5 of the filtered body", rec.Header().Get("ETag"))
	}
	if rec = env.get("/rubygems/mirror-a/names"); rec.Code != http.StatusOK || rec.Body.String() != "---\nbar\n" {
		t.Fatalf("names: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	// A cached, stale copy is filtered with the current denial too.
	env.a.srv.Close()
	if rec = env.get("/rubygems/mirror-a/versions"); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "foo") {
		t.Fatalf("stale versions: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

// fakeRubyGemsDenyFilter is a denier that can decide a whole index at once, as
// reservations.Denier does.
type fakeRubyGemsDenyFilter struct {
	fakeMirrorDenier
	filterCalls atomic.Int32
}

func (f *fakeRubyGemsDenyFilter) MirrorDenyFilter(_ context.Context, _, _ string, _ registries.Addressing) (func(string) bool, error) {
	f.filterCalls.Add(1)
	if f.err != nil {
		return nil, f.err
	}
	return func(name string) bool { return f.denied[name] }, nil
}

// A denier that decides a whole index is asked once, not once per gem.
func TestRubyGemsMirrorDeny_UsesTheBulkFilter(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	den := &fakeRubyGemsDenyFilter{}
	den.setDenied("foo")
	env.deps.MirrorDenier = den

	rec := env.get("/rubygems/mirror-a/versions")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "foo") || !strings.Contains(rec.Body.String(), "bar") {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if den.filterCalls.Load() != 1 || len(den.calls) != 0 {
		t.Fatalf("%d bulk reads and %d per-name lookups, want 1 and 0", den.filterCalls.Load(), len(den.calls))
	}

	den.err = errors.New("db down")
	if rec := env.get("/rubygems/mirror-a/names"); rec.Code != http.StatusBadGateway {
		t.Fatalf("failed bulk read: status = %d, want 502", rec.Code)
	}
}

// A document with nothing denied is passed through untouched.
func TestRubyGemsMirrorDeny_NothingDeniedPassesThrough(t *testing.T) {
	env, _ := rubygemsDenyEnv(t)
	if rec := env.get("/rubygems/mirror-a/versions"); rec.Code != http.StatusOK || rec.Body.String() != env.a.versionsBody() {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}
