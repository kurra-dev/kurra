package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// fakeComposerUpstream is a Composer repository plus the separate host its
// dists live on (as with Packagist and GitHub). It serves psr/log (minified,
// two versions, and a dev document), tok/pkg (a dist with no reference) and
// same/origin (a dist on the repository's own host), tags dist bytes with its
// name and records what each host saw.
type fakeComposerUpstream struct {
	name string
	srv  *httptest.Server
	dist *httptest.Server

	mu        sync.Mutex
	auths     []string
	paths     []string
	distAuths []string
	hits      atomic.Int32
	distHits  atomic.Int32
	// status, when non-zero, answers every repository request with it.
	status atomic.Int32
	// distLimited makes the dist host answer like a rate-limited GitHub.
	distLimited atomic.Bool
}

func composerDistBytes(upstream, path string) string { return upstream + ":" + path }

func newFakeComposerUpstream(t *testing.T, name string) *fakeComposerUpstream {
	t.Helper()
	u := &fakeComposerUpstream{name: name}
	u.dist = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.distHits.Add(1)
		u.mu.Lock()
		u.distAuths = append(u.distAuths, r.Header.Get("Authorization"))
		u.mu.Unlock()
		if u.distLimited.Load() {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(2*time.Minute).Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(composerDistBytes(u.name, r.URL.Path)))
	}))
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
		switch {
		case r.URL.Path == "/packages.json":
			_, _ = w.Write([]byte(`{"metadata-url":"/p2/%package%.json","notify-batch":"/downloads/",` +
				`"mirrors":[{"dist-url":"https://mirror.example/%package%/%version%.%type%","preferred":true}],` +
				`"providers-url":"/p/%package%$%hash%.json",` +
				`"list":"` + u.srv.URL + `/packages/list.json","search":"` + u.srv.URL + `/search.json?q=%query%","providers-api":"` + u.srv.URL + `/providers/%package%.json",` +
				`"metadata-changes-url":"` + u.srv.URL + `/metadata/changes.json",` +
				`"security-advisories":{"metadata":true,"api-url":"` + u.srv.URL + `/api/security-advisories/"}}`))
		case r.URL.Path == "/p2/psr/log.json":
			_, _ = w.Write([]byte(`{"minified":"composer/2.0","packages":{"psr/log":[` +
				`{"name":"psr/log","version":"1.1.0","dist":{"type":"zip","url":"` + u.dist.URL + `/psr/log/1.1.0.zip","reference":"ref110","shasum":"","mirrors":[{"url":"https://mirror.example/x","preferred":true}]},"source":{"type":"git","url":"https://github.com/php-fig/log.git","reference":"ref110"}},` +
				`{"version":"1.0.0","dist":{"type":"zip","url":"` + u.dist.URL + `/psr/log/1.0.0.zip","reference":"ref100","shasum":""}}]}}`))
		case r.URL.Path == "/p2/psr/log~dev.json":
			_, _ = w.Write([]byte(`{"packages":{"psr/log":[{"name":"psr/log","version":"dev-main","dist":{"type":"zip","url":"` + u.dist.URL + `/psr/log/dev.zip","reference":"refdev"}}]}}`))
		case r.URL.Path == "/p2/mid/pkg.json":
			_, _ = w.Write([]byte(`{"minified":"composer/2.0","packages":{"mid/pkg":[` +
				`{"name":"mid/pkg","version":"3.0.0","description":"newest","license":["MIT"],"dist":{"type":"zip","url":"` + u.dist.URL + `/mid/3.zip","reference":"ref3"}},` +
				`{"version":"2.0.0","description":"middle","dist":{"type":"zip","url":"` + u.dist.URL + `/mid/2.zip","reference":"ref2"}},` +
				`{"version":"1.0.0","description":"__unset","dist":{"type":"zip","url":"` + u.dist.URL + `/mid/1.zip","reference":"ref1"}}]}}`))
		case r.URL.Path == "/p2/tok/pkg.json":
			_, _ = w.Write([]byte(`{"packages":{"tok/pkg":[{"name":"tok/pkg","version":"1.0.0","dist":{"type":"zip","url":"` + u.dist.URL + `/tok/pkg/1.0.0.zip?token=abc"}}]}}`))
		case r.URL.Path == "/p2/same/origin.json":
			_, _ = w.Write([]byte(`{"packages":{"same/origin":[{"name":"same/origin","version":"1.0.0","dist":{"type":"zip","url":"` + u.srv.URL + `/dl/same.zip","reference":"sameref"}}]}}`))
		case r.URL.Path == "/dl/same.zip":
			_, _ = w.Write([]byte(composerDistBytes(u.name, r.URL.Path)))
		case r.URL.Path == "/p2/big/num.json":
			_, _ = w.Write([]byte(`{"packages":{"big/num":[{"name":"big/num","version":"1.0.0","time":"2020-01-01","extra":{"id":12345678901234567890,"html":"<a>&</a>"},"dist":{"type":"zip","url":"` + u.dist.URL + `/big.zip","reference":"refbig"}}]}}`))
		case r.URL.Path == "/api/security-advisories/":
			_, _ = w.Write([]byte(`{"advisories":{}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.srv.Close)
	t.Cleanup(u.dist.Close)
	return u
}

func (u *fakeComposerUpstream) sawAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.auths...)
}

func (u *fakeComposerUpstream) sawDistAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.distAuths...)
}

// composerMirrorEnv is tenant t1 with two Composer mirrors of different
// upstreams and credentials.
type composerMirrorEnv struct {
	deps     Deps
	store    *fakeRegistryStore
	storage  *memstore.Store
	resolver *registries.Resolver
	creds    *fakeUpstreamCreds
	a, b     *fakeComposerUpstream
	regA     registries.Registry
	regB     registries.Registry
}

func newComposerMirrorEnv(t *testing.T) *composerMirrorEnv {
	t.Helper()
	env := &composerMirrorEnv{
		store:   newFakeRegistryStore(),
		storage: memstore.New(),
		creds:   &fakeUpstreamCreds{},
		a:       newFakeComposerUpstream(t, "a"),
		b:       newFakeComposerUpstream(t, "b"),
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
	env.regA = create(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Composer, Kind: registries.KindMirror, Slug: "mirror-a", DisplayName: "a", UpstreamURL: env.a.srv.URL + "/", UpstreamCredentialID: "cred-a"})
	env.regB = create(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Composer, Kind: registries.KindMirror, Slug: "mirror-b", DisplayName: "b", UpstreamURL: env.b.srv.URL, UpstreamCredentialID: "cred-b"})
	env.resolver = registries.NewResolver(env.store, registries.WithResolverTTL(time.Hour))

	gw := cache.New(storagetest.Shared{Store: env.storage})
	gw.UpstreamCredentials = env.creds
	env.deps = Deps{
		Gateway: gw,
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RegistryResolver:     env.resolver,
		BaseURL:              composerPublicBase,
	}
	return env
}

func (e *composerMirrorEnv) do(method, path string, body *strings.Reader) *httptest.ResponseRecorder {
	if body == nil {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, body)
	req.SetBasicAuth("token", "kurra_test")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	return rec
}

func (e *composerMirrorEnv) get(path string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, path, nil)
}

// composerDistURLs lists the dist urls of a package in a rewritten p2 body.
func composerDistURLs(t *testing.T, body []byte, name string) []string {
	t.Helper()
	var doc struct {
		Packages map[string][]struct {
			Dist *struct {
				URL string `json:"url"`
			} `json:"dist"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("p2 body is not JSON: %v\n%s", err, body)
	}
	var out []string
	for _, v := range doc.Packages[name] {
		if v.Dist != nil {
			out = append(out, v.Dist.URL)
		}
	}
	return out
}

// pathOnly turns a rewritten absolute url into the request path.
func pathOnly(t *testing.T, raw string) string {
	t.Helper()
	if !strings.HasPrefix(raw, composerPublicBase) {
		t.Fatalf("url %q is not on kurra's base %q", raw, composerPublicBase)
	}
	return strings.TrimPrefix(raw, composerPublicBase)
}

// Two mirrors of one tenant fetch metadata and dists from their own upstream
// with their own credential.
func TestComposerMirrors_AreIndependent(t *testing.T) {
	env := newComposerMirrorEnv(t)
	for _, tc := range []struct {
		slug string
		up   *fakeComposerUpstream
		auth string
	}{
		{"mirror-a", env.a, "Bearer secret-a"},
		{"mirror-b", env.b, "Bearer secret-b"},
	} {
		if rec := env.get("/composer/" + tc.slug + "/packages.json"); rec.Code != http.StatusOK {
			t.Fatalf("%s packages.json: status = %d", tc.slug, rec.Code)
		}
		rec := env.get("/composer/" + tc.slug + "/p2/psr/log.json")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s p2: status = %d, body = %s", tc.slug, rec.Code, rec.Body.String())
		}
		urls := composerDistURLs(t, rec.Body.Bytes(), "psr/log")
		if len(urls) != 2 {
			t.Fatalf("%s: dist urls = %v", tc.slug, urls)
		}
		zip := env.get(pathOnly(t, urls[0]))
		if zip.Code != http.StatusOK {
			t.Fatalf("%s dist: status = %d, body = %s", tc.slug, zip.Code, zip.Body.String())
		}
		if want := composerDistBytes(tc.up.name, "/psr/log/1.1.0.zip"); zip.Body.String() != want {
			t.Fatalf("%s dist = %q, want its own upstream's bytes %q", tc.slug, zip.Body.String(), want)
		}
		if len(tc.up.sawAuth()) == 0 {
			t.Fatalf("%s upstream saw no request", tc.slug)
		}
		for _, got := range tc.up.sawAuth() {
			if got != tc.auth {
				t.Fatalf("%s upstream saw Authorization %q, want %q", tc.slug, got, tc.auth)
			}
		}
	}
}

// The dist url of a version is stable across requests, carries no token or
// secret, and the rewritten document names nothing of the upstream.
func TestComposerMirror_DistURLsAreReferenceAddressed(t *testing.T) {
	env := newComposerMirrorEnv(t)
	first := env.get("/composer/mirror-a/p2/psr/log.json")
	second := env.get("/composer/mirror-a/p2/psr/log.json")
	if first.Code != http.StatusOK || first.Body.String() != second.Body.String() {
		t.Fatalf("p2 differs between requests (status %d): %s vs %s", first.Code, first.Body.String(), second.Body.String())
	}
	urls := composerDistURLs(t, first.Body.Bytes(), "psr/log")
	want := []string{
		composerPublicBase + "/composer/mirror-a/dists/psr/log/ref110.zip",
		composerPublicBase + "/composer/mirror-a/dists/psr/log/ref100.zip",
	}
	if strings.Join(urls, ",") != strings.Join(want, ",") {
		t.Fatalf("dist urls = %v, want %v", urls, want)
	}
	body := first.Body.String()
	for _, leak := range []string{env.a.srv.URL, env.a.dist.URL, "mirror.example", "secret-a"} {
		if strings.Contains(body, leak) {
			t.Fatalf("rewritten document names %q: %s", leak, body)
		}
	}
	if !strings.Contains(body, `"minified":"composer/2.0"`) {
		t.Fatalf("minified marker lost: %s", body)
	}
}

// A dist with no usable reference is addressed by a signed token bound to the
// registry and package. The token never contains the credential.
func TestComposerMirror_DistWithoutReferenceUsesATokenBoundToItsPackage(t *testing.T) {
	env := newComposerMirrorEnv(t)
	rec := env.get("/composer/mirror-a/p2/tok/pkg.json")
	urls := composerDistURLs(t, rec.Body.Bytes(), "tok/pkg")
	if len(urls) != 1 || !strings.HasPrefix(urls[0], composerPublicBase+"/composer/mirror-a/dist/tok/pkg/") {
		t.Fatalf("dist urls = %v, want a token url under dist/tok/pkg/", urls)
	}
	path := pathOnly(t, urls[0])
	if zip := env.get(path); zip.Code != http.StatusOK || zip.Body.String() != composerDistBytes("a", "/tok/pkg/1.0.0.zip") {
		t.Fatalf("token dist: status = %d, body = %q", zip.Code, zip.Body.String())
	}
	if strings.Contains(path, "secret-a") {
		t.Fatalf("token url contains the credential: %s", path)
	}

	token := path[strings.LastIndex(path, "/")+1:]
	for name, p := range map[string]string{
		"another package":  "/composer/mirror-a/dist/psr/log/" + token,
		"another registry": "/composer/mirror-b/dist/tok/pkg/" + token,
		"garbage":          "/composer/mirror-a/dist/tok/pkg/not-a-token",
	} {
		if rec := env.get(p); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status = %d, want 401", name, rec.Code)
		}
	}
}

// A downloaded dist is stored under the registry's prefix and served from the
// cache afterwards without asking the upstream for the document again.
func TestComposerMirror_DistIsCachedUnderTheRegistryPrefix(t *testing.T) {
	env := newComposerMirrorEnv(t)
	distPath := "/composer/mirror-a/dists/psr/log/ref110.zip"
	for i := 0; i < 2; i++ {
		if rec := env.get(distPath); rec.Code != http.StatusOK {
			t.Fatalf("dist %d: status = %d, body = %s", i, rec.Code, rec.Body.String())
		}
	}
	if n := env.a.distHits.Load(); n != 1 {
		t.Fatalf("dist host hits = %d, want 1 (second request is a cache hit)", n)
	}
	// Only the provider documents of the first request reached the repository.
	hitsAfterFirst := env.a.hits.Load()
	if rec := env.get(distPath); rec.Code != http.StatusOK {
		t.Fatalf("dist 3: status = %d", rec.Code)
	}
	if env.a.hits.Load() != hitsAfterFirst {
		t.Fatal("a cached dist asked the repository again")
	}
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 1 || env.storage.Len() != 1 {
		t.Fatalf("objects under the registry prefix = %v, store holds %d, want exactly the one dist", page.Objects, env.storage.Len())
	}
}

// A reference is found in a minified list (an inherited field), in the dev
// document, and an unknown one is a 404 that fetches nothing.
func TestComposerMirror_DistReferenceLookup(t *testing.T) {
	env := newComposerMirrorEnv(t)
	for path, want := range map[string]string{
		"/composer/mirror-a/dists/psr/log/ref100.zip": "/psr/log/1.0.0.zip",
		"/composer/mirror-a/dists/psr/log/refdev.zip": "/psr/log/dev.zip",
	} {
		rec := env.get(path)
		if rec.Code != http.StatusOK || rec.Body.String() != composerDistBytes("a", want) {
			t.Fatalf("%s: status = %d, body = %q", path, rec.Code, rec.Body.String())
		}
	}
	before := env.a.distHits.Load()
	for _, path := range []string{
		"/composer/mirror-a/dists/psr/log/nope.zip",
		"/composer/mirror-a/dists/other/pkg/ref100.zip",
		"/composer/mirror-a/dists/psr/log/ref100.tar", // right reference, wrong type
	} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.distHits.Load() != before {
		t.Fatal("an unknown reference fetched a dist")
	}
}

// A package refused by name costs the upstream nothing: its provider document
// is not read to find the version first.
func TestComposerMirror_RefusedPackageIsNotLookedUpUpstream(t *testing.T) {
	env := newComposerMirrorEnv(t)
	env.deps.Gateway.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"one edit from a popular package"}}}

	rec := env.get("/composer/mirror-a/dists/psr/log/ref100.zip")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if got := env.a.hits.Load(); got != 0 {
		t.Fatalf("the upstream was asked %d time(s) for a refused package", got)
	}
}

// A dist cached for one mirror is not served by another with the same
// reference, and a reference only the other upstream names is not found.
func TestComposerMirror_DistCacheIsPerRegistry(t *testing.T) {
	env := newComposerMirrorEnv(t)
	if rec := env.get("/composer/mirror-a/dists/psr/log/ref110.zip"); rec.Code != http.StatusOK {
		t.Fatalf("mirror-a: status = %d", rec.Code)
	}
	env.b.srv.Close()
	env.b.dist.Close()
	if rec := env.get("/composer/mirror-b/dists/psr/log/ref110.zip"); rec.Code != http.StatusBadGateway {
		t.Fatalf("mirror-b: status = %d, want 502 (not mirror-a's copy)", rec.Code)
	}
}

// The credential reaches the repository's own origin, also for a dist it
// hosts, and never the separate dist host.
func TestComposerMirror_CredentialGoesToTheRepositoryOriginOnly(t *testing.T) {
	env := newComposerMirrorEnv(t)
	if rec := env.get("/composer/mirror-a/dists/psr/log/ref110.zip"); rec.Code != http.StatusOK {
		t.Fatalf("third-party dist: status = %d", rec.Code)
	}
	for _, got := range env.a.sawDistAuth() {
		if got != "" {
			t.Fatalf("the dist host received Authorization %q", got)
		}
	}

	if rec := env.get("/composer/mirror-a/dists/same/origin/sameref.zip"); rec.Code != http.StatusOK || rec.Body.String() != composerDistBytes("a", "/dl/same.zip") {
		t.Fatalf("same-origin dist: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	paths := env.a.sawAuth()
	if len(paths) == 0 || paths[len(paths)-1] != "Bearer secret-a" {
		t.Fatalf("the repository's own dist request Authorization = %v, want the credential", paths)
	}
}

func TestComposerMirror_RemovedMirrorIs404(t *testing.T) {
	env := newComposerMirrorEnv(t)
	if rec := env.get("/composer/mirror-a/p2/psr/log.json"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	removed, err := env.store.Remove(context.Background(), "t1", env.regA.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(removed)

	before, beforeDist := env.a.hits.Load(), env.a.distHits.Load()
	for _, p := range []string{
		"/composer/mirror-a/packages.json",
		"/composer/mirror-a/p2/psr/log.json",
		"/composer/mirror-a/dists/psr/log/ref110.zip",
		"/composer/mirror-a/dist/psr/log/anything",
	} {
		if rec := env.get(p); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", p, rec.Code)
		}
	}
	if rec := env.do(http.MethodPost, "/composer/mirror-a/api/security-advisories/", strings.NewReader("packages[]=psr/log")); rec.Code != http.StatusNotFound {
		t.Fatalf("advisory POST: status = %d, want 404", rec.Code)
	}
	if env.a.hits.Load() != before || env.a.distHits.Load() != beforeDist {
		t.Fatal("a removed mirror still contacted its upstream")
	}
	if rec := env.get("/composer/mirror-b/p2/psr/log.json"); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// A mirror whose credential cannot be resolved fails closed on every route:
// no anonymous request reaches either host.
func TestComposerMirror_UnresolvableCredentialFailsClosedOnEveryRoute(t *testing.T) {
	env := newComposerMirrorEnv(t)
	token := registry.EncodeOpaqueUpstreamURL(composerDistPurpose(env.regA.ID, "tok/pkg"), env.a.dist.URL+"/tok/pkg/1.0.0.zip", "t1")
	// The credential belongs to another tenant, as if the row pointed at it.
	env.creds.creds = map[string]upstreamcred.Resolved{}
	env.creds.put("t2", "cred-a", "bearer", "secret-a")

	for _, p := range []string{
		"/composer/mirror-a/packages.json",
		"/composer/mirror-a/p2/psr/log.json",
		"/composer/mirror-a/dists/psr/log/ref110.zip",
		"/composer/mirror-a/dist/tok/pkg/" + token,
	} {
		if rec := env.get(p); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", p, rec.Code)
		}
	}
	if rec := env.do(http.MethodPost, "/composer/mirror-a/api/security-advisories/", strings.NewReader("packages[]=psr/log")); rec.Code != http.StatusBadGateway {
		t.Fatalf("advisory POST: status = %d, want 502", rec.Code)
	}
	if env.a.hits.Load() != 0 || env.a.distHits.Load() != 0 {
		t.Fatalf("%d repository and %d dist requests without the credential", env.a.hits.Load(), env.a.distHits.Load())
	}
}

// A mirror with no credential fetches anonymously: no Authorization header
// reaches either host, not even the client's own token.
func TestComposerMirror_NoCredentialIsAnonymous(t *testing.T) {
	env := newComposerMirrorEnv(t)
	anon := newFakeComposerUpstream(t, "anon")
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Composer, Kind: registries.KindMirror, Slug: "anon", DisplayName: "anon", UpstreamURL: anon.srv.URL}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		"/composer/anon/packages.json",
		"/composer/anon/p2/psr/log.json",
		"/composer/anon/dists/psr/log/ref110.zip",
		"/composer/anon/dists/same/origin/sameref.zip",
	} {
		if rec := env.get(p); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body = %s", p, rec.Code, rec.Body.String())
		}
	}
	if len(anon.sawAuth()) == 0 || len(anon.sawDistAuth()) == 0 {
		t.Fatal("a host saw no request")
	}
	for _, got := range append(anon.sawAuth(), anon.sawDistAuth()...) {
		if got != "" {
			t.Fatalf("anonymous mirror sent Authorization %q", got)
		}
	}
}

// Documents the mirror cannot rewrite are a 502 and never reach the client.
// Large integers survive the rewrite and HTML characters are not escaped.
func TestComposerMirror_RewriteKeepsNumbersAndText(t *testing.T) {
	env := newComposerMirrorEnv(t)
	rec := env.get("/composer/mirror-a/p2/big/num.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "12345678901234567890") || !strings.Contains(body, "<a>&</a>") {
		t.Fatalf("rewrite altered values: %s", body)
	}
}

// packages.json loses what would send Composer past kurra: download mirrors,
// the notification URL and the v1 provider lookup, and points metadata and
// advisories at the registry.
func TestComposerMirror_PackagesRootStripsAndRewrites(t *testing.T) {
	env := newComposerMirrorEnv(t)
	rec := env.get("/composer/mirror-a/packages.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	// list, search and providers-api are absolute URLs of the upstream's own
	// endpoints that kurra does not proxy.
	for _, key := range []string{"mirrors", "notify-batch", "providers-url", "list", "search", "providers-api", "metadata-changes-url"} {
		if _, ok := doc[key]; ok {
			t.Fatalf("%s kept: %s", key, rec.Body.String())
		}
	}
	if got := doc["metadata-url"]; got != composerPublicBase+"/composer/mirror-a/p2/%package%.json" {
		t.Fatalf("metadata-url = %v", got)
	}
	if strings.Contains(rec.Body.String(), env.a.srv.URL) {
		t.Fatalf("packages.json names the upstream: %s", rec.Body.String())
	}
}

// An upstream that refuses kurra's credential is a 502, so Composer does not
// conclude its own token is bad; a missing package is a 404.
func TestComposerMirror_UpstreamStatuses(t *testing.T) {
	env := newComposerMirrorEnv(t)
	if rec := env.get("/composer/mirror-a/p2/unknown/pkg.json"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown package: status = %d, want 404", rec.Code)
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTeapot} {
		env.a.status.Store(int32(status))
		rec := env.get("/composer/mirror-a/p2/psr/log.json")
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("upstream %d: status = %d, want 502", status, rec.Code)
		}
	}
}

// When the upstream is down the last good document is served, marked stale;
// one never fetched is a 502.
func TestComposerMirror_MetadataIsServedStale(t *testing.T) {
	env := newComposerMirrorEnv(t)
	for _, p := range []string{"/composer/mirror-a/packages.json", "/composer/mirror-a/p2/psr/log.json"} {
		if rec := env.get(p); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "" {
			t.Fatalf("%s fresh: status = %d, stale = %q", p, rec.Code, rec.Header().Get("X-Kurra-Stale"))
		}
	}
	env.a.status.Store(http.StatusServiceUnavailable)
	for _, p := range []string{"/composer/mirror-a/packages.json", "/composer/mirror-a/p2/psr/log.json"} {
		rec := env.get(p)
		if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
			t.Fatalf("%s: status = %d, stale = %q, want a stale 200", p, rec.Code, rec.Header().Get("X-Kurra-Stale"))
		}
	}
	if rec := env.get("/composer/mirror-a/p2/tok/pkg.json"); rec.Code != http.StatusBadGateway {
		t.Fatalf("never fetched: status = %d, want 502", rec.Code)
	}
}

// A rate-limited dist host (GitHub without a token) is a 503 with Retry-After
// and a plain explanation; the next request is held back without asking again.
func TestComposerMirror_RateLimitedDistIs503WithRetryAfter(t *testing.T) {
	env := newComposerMirrorEnv(t)
	env.a.distLimited.Store(true)

	rec := env.get("/composer/mirror-a/dists/psr/log/ref110.zip")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body = %s", rec.Code, rec.Body.String())
	}
	secs, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil || secs < 1 {
		t.Fatalf("Retry-After = %q, want a positive number of seconds", rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), "60 requests per hour") {
		t.Fatalf("body does not explain the limit: %s", rec.Body.String())
	}

	hits := env.a.distHits.Load()
	if again := env.get("/composer/mirror-a/dists/psr/log/ref110.zip"); again.Code != http.StatusServiceUnavailable || again.Header().Get("Retry-After") == "" {
		t.Fatalf("held-back request: status = %d, Retry-After = %q", again.Code, again.Header().Get("Retry-After"))
	}
	if env.a.distHits.Load() != hits {
		t.Fatal("a rate-limited upstream was asked again inside its retry window")
	}
	// Another mirror of the tenant is unaffected.
	if rec := env.get("/composer/mirror-b/dists/psr/log/ref110.zip"); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// --- deny list ---

var composerDenyPaths = func(env *composerMirrorEnv) []string {
	token := registry.EncodeOpaqueUpstreamURL(composerDistPurpose(env.regA.ID, "psr/log"), env.a.dist.URL+"/psr/log/1.1.0.zip", "t1")
	return []string{
		"/composer/mirror-a/p2/psr/log.json",
		"/composer/mirror-a/p2/psr/log~dev.json",
		"/composer/mirror-a/dists/psr/log/ref110.zip",
		"/composer/mirror-a/dist/psr/log/" + token,
	}
}

// A denied package is a 403 on every read route without any request to either
// host, and an unrelated package is unaffected.
func TestComposerMirrorDeny_RefusesEveryRoute(t *testing.T) {
	env := newComposerMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied("psr/log")
	env.deps.MirrorDenier = den

	for _, p := range composerDenyPaths(env) {
		rec := env.get(p)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403", p, rec.Code)
		}
		for _, leak := range []string{"mirror-a", "t1", "o1"} {
			if strings.Contains(rec.Body.String(), leak) {
				t.Fatalf("GET %s: reason names %q: %s", p, leak, rec.Body.String())
			}
		}
	}
	if env.a.hits.Load() != 0 || env.a.distHits.Load() != 0 {
		t.Fatalf("a denied package reached an upstream (%d, %d)", env.a.hits.Load(), env.a.distHits.Load())
	}
	for _, call := range den.calls {
		if call.ecosystem != string(ecosystem.Composer) || call.tenantID != "t1" {
			t.Fatalf("unexpected lookup %+v", call)
		}
	}
	if rec := env.get("/composer/mirror-a/p2/tok/pkg.json"); rec.Code != http.StatusOK {
		t.Fatalf("unrelated package: status = %d", rec.Code)
	}
}

// The name is bound to the route: a denied package cannot be fetched with a
// token or reference minted for another name, and case does not matter.
func TestComposerMirrorDeny_NameBinding(t *testing.T) {
	env := newComposerMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied("acme/secret")
	env.deps.MirrorDenier = den

	token := registry.EncodeOpaqueUpstreamURL(composerDistPurpose(env.regA.ID, "tok/pkg"), env.a.dist.URL+"/tok/pkg/1.0.0.zip", "t1")
	// The token is for tok/pkg; presented under the denied name it is refused
	// either way, and under its own name it works.
	if rec := env.get("/composer/mirror-a/dist/acme/secret/" + token); rec.Code != http.StatusForbidden {
		t.Fatalf("denied name with a foreign token: status = %d, want 403", rec.Code)
	}
	if rec := env.get("/composer/mirror-a/dist/tok/pkg/" + token); rec.Code != http.StatusOK {
		t.Fatalf("own name: status = %d", rec.Code)
	}
	den.setDenied("psr/log")
	if rec := env.get("/composer/mirror-a/p2/PSR/Log.json"); rec.Code != http.StatusForbidden {
		t.Fatalf("mixed-case name: status = %d, want 403", rec.Code)
	}
	if rec := env.get("/composer/mirror-a/dists/PSR/LOG/ref110.zip"); rec.Code != http.StatusForbidden {
		t.Fatalf("mixed-case dist name: status = %d, want 403", rec.Code)
	}
}

// Content cached before the name became reserved is not served afterwards, and
// is served again once the denial is lifted.
func TestComposerMirrorDeny_BlocksCachedContent(t *testing.T) {
	env := newComposerMirrorEnv(t)
	for _, p := range composerDenyPaths(env)[:3] {
		if rec := env.get(p); rec.Code != http.StatusOK {
			t.Fatalf("warm %s: status = %d", p, rec.Code)
		}
	}
	den := &fakeMirrorDenier{}
	den.setDenied("psr/log")
	env.deps.MirrorDenier = den
	// The upstream is down too, so a stale or cached copy is all there is.
	env.a.srv.Close()
	for _, p := range composerDenyPaths(env) {
		if rec := env.get(p); rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s: status = %d, want 403 (cached copy must not be served)", p, rec.Code)
		}
	}
	den.setDenied()
	if rec := env.get("/composer/mirror-a/dists/psr/log/ref110.zip"); rec.Code != http.StatusOK {
		t.Fatalf("after release: dist status = %d, want the cached copy", rec.Code)
	}
	if rec := env.get("/composer/mirror-a/p2/psr/log.json"); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("after release: p2 status = %d, want the stale copy", rec.Code)
	}
}

// A failed lookup refuses (502) and reaches no upstream.
func TestComposerMirrorDeny_LookupFailureIs502(t *testing.T) {
	env := newComposerMirrorEnv(t)
	env.deps.MirrorDenier = &fakeMirrorDenier{err: errors.New("db down")}
	for _, p := range composerDenyPaths(env) {
		if rec := env.get(p); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", p, rec.Code)
		}
	}
	if env.a.hits.Load() != 0 || env.a.distHits.Load() != 0 {
		t.Fatal("a failed lookup reached an upstream")
	}
}

// With the upstream down a package that is not denied is still served stale.
func TestComposerMirrorDeny_StaleStillServedForOtherPackages(t *testing.T) {
	env := newComposerMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied("psr/log")
	env.deps.MirrorDenier = den
	if rec := env.get("/composer/mirror-a/p2/tok/pkg.json"); rec.Code != http.StatusOK {
		t.Fatalf("warm: status = %d", rec.Code)
	}
	env.a.status.Store(http.StatusServiceUnavailable)
	if rec := env.get("/composer/mirror-a/p2/tok/pkg.json"); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("tok/pkg: status = %d, want a stale 200", rec.Code)
	}
	if rec := env.get("/composer/mirror-a/p2/psr/log.json"); rec.Code != http.StatusForbidden {
		t.Fatalf("psr/log: status = %d, want 403", rec.Code)
	}
}

// --- advisory API ---

// Names the deny list covers never leave kurra through the advisory API; a
// failed lookup is a 502 and sends nothing.
func TestComposerAdvisories_DeniedNamesNeverLeaveKurra(t *testing.T) {
	form := "packages[0]=acme/secret&packages[1]=psr/log"

	t.Run("denied name stripped", func(t *testing.T) {
		up := newFakePackagist(t)
		deps := composerTestDeps(up.srv.URL, "", nil)
		den := &fakeMirrorDenier{}
		den.setDenied("acme/secret")
		deps.MirrorDenier = den
		rec := postAdvisories(deps, form)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if strings.Join(up.names, ",") != "psr/log" {
			t.Fatalf("upstream received %v, want only psr/log", up.names)
		}
	})

	t.Run("bulk filter is used when the denier has one", func(t *testing.T) {
		up := newFakePackagist(t)
		deps := composerTestDeps(up.srv.URL, "", nil)
		deps.MirrorDenier = &bulkDenier{denied: map[string]bool{"acme/secret": true}}
		rec := postAdvisories(deps, form)
		if rec.Code != http.StatusOK || strings.Join(up.names, ",") != "psr/log" {
			t.Fatalf("status = %d, upstream received %v", rec.Code, up.names)
		}
	})

	t.Run("only denied names answered locally", func(t *testing.T) {
		up := newFakePackagist(t)
		deps := composerTestDeps(up.srv.URL, "", nil)
		den := &fakeMirrorDenier{}
		den.setDenied("acme/secret")
		deps.MirrorDenier = den
		rec := postAdvisories(deps, "packages[]=acme/secret")
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"advisories":{}}` || up.calls != 0 {
			t.Fatalf("status = %d, body = %s, upstream calls = %d", rec.Code, rec.Body.String(), up.calls)
		}
	})

	t.Run("lookup error fails closed", func(t *testing.T) {
		up := newFakePackagist(t)
		deps := composerTestDeps(up.srv.URL, "", nil)
		deps.MirrorDenier = &fakeMirrorDenier{err: errors.New("db down")}
		if rec := postAdvisories(deps, form); rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
		if up.calls != 0 {
			t.Fatal("advisory API called despite lookup failure")
		}
	})
}

func postAdvisories(deps Deps, form string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/composer/packagist/api/security-advisories/", strings.NewReader(form))
	req.SetBasicAuth("token", "kurra_test")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	NewRouter(deps).ServeHTTP(rec, req)
	return rec
}

// bulkDenier is a MirrorDenier that also offers the bulk filter, and fails the
// test path that would use the per-name lookup instead.
type bulkDenier struct{ denied map[string]bool }

func (b *bulkDenier) MirrorDenied(context.Context, string, ecosystem.Ecosystem, string, registries.Addressing) (reservations.Denial, error) {
	return reservations.Denial{}, errors.New("per-name lookup used")
}

func (b *bulkDenier) MirrorDenyFilter(context.Context, string, ecosystem.Ecosystem, registries.Addressing) (func(string) bool, error) {
	return func(name string) bool { return b.denied[name] }, nil
}
