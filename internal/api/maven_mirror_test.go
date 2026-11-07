package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	mavenreg "github.com/kurra-dev/kurra/internal/registry/maven"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

const (
	mavenLibJar    = "org/acme/lib/1.0/lib-1.0.jar"
	mavenLibMeta   = "org/acme/lib/maven-metadata.xml"
	mavenOtherJar  = "org/other/util/2.0/util-2.0.jar"
	mavenOtherMeta = "org/other/util/maven-metadata.xml"
)

// fakeMavenUpstream is a Maven repository served under prefix. It has the
// artifacts org.acme:lib and org.other:util, tags what it serves with its
// name, and records what it saw. status, when set, answers every request.
type fakeMavenUpstream struct {
	name   string
	prefix string
	srv    *httptest.Server

	mu      sync.Mutex
	auths   []string
	paths   []string
	methods []string
	hits    atomic.Int32
	// headStatus, when non-zero, answers every HEAD with it.
	headStatus atomic.Int32
	// status, when non-zero, is the status every request is answered with
	// (with a Retry-After of retryAfter seconds when that is set).
	status     atomic.Int32
	retryAfter atomic.Int32
	// checksum, when set (a string), is published as <file>.sha256 for every
	// jar; "own" publishes the SHA-256 of the bytes the jar is served as.
	checksum atomic.Value
	// sidecarStatus, when non-zero, answers requests for a .sha256 with it.
	sidecarStatus atomic.Int32
	// metadataXML, when set (a string), is org.acme:lib's maven-metadata.xml,
	// with .sha1 and .sha256 sidecars of it.
	metadataXML atomic.Value
}

func newFakeMavenUpstream(t *testing.T, name, prefix string) *fakeMavenUpstream {
	t.Helper()
	u := &fakeMavenUpstream{name: name, prefix: prefix}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		u.mu.Lock()
		u.auths = append(u.auths, r.Header.Get("Authorization"))
		u.paths = append(u.paths, r.URL.Path)
		u.methods = append(u.methods, r.Method)
		u.mu.Unlock()
		if s := int(u.headStatus.Load()); s != 0 && r.Method == http.MethodHead {
			w.WriteHeader(s)
			return
		}
		if s := int(u.status.Load()); s != 0 {
			if ra := u.retryAfter.Load(); ra != 0 {
				w.Header().Set("Retry-After", strconv.Itoa(int(ra)))
			}
			w.WriteHeader(s)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, prefix+"/")
		if s := int(u.sidecarStatus.Load()); s != 0 && strings.HasSuffix(path, ".sha256") {
			w.WriteHeader(s)
			return
		}
		if jar, ok := strings.CutSuffix(path, ".sha256"); ok && (jar == mavenLibJar || jar == mavenOtherJar) {
			if sum, published := u.checksum.Load().(string); published {
				if sum == "own" {
					h := sha256.Sum256([]byte("jar-from-" + name + ":" + jar))
					sum = hex.EncodeToString(h[:])
				}
				_, _ = w.Write([]byte(sum + "  " + jar[strings.LastIndex(jar, "/")+1:] + "\n"))
				return
			}
		}
		if doc, ok := u.metadataXML.Load().(string); ok {
			switch path {
			case mavenLibMeta:
				w.Header().Set("Content-Type", "application/xml")
				_, _ = w.Write([]byte(doc))
				return
			case mavenLibMeta + ".sha1":
				_, _ = w.Write([]byte(mavenChecksumOf(".sha1", []byte(doc))))
				return
			case mavenLibMeta + ".sha256":
				_, _ = w.Write([]byte(mavenChecksumOf(".sha256", []byte(doc))))
				return
			}
		}
		switch path {
		case mavenLibMeta, mavenOtherMeta:
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte("<metadata from=\"" + name + "\" path=\"" + path + "\"/>"))
		case mavenLibJar, mavenOtherJar:
			_, _ = w.Write([]byte("jar-from-" + name + ":" + path))
		case ".meta/prefixes.txt":
			_, _ = w.Write([]byte("org/acme\norg/other\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.srv.Close)
	return u
}

// url is the repository root a mirror of this upstream is pointed at.
func (u *fakeMavenUpstream) url() string { return u.srv.URL + u.prefix }

func (u *fakeMavenUpstream) sawAuths() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.auths...)
}

func (u *fakeMavenUpstream) sawMethods() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.methods...)
}

func (u *fakeMavenUpstream) sawPaths() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.paths...)
}

// mavenMirrorEnv is tenant t1 with two Maven mirrors of different upstreams and
// credentials.
type mavenMirrorEnv struct {
	deps     Deps
	store    *fakeRegistryStore
	storage  *memstore.Store
	resolver *registries.Resolver
	creds    *fakeUpstreamCreds
	a, b     *fakeMavenUpstream
	regA     registries.Registry
	regB     registries.Registry
}

func newMavenMirrorEnv(t *testing.T) *mavenMirrorEnv {
	t.Helper()
	env := &mavenMirrorEnv{
		store:   newFakeRegistryStore(),
		storage: memstore.New(),
		creds:   &fakeUpstreamCreds{},
		a:       newFakeMavenUpstream(t, "a", "/maven2"),
		b:       newFakeMavenUpstream(t, "b", ""),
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
	env.regA = create(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Maven, Kind: registries.KindMirror, Slug: "mirror-a", DisplayName: "a", UpstreamURL: env.a.url() + "/", UpstreamCredentialID: "cred-a"})
	env.regB = create(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Maven, Kind: registries.KindMirror, Slug: "mirror-b", DisplayName: "b", UpstreamURL: env.b.url(), UpstreamCredentialID: "cred-b"})
	env.resolver = registries.NewResolver(env.store, registries.WithResolverTTL(time.Hour))

	gw := cache.New(storagetest.Shared{Store: env.storage}, cache.WithUpstreamRateLimit(0, 0))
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
	}
	return env
}

func (e *mavenMirrorEnv) do(method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.SetBasicAuth("ci", "kurra_test")
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	return rec
}

func (e *mavenMirrorEnv) get(path string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, path)
}

func (e *mavenMirrorEnv) addMirror(t *testing.T, slug, upstreamURL, credentialID string) registries.Registry {
	t.Helper()
	r, err := e.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Maven, Kind: registries.KindMirror, Slug: slug, DisplayName: slug, UpstreamURL: upstreamURL, UpstreamCredentialID: credentialID})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Two mirrors of one tenant fetch from their own upstream (a base path
// included) with their own credential, and neither sees the other's cache.
func TestMavenMirrors_AreIndependent(t *testing.T) {
	env := newMavenMirrorEnv(t)

	for _, tc := range []struct {
		slug string
		up   *fakeMavenUpstream
		auth string
	}{
		{"mirror-a", env.a, "Bearer secret-a"},
		{"mirror-b", env.b, "Bearer secret-b"},
	} {
		rec := env.get("/maven/" + tc.slug + "/" + mavenLibJar)
		if rec.Code != http.StatusOK || rec.Body.String() != "jar-from-"+tc.up.name+":"+mavenLibJar {
			t.Fatalf("%s jar: status = %d, body = %q", tc.slug, rec.Code, rec.Body.String())
		}
		rec = env.get("/maven/" + tc.slug + "/" + mavenLibMeta)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `from="`+tc.up.name+`"`) {
			t.Fatalf("%s metadata: status = %d, body = %q", tc.slug, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/xml") {
			t.Fatalf("%s metadata Content-Type = %q", tc.slug, ct)
		}
		for _, got := range tc.up.sawAuths() {
			if got != tc.auth {
				t.Fatalf("%s upstream saw Authorization %q, want %q", tc.slug, got, tc.auth)
			}
		}
	}
	paths := env.a.sawPaths()
	if len(paths) == 0 {
		t.Fatal("upstream a was not asked for anything")
	}
	for _, p := range paths {
		if !strings.HasPrefix(p, "/maven2/") {
			t.Fatalf("upstream a paths = %v, want its base path kept", paths)
		}
	}
}

// Metadata copies are scoped by registry: with a's upstream gone, a serves its
// own stale copy, and b never answers from it.
func TestMavenMirrors_MetadataCacheIsPerRegistry(t *testing.T) {
	env := newMavenMirrorEnv(t)
	if rec := env.get("/maven/mirror-a/" + mavenLibMeta); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.srv.Close()
	env.b.srv.Close()

	if rec := env.get("/maven/mirror-b/" + mavenLibMeta); rec.Code != http.StatusBadGateway {
		t.Fatalf("mirror-b with its upstream down: status = %d, want 502 (not a's copy)", rec.Code)
	}
	rec := env.get("/maven/mirror-a/" + mavenLibMeta)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" || !strings.Contains(rec.Body.String(), `from="a"`) {
		t.Fatalf("mirror-a: status = %d, stale = %q, body = %q, want its own stale copy", rec.Code, rec.Header().Get("X-Kurra-Stale"), rec.Body.String())
	}
}

// Artifacts are stored under the registry's own prefix, so removing the
// registry removes its cache, and a second request is a cache hit.
func TestMavenMirror_ArtifactsAreStoredUnderTheRegistryPrefix(t *testing.T) {
	env := newMavenMirrorEnv(t)
	for i := 0; i < 2; i++ {
		if rec := env.get("/maven/mirror-a/" + mavenLibJar); rec.Code != http.StatusOK {
			t.Fatalf("download %d: status = %d", i, rec.Code)
		}
	}
	if n := env.a.hits.Load(); n != 2 {
		t.Fatalf("upstream hit %d times, want 2 (the jar and its checksum; the second download is a cache hit)", n)
	}
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 1 || env.storage.Len() != 1 {
		t.Fatalf("objects under the registry prefix = %v, store holds %d, want exactly the one jar", page.Objects, env.storage.Len())
	}

	// The same path through the other mirror is that mirror's own fetch.
	rec := env.get("/maven/mirror-b/" + mavenLibJar)
	if rec.Code != http.StatusOK || rec.Body.String() != "jar-from-b:"+mavenLibJar {
		t.Fatalf("mirror-b: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

// A released file is held to the SHA-256 the repository publishes beside it:
// bytes that are not those are refused and nothing is stored; bytes that are
// are served; and a repository that publishes none is served as before.
func TestMavenMirror_FileIsHeldToThePublishedChecksum(t *testing.T) {
	const path = "/maven/mirror-a/" + mavenLibJar

	t.Run("a file that is not the published bytes", func(t *testing.T) {
		env := newMavenMirrorEnv(t)
		env.a.checksum.Store(strings.Repeat("0", 64))
		for i := 0; i < 2; i++ {
			if rec := env.get(path); rec.Code != http.StatusBadGateway {
				t.Fatalf("download %d: status = %d, want 502; body = %q", i, rec.Code, rec.Body.String())
			}
		}
		if n := env.storage.Len(); n != 0 {
			t.Fatalf("store holds %d objects after a refused file, want none", n)
		}
	})

	t.Run("a file that is", func(t *testing.T) {
		env := newMavenMirrorEnv(t)
		env.a.checksum.Store("own")
		rec := env.get(path)
		if rec.Code != http.StatusOK || rec.Body.String() != "jar-from-a:"+mavenLibJar {
			t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
		}
		if n := env.storage.Len(); n != 1 {
			t.Fatalf("store holds %d objects, want the jar", n)
		}
	})

	t.Run("a repository that publishes none", func(t *testing.T) {
		env := newMavenMirrorEnv(t)
		if rec := env.get(path); rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})

	t.Run("a checksum that cannot be read", func(t *testing.T) {
		env := newMavenMirrorEnv(t)
		env.a.checksum.Store("own")
		env.a.sidecarStatus.Store(http.StatusInternalServerError)
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
		if n := env.storage.Len(); n != 0 {
			t.Fatalf("store holds %d objects, want none", n)
		}
	})
}

func TestMavenMirror_RemovedMirrorIs404(t *testing.T) {
	env := newMavenMirrorEnv(t)
	if rec := env.get("/maven/mirror-a/" + mavenLibJar); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	removed, err := env.store.Remove(context.Background(), "t1", env.regA.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(removed)

	before := env.a.hits.Load()
	for _, path := range []string{"/maven/mirror-a/" + mavenLibJar, "/maven/mirror-a/" + mavenLibMeta, "/maven/mirror-a/.meta/prefixes.txt"} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.hits.Load() != before {
		t.Fatal("a removed mirror still contacted its upstream")
	}
	if rec := env.get("/maven/mirror-b/" + mavenLibJar); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// A mirror whose credential cannot be resolved fails closed: no anonymous
// request reaches its upstream, on any route.
func TestMavenMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	env := newMavenMirrorEnv(t)
	// The credential belongs to another tenant, as if the row pointed at it.
	env.creds.creds = map[string]upstreamcred.Resolved{}
	env.creds.put("t2", "cred-a", "bearer", "secret-a")

	for _, path := range []string{"/maven/mirror-a/" + mavenLibJar, "/maven/mirror-a/" + mavenLibMeta, "/maven/mirror-a/.meta/prefixes.txt"} {
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if n := env.a.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the upstream without its credential", n)
	}
}

// A mirror with no credential fetches anonymously: no Authorization header
// reaches the upstream, not even the client's own token.
func TestMavenMirror_NoCredentialIsAnonymous(t *testing.T) {
	env := newMavenMirrorEnv(t)
	anon := newFakeMavenUpstream(t, "anon", "")
	env.addMirror(t, "anon", anon.url(), "")
	for _, path := range []string{"/maven/anon/" + mavenLibJar, "/maven/anon/" + mavenLibMeta, "/maven/anon/.meta/prefixes.txt"} {
		if rec := env.get(path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
	}
	for _, got := range anon.sawAuths() {
		if got != "" {
			t.Fatalf("anonymous mirror sent Authorization %q", got)
		}
	}
}

// The credential goes to the upstream's own origin: an artifact the upstream
// redirects to another origin is fetched without it.
func TestMavenMirror_CredentialIsNotSentToAnotherHost(t *testing.T) {
	env := newMavenMirrorEnv(t)
	var cdnAuth atomic.Value
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnAuth.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte("jar-from-cdn"))
	}))
	t.Cleanup(cdn.Close)
	var ownAuth atomic.Value
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ownAuth.Store(r.Header.Get("Authorization"))
		http.Redirect(w, r, cdn.URL+"/blob", http.StatusFound)
	}))
	t.Cleanup(own.Close)
	env.addMirror(t, "redirecting", own.URL, "cred-a")

	rec := env.get("/maven/redirecting/" + mavenLibJar)
	if rec.Code != http.StatusOK || rec.Body.String() != "jar-from-cdn" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if got, _ := ownAuth.Load().(string); got != "Bearer secret-a" {
		t.Fatalf("the upstream saw Authorization %q, want the registry credential", got)
	}
	if got, _ := cdnAuth.Load().(string); got != "" {
		t.Fatalf("the redirect target saw Authorization %q", got)
	}
}

// Upstream statuses map as Maven and Gradle need: absent is absent, a refused
// credential is not the client's bad token, a throttle carries Retry-After.
func TestMavenMirror_UpstreamStatusMapping(t *testing.T) {
	cases := []struct {
		upstream int
		want     int
	}{
		{http.StatusNotFound, http.StatusNotFound},
		{http.StatusGone, http.StatusGone},
		{http.StatusUnauthorized, http.StatusBadGateway},
		{http.StatusForbidden, http.StatusBadGateway},
		{http.StatusInternalServerError, http.StatusBadGateway},
		{http.StatusTooManyRequests, http.StatusTooManyRequests},
	}
	for _, tc := range cases {
		for _, path := range []string{mavenLibJar, mavenLibMeta} {
			t.Run(strconv.Itoa(tc.upstream)+"/"+path, func(t *testing.T) {
				env := newMavenMirrorEnv(t)
				env.a.status.Store(int32(tc.upstream))
				env.a.retryAfter.Store(30)
				rec := env.get("/maven/mirror-a/" + path)
				if rec.Code != tc.want {
					t.Fatalf("status = %d, want %d", rec.Code, tc.want)
				}
				if tc.want == http.StatusTooManyRequests && rec.Header().Get("Retry-After") != "30" {
					t.Fatalf("Retry-After = %q, want 30", rec.Header().Get("Retry-After"))
				}
			})
		}
	}
}

// An upstream that throttles (Maven Central's 429) is left alone for its
// Retry-After: the second request is answered without contacting it, with the
// wait the upstream asked for.
func TestMavenMirror_ThrottledUpstreamIsLeftAlone(t *testing.T) {
	for _, path := range []string{mavenLibJar, mavenLibMeta} {
		t.Run(path, func(t *testing.T) {
			env := newMavenMirrorEnv(t)
			env.a.status.Store(http.StatusTooManyRequests)
			env.a.retryAfter.Store(60)

			if rec := env.get("/maven/mirror-a/" + path); rec.Code != http.StatusTooManyRequests {
				t.Fatalf("first: status = %d, want 429", rec.Code)
			}
			rec := env.get("/maven/mirror-a/" + path)
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("second: status = %d, want 429", rec.Code)
			}
			if secs, _ := strconv.Atoi(rec.Header().Get("Retry-After")); secs < 50 || secs > 80 {
				t.Fatalf("second: Retry-After = %q, want about 60", rec.Header().Get("Retry-After"))
			}
			if n := env.a.hits.Load(); n != 1 {
				t.Fatalf("the upstream was contacted %d times, want 1", n)
			}
		})
	}
}

// With a metadata copy fetched earlier, a throttling upstream does not break
// the build: the copy is served stale, and the upstream is not asked again
// while it holds us off.
func TestMavenMirror_ThrottledMetadataIsServedStale(t *testing.T) {
	env := newMavenMirrorEnv(t)
	if rec := env.get("/maven/mirror-a/" + mavenLibMeta); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.status.Store(http.StatusTooManyRequests)
	env.a.retryAfter.Store(60)
	hits := env.a.hits.Load()

	for i := 0; i < 3; i++ {
		rec := env.get("/maven/mirror-a/" + mavenLibMeta)
		if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" || !strings.Contains(rec.Body.String(), `from="a"`) {
			t.Fatalf("request %d: status = %d, stale = %q, body = %q, want the stale copy", i, rec.Code, rec.Header().Get("X-Kurra-Stale"), rec.Body.String())
		}
	}
	if n := env.a.hits.Load() - hits; n != 1 {
		t.Fatalf("the throttling upstream was contacted %d times, want 1", n)
	}
}

// With the upstream down, metadata served before is served again, marked stale.
func TestMavenMirror_ServesStaleMetadataWhenUpstreamDown(t *testing.T) {
	env := newMavenMirrorEnv(t)
	if rec := env.get("/maven/mirror-a/" + mavenLibMeta); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.srv.Close()

	rec := env.get("/maven/mirror-a/" + mavenLibMeta)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("status = %d, X-Kurra-Stale = %q, want a stale 200", rec.Code, rec.Header().Get("X-Kurra-Stale"))
	}
}

// .meta files are passed through byte for byte, and an upstream without one
// answers 404.
func TestMavenMirror_PassesMetaFilesThrough(t *testing.T) {
	env := newMavenMirrorEnv(t)
	rec := env.get("/maven/mirror-a/.meta/prefixes.txt")
	if rec.Code != http.StatusOK || rec.Body.String() != "org/acme\norg/other\n" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if paths := env.a.sawPaths(); len(paths) != 1 || paths[0] != "/maven2/.meta/prefixes.txt" {
		t.Fatalf("upstream paths = %v", paths)
	}
	if rec := env.get("/maven/mirror-a/.meta/nothing.txt"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing .meta file: status = %d, want 404", rec.Code)
	}
}

// An upstream 404 for an artifact is a 404, and the next request asks again.
func TestMavenMirror_UnknownArtifactIs404(t *testing.T) {
	env := newMavenMirrorEnv(t)
	for _, path := range []string{"org/acme/lib/9.9/lib-9.9.jar", "org/acme/nosuch/maven-metadata.xml"} {
		if rec := env.get("/maven/mirror-a/" + path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
}

// Mirror writes stay refused without touching the upstream.
func TestMavenMirror_WritesAreRefused(t *testing.T) {
	env := newMavenMirrorEnv(t)
	for _, method := range []string{http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete} {
		rec := env.do(method, "/maven/mirror-a/"+mavenLibJar)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: status = %d, Allow = %q", method, rec.Code, rec.Header().Get("Allow"))
		}
	}
	if n := env.a.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the upstream", n)
	}
}

// A mirror with no upstream URL is a 502 and fetches nothing.
func TestMavenMirror_WithoutUpstreamIs502(t *testing.T) {
	env := newMavenMirrorEnv(t)
	env.addMirror(t, "empty", "", "")
	for _, path := range []string{mavenLibJar, mavenLibMeta} {
		if rec := env.get("/maven/empty/" + path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
}

// The seeded Maven Central mirror reaches the repository the built-in adapter
// did, whatever the registry's base path.
func TestMavenMirror_SeededMirrorKeepsTheBuiltInUpstream(t *testing.T) {
	var seed registries.SeedMirror
	for _, s := range registries.SeedMirrors {
		if s.Ecosystem == ecosystem.Maven {
			seed = s
		}
	}
	a, ok := mavenMirrorAdapter(Deps{}, registries.Registry{UpstreamURL: seed.UpstreamURL})
	if !ok || a.Upstream != mavenreg.New().Upstream || a.UpstreamHost() != "repo1.maven.org" {
		t.Fatalf("seeded mirror adapter = %+v (ok %v), want %s", a, ok, mavenreg.New().Upstream)
	}
}
