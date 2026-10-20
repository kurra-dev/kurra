package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	pypireg "github.com/kurra-dev/kurra/internal/registry/pypi"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

const pypiPublicBase = "https://kurra.example.com"

// pypiExtraFile is a file the fake upstream's index lists beyond its fixed
// ones. url is the full file url; gpg marks the entry gpg-sig.
type pypiExtraFile struct {
	project, name, url string
	gpg                bool
}

// fakePyPIUpstream is a PyPI-like upstream with its index on one host and its
// files on another, as pypi.org and files.pythonhosted.org are. It serves the
// projects "foo", "bar", "django" and "django-2fa", tags file bytes with its
// name, and records what it saw on each host.
type fakePyPIUpstream struct {
	name         string
	index, files *httptest.Server
	html         bool        // answer indexes in PEP 503 HTML only
	corrupt      atomic.Bool // serve files with other bytes than the index's hashes state
	noHashes     bool        // list files without a hash
	conflate     atomic.Bool // also list the django-2fa sdist under django

	mu         sync.Mutex
	extra      []pypiExtraFile
	indexAuths []string
	fileAuths  []string
	filePaths  []string
	indexHits  atomic.Int32
	fileHits   atomic.Int32
}

func newFakePyPIUpstream(t *testing.T, name string) *fakePyPIUpstream {
	t.Helper()
	u := &fakePyPIUpstream{name: name}
	u.files = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.fileHits.Add(1)
		u.mu.Lock()
		u.fileAuths = append(u.fileAuths, r.Header.Get("Authorization"))
		u.filePaths = append(u.filePaths, r.URL.Path)
		u.mu.Unlock()
		if body, ok := u.fileBody(r.URL.Path); ok {
			if u.corrupt.Load() {
				body += " (altered in transit)"
			}
			_, _ = w.Write([]byte(body))
			return
		}
		http.NotFound(w, r)
	}))
	u.index = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/local/") {
			// A file served from the index host itself.
			u.fileHits.Add(1)
			u.mu.Lock()
			u.fileAuths = append(u.fileAuths, r.Header.Get("Authorization"))
			u.mu.Unlock()
		} else {
			u.indexHits.Add(1)
			u.mu.Lock()
			u.indexAuths = append(u.indexAuths, r.Header.Get("Authorization"))
			u.mu.Unlock()
		}
		switch r.URL.Path {
		case "/simple/foo/", "/simple/bar/", "/simple/django/", "/simple/django-2fa/":
			project := strings.Trim(strings.TrimPrefix(r.URL.Path, "/simple/"), "/")
			u.serveIndex(w, project)
		case "/local/foo-0.8.tar.gz":
			body, _ := u.fileBody(r.URL.Path)
			_, _ = w.Write([]byte(body))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.index.Close)
	t.Cleanup(u.files.Close)
	return u
}

// addFile makes the index list one more file.
func (u *fakePyPIUpstream) addFile(f pypiExtraFile) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.extra = append(u.extra, f)
}

// fileBody is what the upstream serves at path: a package file under
// /packages/, a PEP 658 metadata file beside one, or the one file its index
// host serves under /local/.
func (u *fakePyPIUpstream) fileBody(path string) (string, bool) {
	switch {
	case strings.HasSuffix(path, ".metadata"):
		return "metadata-from-" + u.name, true
	case strings.HasPrefix(path, "/packages/"), strings.HasPrefix(path, "//packages/"):
		return "file-from-" + u.name + ":" + path, true
	case path == "/local/foo-0.8.tar.gz":
		return "local-file-from-" + u.name, true
	}
	return "", false
}

// sum is the SHA-256 the index states for the file served at path.
func (u *fakePyPIUpstream) sum(path string) string {
	body, _ := u.fileBody(path)
	return sha256Hex(body)
}

// metadataSum is the SHA-256 the index states for the metadata file of the
// package file at path.
func (u *fakePyPIUpstream) metadataSum(path string) string { return u.sum(path + ".metadata") }

func (u *fakePyPIUpstream) serveIndex(w http.ResponseWriter, project string) {
	type file struct {
		name, url, sha, metadataSha, requires, yanked string
		metadata, gpg                                 bool
	}
	var files []file
	switch project {
	case "foo":
		files = []file{
			{name: "foo-1.0-py3-none-any.whl", url: u.files.URL + "/packages/aa/foo-1.0-py3-none-any.whl", requires: ">=3.8", metadata: true},
			{name: "foo-0.9.tar.gz", url: u.files.URL + "/packages/aa/foo-0.9.tar.gz", yanked: "broken"},
			{name: "foo-0.8.tar.gz", url: u.index.URL + "/local/foo-0.8.tar.gz"},
		}
	case "bar":
		files = []file{{name: "bar-1.0.tar.gz", url: u.files.URL + "/packages/aa/bar-1.0.tar.gz"}}
	case "django":
		files = []file{{name: "django-4.0.tar.gz", url: u.files.URL + "/packages/aa/django-4.0.tar.gz"}}
		if u.conflate.Load() {
			files = append(files, file{name: "django-2fa-1.0.tar.gz", url: u.files.URL + "/packages/aa/django-2fa-1.0.tar.gz"})
		}
	case "django-2fa":
		files = []file{{name: "django-2fa-1.0.tar.gz", url: u.files.URL + "/packages/aa/django-2fa-1.0.tar.gz"}}
	}
	u.mu.Lock()
	for _, f := range u.extra {
		if f.project == project {
			files = append(files, file{name: f.name, url: f.url, gpg: f.gpg})
		}
	}
	u.mu.Unlock()
	for i := range files {
		parsed, _ := url.Parse(files[i].url)
		if !u.noHashes {
			files[i].sha, files[i].metadataSha = u.sum(parsed.Path), u.metadataSum(parsed.Path)
		}
	}
	if u.html {
		w.Header().Set("Content-Type", "text/html")
		var b strings.Builder
		b.WriteString("<!DOCTYPE html><html><body>\n")
		for _, f := range files {
			b.WriteString(`<a href="` + f.url + `#sha256=` + f.sha + `"`)
			if f.requires != "" {
				b.WriteString(` data-requires-python="&gt;=3.8"`)
			}
			if f.metadata {
				b.WriteString(` data-dist-info-metadata="sha256=` + f.metadataSha + `"`)
			}
			if f.yanked != "" {
				b.WriteString(` data-yanked="` + f.yanked + `"`)
			}
			if f.gpg {
				b.WriteString(` data-gpg-sig="true"`)
			}
			b.WriteString(">" + f.name + "</a><br/>\n")
		}
		b.WriteString("</body></html>")
		_, _ = w.Write([]byte(b.String()))
		return
	}
	var out []map[string]any
	for _, f := range files {
		e := map[string]any{"filename": f.name, "url": f.url, "hashes": map[string]any{"sha256": f.sha}}
		if f.requires != "" {
			e["requires-python"] = f.requires
		}
		if f.metadata {
			e["core-metadata"] = map[string]any{"sha256": f.metadataSha}
		}
		if f.yanked != "" {
			e["yanked"] = f.yanked
		}
		if f.gpg {
			e["gpg-sig"] = true
		}
		out = append(out, e)
	}
	w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
	_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]any{"api-version": "1.1"}, "name": project, "files": out})
}

func (u *fakePyPIUpstream) sawIndexAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.indexAuths...)
}

func (u *fakePyPIUpstream) sawFileAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.fileAuths...)
}

func (u *fakePyPIUpstream) totalHits() int32 { return u.indexHits.Load() + u.fileHits.Load() }

// pypiMirrorEnv is tenant t1 with two pypi mirrors of different upstreams and
// credentials.
type pypiMirrorEnv struct {
	deps     Deps
	store    *fakeRegistryStore
	resolver *registries.Resolver
	creds    *fakeUpstreamCreds
	a, b     *fakePyPIUpstream
	regA     registries.Registry
	regB     registries.Registry
}

func newPyPIMirrorEnv(t *testing.T) *pypiMirrorEnv {
	t.Helper()
	env := &pypiMirrorEnv{
		store: newFakeRegistryStore(),
		creds: &fakeUpstreamCreds{},
		a:     newFakePyPIUpstream(t, "a"),
		b:     newFakePyPIUpstream(t, "b"),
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
	env.regA = create(registries.Registry{TenantID: "t1", Ecosystem: registries.PyPI, Kind: registries.KindMirror, Slug: "mirror-a", DisplayName: "a", UpstreamURL: env.a.index.URL, UpstreamCredentialID: "cred-a"})
	env.regB = create(registries.Registry{TenantID: "t1", Ecosystem: registries.PyPI, Kind: registries.KindMirror, Slug: "mirror-b", DisplayName: "b", UpstreamURL: env.b.index.URL + "/", UpstreamCredentialID: "cred-b"})
	env.resolver = registries.NewResolver(env.store, registries.WithResolverTTL(time.Hour))

	reg := registry.NewManager()
	reg.Register(pypireg.New())
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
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
		BaseURL:              pypiPublicBase,
	}
	return env
}

func (e *pypiMirrorEnv) do(method, path, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.SetBasicAuth("x", "kurra_test")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	return rec
}

func (e *pypiMirrorEnv) get(path string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, path, "")
}

// fileRoutes returns the files-route paths (relative to the public base URL)
// of an index document, keyed by filename.
func fileRoutes(t *testing.T, body []byte) map[string]string {
	t.Helper()
	var doc struct {
		Files []struct{ Filename, URL string } `json:"files"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("invalid JSON %q: %v", body, err)
	}
	out := map[string]string{}
	for _, f := range doc.Files {
		out[f.Filename] = strings.TrimPrefix(f.URL, pypiPublicBase)
	}
	return out
}

// Two mirrors of one tenant fetch from their own upstream with their own
// credential (sent to the index host only), and share no cache entry.
func TestPypiMirrors_AreIndependent(t *testing.T) {
	env := newPyPIMirrorEnv(t)

	for _, tc := range []struct {
		slug string
		up   *fakePyPIUpstream
		auth string
	}{
		{"mirror-a", env.a, "Bearer secret-a"},
		{"mirror-b", env.b, "Bearer secret-b"},
	} {
		rec := env.get("/pypi/" + tc.slug + "/simple/foo/")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s index: status = %d, body = %s", tc.slug, rec.Code, rec.Body.String())
		}
		routes := fileRoutes(t, rec.Body.Bytes())
		filesHost := strings.TrimPrefix(tc.up.files.URL, "http://")
		if got, want := routes["foo-1.0-py3-none-any.whl"], "/pypi/"+tc.slug+"/files/foo/http/"+filesHost+"/packages/aa/foo-1.0-py3-none-any.whl"; got != want {
			t.Fatalf("%s wheel route = %q, want %q", tc.slug, got, want)
		}

		rec = env.get(routes["foo-1.0-py3-none-any.whl"])
		if want := "file-from-" + tc.up.name + ":/packages/aa/foo-1.0-py3-none-any.whl"; rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("%s file: status = %d, body = %q, want %q", tc.slug, rec.Code, rec.Body.String(), want)
		}
		for _, got := range tc.up.sawIndexAuth() {
			if got != tc.auth {
				t.Fatalf("%s index host saw Authorization %q, want only %q", tc.slug, got, tc.auth)
			}
		}
		for _, got := range tc.up.sawFileAuth() {
			if got != "" {
				t.Fatalf("%s: the credential reached the file host: %q", tc.slug, got)
			}
		}
	}

	// A repeat file fetch is a cache hit on each mirror's own entry, with no
	// request to either host.
	beforeA, beforeB := env.a.totalHits(), env.b.totalHits()
	for _, slug := range []string{"mirror-a", "mirror-b"} {
		filesHost := strings.TrimPrefix(map[string]*fakePyPIUpstream{"mirror-a": env.a, "mirror-b": env.b}[slug].files.URL, "http://")
		rec := env.get("/pypi/" + slug + "/files/foo/http/" + filesHost + "/packages/aa/foo-1.0-py3-none-any.whl")
		if want := "file-from-" + strings.TrimPrefix(slug, "mirror-") + ":"; rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), want) {
			t.Fatalf("%s cached file = %d %q, want bytes from its own upstream", slug, rec.Code, rec.Body.String())
		}
	}
	if env.a.totalHits() != beforeA || env.b.totalHits() != beforeB {
		t.Fatal("a cached file went back to its upstream")
	}
}

// The index cache is per registry: with upstream a gone, mirror-a never
// answers with mirror-b's copy of the same project.
func TestPypiMirrors_IndexCacheIsPerRegistry(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	env.get("/pypi/mirror-b/simple/foo/")
	env.a.index.Close()
	if rec := env.get("/pypi/mirror-a/simple/foo/"); rec.Code == http.StatusOK {
		t.Fatalf("mirror-a answered from another mirror's copy: %s", rec.Body.String())
	}
}

// A mirror stored blobs under its own registry prefix.
func TestPypiMirror_FilesAreStoredUnderTheRegistryPrefix(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	store := memstore.New()
	env.deps.Gateway = cache.New(env.deps.Registry, storagetest.Shared{Store: store})
	env.deps.Gateway.UpstreamCredentials = env.creds

	rec := env.get("/pypi/mirror-a/simple/foo/")
	route := fileRoutes(t, rec.Body.Bytes())["foo-1.0-py3-none-any.whl"]
	if rec := env.get(route); rec.Code != http.StatusOK {
		t.Fatalf("file: status = %d", rec.Code)
	}
	page, err := store.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 1 || !strings.HasSuffix(page.Objects[0].Key, "foo-1.0-py3-none-any.whl") {
		t.Fatalf("objects under the registry prefix = %v, want the one cached wheel", page.Objects)
	}
	if store.Len() != 1 {
		t.Fatalf("store holds %d objects, want only the one under the registry prefix", store.Len())
	}
}

// Bytes that miss the hash the project's index states for them are refused
// and not stored, for a package file and its metadata file, whether the
// upstream's index is JSON or HTML. The same upstream, once it serves what
// the index says, is cached.
func TestPypiMirror_BytesThatMissTheIndexHashAreRefused(t *testing.T) {
	const wheel = "foo-1.0-py3-none-any.whl"
	for _, html := range []bool{false, true} {
		for _, suffix := range []string{"", ".metadata"} {
			name := "json index"
			if html {
				name = "html index"
			}
			t.Run(name+" "+wheel+suffix, func(t *testing.T) {
				env := newPyPIMirrorEnv(t)
				env.a.html = html
				store := memstore.New()
				env.deps.Gateway = cache.New(env.deps.Registry, storagetest.Shared{Store: store})
				env.deps.Gateway.UpstreamCredentials = env.creds

				route := fileRoutes(t, env.get("/pypi/mirror-a/simple/foo/").Body.Bytes())[wheel] + suffix
				env.a.corrupt.Store(true)
				rec := env.get(route)
				if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "altered") {
					t.Fatalf("altered file: status = %d, body = %q, want 502 and none of its bytes", rec.Code, rec.Body.String())
				}
				if store.Len() != 0 {
					t.Fatalf("a file that failed its hash left %d object(s) in the store", store.Len())
				}

				env.a.corrupt.Store(false)
				if rec := env.get(route); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "altered") {
					t.Fatalf("genuine file: status = %d, body = %q", rec.Code, rec.Body.String())
				}
				if store.Len() != 1 {
					t.Fatalf("store holds %d objects after the genuine fetch, want 1", store.Len())
				}
			})
		}
	}
}

// A file the index lists without a hash has nothing to be held to and is
// fetched as before.
func TestPypiMirror_FileWithoutAHashInTheIndexIsServed(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	env.a.noHashes = true
	route := fileRoutes(t, env.get("/pypi/mirror-a/simple/foo/").Body.Bytes())["foo-0.9.tar.gz"]
	env.a.corrupt.Store(true)
	if rec := env.get(route); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestPypiMirror_RemovedMirrorIs404(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	rec := env.get("/pypi/mirror-a/simple/foo/")
	route := fileRoutes(t, rec.Body.Bytes())["foo-1.0-py3-none-any.whl"]
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	removed, err := env.store.Remove(context.Background(), "t1", env.regA.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(removed)

	before := env.a.totalHits()
	for _, path := range []string{"/pypi/mirror-a/simple/foo/", route} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.totalHits() != before {
		t.Fatal("a removed mirror still contacted its upstream")
	}
	if rec := env.get("/pypi/mirror-b/simple/foo/"); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// A mirror whose credential cannot be resolved fails closed: no anonymous
// request reaches its upstream.
func TestPypiMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	// The credential belongs to another tenant, as if the row pointed at it.
	env.creds.creds = map[string]upstreamcred.Resolved{}
	env.creds.put("t2", "cred-a", "bearer", "secret-a")

	filesHost := strings.TrimPrefix(env.a.files.URL, "http://")
	for _, path := range []string{
		"/pypi/mirror-a/simple/foo/",
		"/pypi/mirror-a/files/foo/http/" + filesHost + "/packages/aa/foo-1.0-py3-none-any.whl",
	} {
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 || env.b.totalHits() != 0 {
		t.Fatalf("upstreams contacted without the credential: a=%d b=%d", env.a.totalHits(), env.b.totalHits())
	}
}

// A mirror with no credential fetches anonymously.
func TestPypiMirror_NoCredentialIsAnonymous(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	up := newFakePyPIUpstream(t, "open")
	anon := registries.Registry{TenantID: "t1", Ecosystem: registries.PyPI, Kind: registries.KindMirror, Slug: "open", DisplayName: "open", UpstreamURL: up.index.URL}
	if _, err := env.store.Create(context.Background(), anon); err != nil {
		t.Fatal(err)
	}
	rec := env.get("/pypi/open/simple/foo/")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := env.get(fileRoutes(t, rec.Body.Bytes())["foo-1.0-py3-none-any.whl"]); rec.Code != http.StatusOK {
		t.Fatalf("file: status = %d", rec.Code)
	}
	for _, a := range append(up.sawIndexAuth(), up.sawFileAuth()...) {
		if a != "" {
			t.Fatalf("anonymous mirror sent Authorization %q", a)
		}
	}
}

// Writes to a mirror stay refused.
func TestPypiMirror_UploadIs405(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	deps := env.deps
	tokens := newFakeTokenStore()
	tokens.tokens["tok-admin"] = auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), UserID: "u"}
	deps.Tokens = tokens
	deps.PermissionResolver = NewPermissionResolver(rbactest.NewStore(), nil)

	req := httptest.NewRequest(http.MethodPost, "/pypi/mirror-a/legacy/", nil)
	req.SetBasicAuth("x", "tok-admin")
	rec := httptest.NewRecorder()
	NewRouter(deps).ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405 (body: %s)", rec.Code, rec.Body.String())
	}
	if env.a.totalHits() != 0 {
		t.Fatal("an upload reached the upstream")
	}
}

// The index is answered in the representation Accept selects, whichever the
// upstream offers.
func TestPypiMirror_IndexNegotiation(t *testing.T) {
	const (
		jsonType   = "application/vnd.pypi.simple.v1+json"
		htmlV1Type = "application/vnd.pypi.simple.v1+html"
		htmlType   = "text/html; charset=utf-8"
	)
	pipAccept := "application/vnd.pypi.simple.v1+json, application/vnd.pypi.simple.v1+html;q=0.1, text/html;q=0.01"
	for _, upstreamHTML := range []bool{false, true} {
		for _, tc := range []struct {
			accept string
			want   string // response content type, "" for 406
		}{
			{"", jsonType},
			{"*/*", jsonType},
			{pipAccept, jsonType},
			{"application/vnd.pypi.simple.v1+json", jsonType},
			{"text/html", htmlType},
			{"text/html, */*;q=0.1", htmlType},
			{"application/vnd.pypi.simple.v1+html", htmlV1Type},
			{"application/vnd.pypi.simple.v1+json;q=0.1, text/html;q=0.9", htmlType},
			{"application/json", ""},
			{"application/vnd.pypi.simple.v1+json;q=0", ""},
		} {
			name := tc.accept
			if upstreamHTML {
				name = "html upstream: " + name
			}
			t.Run(name, func(t *testing.T) {
				env := newPyPIMirrorEnv(t)
				env.a.html = upstreamHTML
				before := env.a.totalHits()
				rec := env.do(http.MethodGet, "/pypi/mirror-a/simple/foo/", tc.accept)
				if rec.Header().Get("Vary") != "Accept" {
					t.Fatalf("Vary = %q, want Accept", rec.Header().Get("Vary"))
				}
				if tc.want == "" {
					if rec.Code != http.StatusNotAcceptable {
						t.Fatalf("status = %d, want 406", rec.Code)
					}
					if env.a.totalHits() != before {
						t.Fatal("a 406 reached the upstream")
					}
					return
				}
				if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != tc.want {
					t.Fatalf("status = %d, Content-Type = %q, want 200 %q (body: %s)", rec.Code, rec.Header().Get("Content-Type"), tc.want, rec.Body.String())
				}

				filesHost := strings.TrimPrefix(env.a.files.URL, "http://")
				wheel := pypiPublicBase + "/pypi/mirror-a/files/foo/http/" + filesHost + "/packages/aa/foo-1.0-py3-none-any.whl"
				wheelSum := env.a.sum("/packages/aa/foo-1.0-py3-none-any.whl")
				metadataSum := env.a.metadataSum("/packages/aa/foo-1.0-py3-none-any.whl")
				body := rec.Body.String()
				if strings.HasPrefix(tc.want, "application/vnd.pypi.simple.v1+json") {
					var doc struct {
						Files []map[string]any `json:"files"`
					}
					if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
						t.Fatalf("invalid JSON: %v", err)
					}
					if len(doc.Files) != 3 {
						t.Fatalf("files = %v", doc.Files)
					}
					whl := doc.Files[0]
					if whl["url"] != wheel || whl["requires-python"] != ">=3.8" || whl["hashes"].(map[string]any)["sha256"] != wheelSum {
						t.Fatalf("wheel = %v", whl)
					}
					if cm, ok := whl["core-metadata"].(map[string]any); !ok || cm["sha256"] != metadataSum {
						t.Fatalf("core-metadata = %v", whl["core-metadata"])
					}
					if doc.Files[1]["yanked"] != "broken" {
						t.Fatalf("yanked = %v", doc.Files[1]["yanked"])
					}
					return
				}
				for _, want := range []string{
					`href="` + wheel + `#sha256=` + wheelSum + `"`,
					`data-requires-python="&gt;=3.8"`,
					`data-core-metadata="sha256=` + metadataSum + `"`,
					`data-yanked="broken"`,
				} {
					if !strings.Contains(body, want) {
						t.Fatalf("HTML lacks %s:\n%s", want, body)
					}
				}
				if strings.Contains(body, env.a.files.URL) {
					t.Fatalf("HTML still points at the upstream:\n%s", body)
				}
			})
		}
	}
}

// Files on another host than the index are fetched from that host, and the
// route refuses hosts the project's own index does not name.
func TestPypiMirror_FileHosts(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	other := newFakePyPIUpstream(t, "other")

	rec := env.get("/pypi/mirror-a/simple/foo/")
	routes := fileRoutes(t, rec.Body.Bytes())

	// A file the index lists on its second host.
	if rec := env.get(routes["foo-1.0-py3-none-any.whl"]); rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "file-from-a:") {
		t.Fatalf("second-host file: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	// A file on the index host itself needs no index lookup.
	indexHitsBefore := env.a.indexHits.Load()
	if rec := env.get(routes["foo-0.8.tar.gz"]); rec.Code != http.StatusOK || rec.Body.String() != "local-file-from-a" {
		t.Fatalf("index-host file: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if env.a.indexHits.Load() != indexHitsBefore {
		t.Fatal("a file on the upstream's own host needed an index request")
	}

	// A host the index does not name is not contacted.
	otherHost := strings.TrimPrefix(other.files.URL, "http://")
	if rec := env.get("/pypi/mirror-a/files/foo/http/" + otherHost + "/packages/aa/foo-1.0-py3-none-any.whl"); rec.Code != http.StatusNotFound {
		t.Fatalf("unlisted host: status = %d, want 404", rec.Code)
	}
	// Neither does a different scheme for a listed host.
	filesHost := strings.TrimPrefix(env.a.files.URL, "http://")
	before := env.a.fileHits.Load()
	if rec := env.get("/pypi/mirror-a/files/foo/https/" + filesHost + "/packages/aa/foo-0.9.tar.gz"); rec.Code != http.StatusNotFound {
		t.Fatalf("other scheme: status = %d, want 404", rec.Code)
	}
	if other.totalHits() != 0 || env.a.fileHits.Load() != before {
		t.Fatal("a host the index does not name was contacted")
	}

	// Routes that are not "<http|https>/<host>/<path>" are not served.
	for _, bad := range []string{
		"/pypi/mirror-a/files/foo/ftp/" + filesHost + "/packages/aa/foo-0.9.tar.gz",
		"/pypi/mirror-a/files/foo/http/not%20a%20host/packages/aa/foo-0.9.tar.gz",
		"/pypi/mirror-a/files/foo/http/user@" + filesHost + "/packages/aa/foo-0.9.tar.gz",
		"/pypi/mirror-a/files/foo/http/" + filesHost,
		"/pypi/mirror-a/files/foo/packages/aa/foo-0.9.tar.gz",
	} {
		if rec := env.get(bad); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", bad, rec.Code)
		}
	}
}

// An unavailable index is not mistaken for a host the index does not name.
func TestPypiMirror_FileHostLookupFailureIs502(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	routes := fileRoutes(t, env.get("/pypi/mirror-a/simple/foo/").Body.Bytes())
	// A fresh gateway has no stale copy to fall back on.
	env.deps.Gateway = cache.New(env.deps.Registry, storagetest.Shared{Store: memstore.New()})
	env.deps.Gateway.UpstreamCredentials = env.creds
	env.a.index.Close()

	rec := env.get(routes["foo-1.0-py3-none-any.whl"])
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body: %s)", rec.Code, rec.Body.String())
	}
}

// .metadata files (PEP 658) are proxied like the files they describe.
func TestPypiMirror_MetadataFile(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	routes := fileRoutes(t, env.get("/pypi/mirror-a/simple/foo/").Body.Bytes())
	rec := env.get(routes["foo-1.0-py3-none-any.whl"] + ".metadata")
	if rec.Code != http.StatusOK || rec.Body.String() != "metadata-from-a" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	env.a.mu.Lock()
	last := env.a.filePaths[len(env.a.filePaths)-1]
	env.a.mu.Unlock()
	if last != "/packages/aa/foo-1.0-py3-none-any.whl.metadata" {
		t.Fatalf("upstream path = %q", last)
	}
}

// The project in the path must be the project of the file name.
func TestPypiMirror_FileRouteBindsProjectToFilename(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	filesHost := strings.TrimPrefix(env.a.files.URL, "http://")
	before := env.a.totalHits()
	for _, path := range []string{
		// bar's file under foo's name.
		"/pypi/mirror-a/files/foo/http/" + filesHost + "/packages/aa/bar-1.0.tar.gz",
		"/pypi/mirror-a/files/foo/http/" + filesHost + "/packages/aa/bar-1.0.tar.gz.asc",
		"/pypi/mirror-a/files/foo/http/" + filesHost + "/packages/aa/bar-1.0-py3-none-any.whl.metadata",
		// Not a distribution file name at all.
		"/pypi/mirror-a/files/foo/http/" + filesHost + "/packages/aa/notes.txt",
		"/pypi/mirror-a/files/foo/http/" + filesHost + "/packages/aa/",
	} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.totalHits() != before {
		t.Fatal("a mismatched file reached the upstream")
	}
	// Its own name works.
	if rec := env.get("/pypi/mirror-a/files/bar/http/" + filesHost + "/packages/aa/bar-1.0.tar.gz"); rec.Code != http.StatusOK {
		t.Fatalf("bar under its own name: status = %d", rec.Code)
	}
}

// With the upstream down, a name that is not denied is still served from the
// last good copy.
func TestPypiMirror_ServesStaleWhenUpstreamDown(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	if rec := env.get("/pypi/mirror-a/simple/foo/"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.index.Close()

	rec := env.get("/pypi/mirror-a/simple/foo/")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("status = %d, X-Kurra-Stale = %q, want a stale 200", rec.Code, rec.Header().Get("X-Kurra-Stale"))
	}
	if !strings.Contains(rec.Body.String(), "/pypi/mirror-a/files/foo/") {
		t.Fatalf("stale body not rewritten: %s", rec.Body.String())
	}
}

// A page the upstream sends that cannot be parsed is a 502, never the raw body.
func TestPypiMirror_UnparseableIndexIs502(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
		_, _ = w.Write([]byte(`{"files": [`))
	}))
	defer bad.Close()
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.PyPI, Kind: registries.KindMirror, Slug: "bad", DisplayName: "bad", UpstreamURL: bad.URL}); err != nil {
		t.Fatal(err)
	}
	rec := env.get("/pypi/bad/simple/foo/")
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "files") {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

// A file URL that cannot be served through the files route is dropped from
// the index instead of being left pointing at the upstream.
func TestPypiMirror_UnroutableFileURLsAreDropped(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	odd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
		_, _ = w.Write([]byte(`{"files":[
			{"filename":"foo-1.0.tar.gz","url":"https://user:pw@files.example/foo-1.0.tar.gz","hashes":{}},
			{"filename":"foo-1.1.tar.gz","url":"ftp://files.example/foo-1.1.tar.gz","hashes":{}},
			{"filename":"foo-1.2.tar.gz","url":"https://files.example/","hashes":{}},
			{"filename":"foo-1.3.tar.gz","url":"https://files.example/foo-1.3.tar.gz","hashes":{},"provenance":"https://files.example/prov"}
		]}`))
	}))
	defer odd.Close()
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: registries.PyPI, Kind: registries.KindMirror, Slug: "odd", DisplayName: "odd", UpstreamURL: odd.URL}); err != nil {
		t.Fatal(err)
	}
	rec := env.get("/pypi/odd/simple/foo/")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	routes := fileRoutes(t, rec.Body.Bytes())
	// The ftp link and the one without a path are dropped; the userinfo of
	// the first is not carried.
	if len(routes) != 2 || routes["foo-1.0.tar.gz"] != "/pypi/odd/files/foo/https/files.example/foo-1.0.tar.gz" || routes["foo-1.3.tar.gz"] != "/pypi/odd/files/foo/https/files.example/foo-1.3.tar.gz" {
		t.Fatalf("routes = %v, want foo-1.0.tar.gz and foo-1.3.tar.gz", routes)
	}
	if strings.Contains(rec.Body.String(), "provenance") || strings.Contains(rec.Body.String(), "pw@") {
		t.Fatalf("body leaks upstream links: %s", rec.Body.String())
	}
}

func TestPypiMirrorFileURL(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"https://files.pythonhosted.org/packages/ab/cd/x-1.0.whl", "https://k/pypi/s/files/x/https/files.pythonhosted.org/packages/ab/cd/x-1.0.whl"},
		{"HTTPS://Files.Example:8443/a/b%2Bc.whl?token=1", "https://k/pypi/s/files/x/https/files.example:8443/a/b%2Bc.whl"},
		{"https://files.example/", ""},
		{"https://files.example", ""},
		{"https://[::1]/a.whl", ""},
		{"file:///etc/passwd", ""},
	} {
		u, err := url.Parse(tc.in)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := pypiMirrorFileURL("https://k/pypi/s", "x", u)
		if (tc.want == "") == ok || got != tc.want {
			t.Errorf("pypiMirrorFileURL(%q) = %q, %v, want %q", tc.in, got, ok, tc.want)
		}
	}
}
