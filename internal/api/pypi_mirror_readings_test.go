package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// nameBlocklist blocks every version of the names in blocked and records
// each artifact it is asked about.
type nameBlocklist struct {
	blocked map[string]bool
	mu      sync.Mutex
	asked   []registry.Artifact
}

func (b *nameBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	b.asked = append(b.asked, art)
	b.mu.Unlock()
	if b.blocked[art.Name] {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func (b *nameBlocklist) askedFor(name string) []registry.Artifact {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []registry.Artifact
	for _, a := range b.asked {
		if a.Name == name {
			out = append(out, a)
		}
	}
	return out
}

// namedReputation blocks the names in block, and fails for every name when
// err is set.
type namedReputation struct {
	block map[string]bool
	err   error
}

func (r namedReputation) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if r.err != nil {
		return policy.Verdict{}, r.err
	}
	if r.block[art.Name] {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"looks like a squat"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// withStore gives the env a fresh gateway over a store it can inspect.
func (e *pypiMirrorEnv) withStore() *memstore.Store {
	store := memstore.New()
	e.deps.Gateway = cache.New(storagetest.Shared{Store: store})
	e.deps.Gateway.UpstreamCredentials = e.creds
	return store
}

// fileRoute is the files route of mirror-a for the file at filePath (with its
// leading "/") on the upstream's files host, under project.
func (e *pypiMirrorEnv) fileRoute(project, filePath string) string {
	return "/pypi/mirror-a/files/" + project + "/http/" + strings.TrimPrefix(e.a.files.URL, "http://") + filePath
}

// A file name that reads as two projects ("django-2fa-1.0.tar.gz" is django
// at "2fa" or django-2fa at "1.0") is served only under the project whose own
// index lists the file.
func TestPypiMirror_AliasProjectOfAnotherProjectsFileIs404(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	store := env.withStore()
	const file = "/packages/aa/django-2fa-1.0.tar.gz"

	rec := env.get(env.fileRoute("django-2fa", file))
	if rec.Code != http.StatusOK || rec.Body.String() != "file-from-a:"+file {
		t.Fatalf("own project: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	hits, stored := env.a.fileHits.Load(), store.Len()

	if rec := env.get(env.fileRoute("django", file)); rec.Code != http.StatusNotFound {
		t.Fatalf("alias project: status = %d, want 404 (body: %q)", rec.Code, rec.Body.String())
	}
	if env.a.fileHits.Load() != hits {
		t.Error("the files host was contacted for the alias")
	}
	if store.Len() != stored {
		t.Errorf("the alias left %d object(s) in the store", store.Len()-stored)
	}
}

// An upstream that lists the file under both projects is over-trusted only as
// far as the controls: both readings are judged, and then it is served.
func TestPypiMirror_FileListedUnderBothProjectsIsServedUnderEither(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	env.withStore()
	env.a.conflate.Store(true)
	const file = "/packages/aa/django-2fa-1.0.tar.gz"
	for _, project := range []string{"django", "django-2fa"} {
		if rec := env.get(env.fileRoute(project, file)); rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, body = %q", project, rec.Code, rec.Body.String())
		}
	}
}

// Every project the file name can mean is judged by the blocklist and the
// reputation check, whichever one the path names, before any lookup that
// could answer 404.
func TestPypiMirror_EveryReadingIsJudgedByTheBlocklistAndReputation(t *testing.T) {
	const file = "/packages/aa/django-2fa-1.0.tar.gz"
	tests := []struct {
		name  string
		setup func(*cache.Gateway, *nameBlocklist)
		code  int
	}{
		{"blocklist: the other reading", func(g *cache.Gateway, b *nameBlocklist) { b.blocked["django-2fa"] = true }, http.StatusUnavailableForLegalReasons},
		{"reputation: the other reading", func(g *cache.Gateway, _ *nameBlocklist) {
			g.Reputation = namedReputation{block: map[string]bool{"django-2fa": true}}
		}, http.StatusForbidden},
		{"reputation: a failing check", func(g *cache.Gateway, _ *nameBlocklist) {
			g.Reputation = namedReputation{err: errors.New("detector down")}
		}, http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newPyPIMirrorEnv(t)
			env.withStore()
			list := &nameBlocklist{blocked: map[string]bool{}}
			env.deps.Gateway.Blocklist = list
			tc.setup(env.deps.Gateway, list)

			if rec := env.get(env.fileRoute("django", file)); rec.Code != tc.code {
				t.Fatalf("under django: status = %d, want %d (body: %q)", rec.Code, tc.code, rec.Body.String())
			}
			if env.a.totalHits() != 0 {
				t.Errorf("the upstream was contacted %d time(s) before the refusal", env.a.totalHits())
			}
		})
	}

	t.Run("blocklist: each reading at its own version", func(t *testing.T) {
		env := newPyPIMirrorEnv(t)
		env.withStore()
		list := &nameBlocklist{blocked: map[string]bool{"django": true}}
		env.deps.Gateway.Blocklist = list

		if rec := env.get(env.fileRoute("django-2fa", file)); rec.Code != http.StatusUnavailableForLegalReasons {
			t.Fatalf("under django-2fa: status = %d, want 451 (body: %q)", rec.Code, rec.Body.String())
		}
		for name, want := range map[string]string{"django": "2fa"} {
			arts := list.askedFor(name)
			if len(arts) == 0 {
				t.Fatalf("the blocklist was never asked about %s", name)
			}
			if got, ok := fileversion.PyPI(arts[0].Name, arts[0].Path); !ok || got != want {
				t.Errorf("%s was judged at version %q (%v), want %q", name, got, ok, want)
			}
		}
	})

	t.Run("the requested project is judged too", func(t *testing.T) {
		env := newPyPIMirrorEnv(t)
		env.withStore()
		env.deps.Gateway.Blocklist = &nameBlocklist{blocked: map[string]bool{"django-2fa": true}}
		if rec := env.get(env.fileRoute("django-2fa", file)); rec.Code != http.StatusUnavailableForLegalReasons {
			t.Fatalf("under its own name: status = %d, want 451", rec.Code)
		}
	})
}

// A file name with more readings than any real one is not served.
func TestPypiMirror_FileNameWithTooManyReadingsIs404(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	env.withStore()
	rec := env.get(env.fileRoute("a", "/packages/aa/a-1-1-1-1-1-1-1-1-1.tar.gz"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if env.a.totalHits() != 0 {
		t.Error("the upstream was contacted")
	}
}

// The file's spelling is not cleaned: a form the project's index does not
// list is refused before the file host is contacted, so it can neither skip
// the index digest nor store unverified bytes. The upstream here is one that
// would serve every one of them.
func TestPypiMirror_UnlistedSpellingsOfAFileAreRefused(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	env.a.noHashes = true // no digest to catch the bytes: only the listing refuses
	store := env.withStore()
	canonical := env.fileRoute("foo", "/packages/aa/foo-0.9.tar.gz")
	if got := fileRoutes(t, env.get("/pypi/mirror-a/simple/foo/").Body.Bytes())["foo-0.9.tar.gz"]; got != canonical {
		t.Fatalf("route = %q, want %q", got, canonical)
	}
	// The files host serves the doubled form, as most CDNs do.
	if body, ok := env.a.fileBody("//packages/aa/foo-0.9.tar.gz"); !ok || body == "" {
		t.Fatal("the fake upstream does not serve the doubled path")
	}

	hits := env.a.fileHits.Load()
	for name, route := range map[string]string{
		"double slash in the path":   strings.Replace(canonical, "/packages/aa/", "//packages/aa/", 1),
		"double slash after project": strings.Replace(canonical, "/files/foo/http/", "/files/foo//http/", 1),
		"trailing slash":             canonical + "/",
		"dot segment":                strings.Replace(canonical, "/packages/aa/", "/packages/./aa/", 1),
		"parameter segment":          strings.Replace(canonical, "/packages/aa/", "/packages/;x/aa/", 1),
		"backslash":                  strings.Replace(canonical, "/packages/aa/", "/packages/aa%5c/", 1),
		"other directory":            strings.Replace(canonical, "/packages/aa/", "/packages/bb/", 1),
	} {
		if rec := env.get(route); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404 (body: %q)", name, rec.Code, rec.Body.String())
		}
	}
	// An encoded dot-dot never reaches the route.
	if rec := env.get(strings.Replace(canonical, "/packages/aa/", "/packages/%2e%2e/aa/", 1)); rec.Code != http.StatusBadRequest {
		t.Errorf("encoded dot-dot: status = %d, want 400", rec.Code)
	}
	if env.a.fileHits.Load() != hits {
		t.Errorf("the files host was contacted %d time(s) for a spelling the index does not list", env.a.fileHits.Load()-hits)
	}
	if store.Len() != 0 {
		t.Errorf("%d object(s) were stored", store.Len())
	}

	// The listed spelling still works.
	if rec := env.get(canonical); rec.Code != http.StatusOK {
		t.Fatalf("listed spelling: status = %d", rec.Code)
	}
}

// An index that lists a file at a path with an empty segment is believed: the
// file is held to its own entry.
func TestPypiMirror_ListedDoubleSlashPathIsServed(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	env.withStore()
	env.a.addFile(pypiExtraFile{project: "foo", name: "foo-3.0.tar.gz", url: env.a.files.URL + "//packages/zz/foo-3.0.tar.gz"})
	route := fileRoutes(t, env.get("/pypi/mirror-a/simple/foo/").Body.Bytes())["foo-3.0.tar.gz"]
	if !strings.Contains(route, "//packages/zz/") {
		t.Fatalf("route = %q, want the doubled slash carried", route)
	}
	// The collapsed form is not what the index lists.
	if rec := env.get(env.fileRoute("foo", "/packages/zz/foo-3.0.tar.gz")); rec.Code != http.StatusNotFound {
		t.Fatalf("the collapsed form of a listed doubled path: status = %d, want 404", rec.Code)
	}
	rec := env.get(route)
	if rec.Code != http.StatusOK || rec.Body.String() != "file-from-a://packages/zz/foo-3.0.tar.gz" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

func TestPypiMirrorFileName(t *testing.T) {
	for _, tc := range []struct {
		path string
		want string
		ok   bool
	}{
		{"https/files.example.org/packages/aa/foo-1.0.tar.gz", "foo-1.0.tar.gz", true},
		{"http/127.0.0.1:8080/foo-1.0.tar.gz", "foo-1.0.tar.gz", true},
		{"https/files.example.org//packages/foo-1.0.tar.gz", "foo-1.0.tar.gz", true}, // the index decides
		{"/https/files.example.org/packages/foo-1.0.tar.gz", "", false},
		{"https/Files.example.org/packages/foo-1.0.tar.gz", "", false},
		{"ftp/files.example.org/packages/foo-1.0.tar.gz", "", false},
		{"https/files.example.org/packages/./foo-1.0.tar.gz", "", false},
		{"https/files.example.org/packages/../foo-1.0.tar.gz", "", false},
		{"https/files.example.org", "", false},
		{"https/files.example.org/", "", false},
		{"https/not a host/foo-1.0.tar.gz", "", false},
	} {
		got, ok := pypiMirrorFileName(tc.path)
		if got != tc.want || ok != tc.ok {
			t.Errorf("pypiMirrorFileName(%q) = (%q, %v), want (%q, %v)", tc.path, got, ok, tc.want, tc.ok)
		}
	}
}

// A file on the upstream's own host is fetched, with the credential, only
// when the index lists it.
func TestPypiMirror_UnlistedPathOnTheIndexHostIs404(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	env.withStore()
	indexHost := strings.TrimPrefix(env.a.index.URL, "http://")
	routes := fileRoutes(t, env.get("/pypi/mirror-a/simple/foo/").Body.Bytes())

	before := len(env.a.sawFileAuth())
	hits := env.a.fileHits.Load()
	if rec := env.get("/pypi/mirror-a/files/foo/http/" + indexHost + "/local/foo-0.1.tar.gz"); rec.Code != http.StatusNotFound {
		t.Fatalf("unlisted path on the index host: status = %d, want 404", rec.Code)
	}
	if env.a.fileHits.Load() != hits || len(env.a.sawFileAuth()) != before {
		t.Error("the index host was asked for a file its index does not list")
	}

	indexHits := env.a.indexHits.Load()
	if rec := env.get(routes["foo-0.8.tar.gz"]); rec.Code != http.StatusOK || rec.Body.String() != "local-file-from-a" {
		t.Fatalf("listed path on the index host: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if env.a.indexHits.Load() != indexHits {
		t.Error("a listed file needed an index request")
	}
}

// A .metadata file is served when its entry advertises core metadata, an
// .asc when it states gpg-sig.
func TestPypiMirror_MetadataAndSignatureSiblingsNeedAdvertising(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	env.withStore()
	env.a.addFile(pypiExtraFile{project: "foo", name: "foo-5.0.tar.gz", url: env.a.files.URL + "/packages/aa/foo-5.0.tar.gz", gpg: true})
	for _, tc := range []struct {
		file string
		want int
	}{
		{"foo-1.0-py3-none-any.whl.metadata", http.StatusOK}, // advertised
		{"foo-0.9.tar.gz.metadata", http.StatusNotFound},     // not advertised
		{"foo-5.0.tar.gz.asc", http.StatusOK},                // gpg-sig
		{"foo-0.9.tar.gz.asc", http.StatusNotFound},          // not stated
		{"foo-1.0-py3-none-any.whl.asc", http.StatusNotFound},
		{"foo-5.0.tar.gz.metadata", http.StatusNotFound},
	} {
		hits := env.a.fileHits.Load()
		rec := env.get(env.fileRoute("foo", "/packages/aa/"+tc.file))
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.file, rec.Code, tc.want)
		}
		if tc.want == http.StatusNotFound && env.a.fileHits.Load() != hits {
			t.Errorf("%s: the files host was contacted", tc.file)
		}
	}
}

// A project whose upstream index is missing has no files: 404, not 502.
func TestPypiMirror_FileOfAProjectWithoutAnIndexIs404(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	env.withStore()
	rec := env.get(env.fileRoute("baz", "/packages/aa/baz-1.0.tar.gz"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body: %q)", rec.Code, rec.Body.String())
	}
	if env.a.fileHits.Load() != 0 {
		t.Error("the files host was contacted")
	}
}

// A file whose version its name does not state is not served: it would skip
// every control that judges a version. The types that do state one are.
func TestPypiMirror_FileWithoutAReadableVersionIs404(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	env.withStore()
	for _, name := range []string{"foo-1.0.exe", "foo-1.0.win-amd64-py3.8.exe", "foo-1.0.msi", "foo-1.0.rpm", "foo-1.0.dmg"} {
		env.a.addFile(pypiExtraFile{project: "foo", name: name, url: env.a.files.URL + "/packages/aa/" + name})
		if rec := env.get(env.fileRoute("foo", "/packages/aa/"+name)); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", name, rec.Code)
		}
	}
	if env.a.fileHits.Load() != 0 {
		t.Error("the files host was contacted for a file without a readable version")
	}

	for _, name := range []string{"foo-1.0-py3.egg", "foo-1.0.tgz", "foo-1.0.tar.xz"} {
		env.a.addFile(pypiExtraFile{project: "foo", name: name, url: env.a.files.URL + "/packages/aa/" + name})
		if rec := env.get(env.fileRoute("foo", "/packages/aa/"+name)); rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", name, rec.Code)
		}
	}
}

// The in-memory copy of an index may predate a release: a file it does not
// list is looked for once in the live index before it is refused.
func TestPypiMirror_StaleIndexCopyDoesNotRefuseANewFile(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	store := env.withStore()
	env.get("/pypi/mirror-a/simple/foo/") // the copy

	// A listed file already costs the origin check's index request.
	before := env.a.indexHits.Load()
	if rec := env.get(env.fileRoute("foo", "/packages/aa/foo-0.9.tar.gz")); rec.Code != http.StatusOK {
		t.Fatalf("listed file: status = %d", rec.Code)
	}
	baseline := env.a.indexHits.Load() - before

	env.a.addFile(pypiExtraFile{project: "foo", name: "foo-3.0.tar.gz", url: env.a.files.URL + "/packages/aa/foo-3.0.tar.gz"})
	before = env.a.indexHits.Load()
	if rec := env.get(env.fileRoute("foo", "/packages/aa/foo-3.0.tar.gz")); rec.Code != http.StatusOK {
		t.Fatalf("new release: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if got := env.a.indexHits.Load() - before; got != baseline+1 {
		t.Errorf("index requests for the new release = %d, want one more than a listed file's %d", got, baseline)
	}

	before = env.a.indexHits.Load()
	if rec := env.get(env.fileRoute("foo", "/packages/aa/foo-4.0.tar.gz")); rec.Code != http.StatusNotFound {
		t.Fatalf("unlisted file: status = %d, want 404", rec.Code)
	}
	if got := env.a.indexHits.Load() - before; got != 1 {
		t.Errorf("index requests for an unlisted file = %d, want 1", got)
	}
	if store.Len() != 2 {
		t.Errorf("store holds %d objects, want only the two listed files", store.Len())
	}
}

// The blocked project's sdist must not be obtainable under the alias project,
// even from an upstream that answers every path.
func TestPypiMirror_AliasNameOfBlockedProjectIsRefused(t *testing.T) {
	env := newPyPIMirrorEnv(t)
	list := &nameBlocklist{blocked: map[string]bool{"django-2fa": true}}
	gw := cache.New(storagetest.Shared{Store: memstore.New()})
	gw.UpstreamCredentials = env.creds
	gw.Blocklist = list
	env.deps.Gateway = gw

	// A same-host upstream that answers every path, the index included.
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("sdist-bytes"))
	}))
	t.Cleanup(up.Close)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.PyPI, Kind: registries.KindMirror, Slug: "mirror-c", DisplayName: "c", UpstreamURL: up.URL}); err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(up.URL, "http://")
	route := func(project string) string {
		return "/pypi/mirror-c/files/" + project + "/http/" + host + "/packages/aa/django-2fa-1.0.tar.gz"
	}

	for _, project := range []string{"django-2fa", "django"} {
		if rec := env.get(route(project)); rec.Code != http.StatusForbidden && rec.Code != http.StatusUnavailableForLegalReasons {
			t.Fatalf("django-2fa is blocked, but its sdist fetched under %s: status = %d, want 403/451", project, rec.Code)
		}
	}
}

// A path with an extra "/" cannot skip the index digest check.
func TestPypiMirror_DoubleSlashPathCannotSkipTheIndexDigest(t *testing.T) {
	const wheel = "foo-1.0-py3-none-any.whl"
	env := newPyPIMirrorEnv(t)
	// An upstream files host that collapses "//" as most CDNs do and serves
	// bytes that never match the index hash.
	var seen []string
	var mu sync.Mutex
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path)
		mu.Unlock()
		if strings.HasPrefix(path.Clean(r.URL.Path), "/packages/") {
			_, _ = w.Write([]byte("altered-bytes"))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(files.Close)
	env.a.files = files

	route := fileRoutes(t, env.get("/pypi/mirror-a/simple/foo/").Body.Bytes())[wheel]
	if route == "" {
		t.Fatal("no route for the wheel")
	}
	if rec := env.get(route); rec.Code == http.StatusOK {
		t.Fatalf("control failed: altered bytes served on the normal path (status %d)", rec.Code)
	}

	doubled := strings.Replace(route, "/packages/aa/", "//packages/aa/", 1)
	if doubled == route {
		t.Fatalf("could not build the // route from %q", route)
	}
	mu.Lock()
	before := len(seen)
	mu.Unlock()
	rec := env.get(doubled)
	if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "altered") {
		t.Fatalf("bytes that miss the index hash were served through the // form: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != before {
		t.Errorf("the files host was asked for the unlisted // form: %v", seen[before:])
	}
}

func pypiConsoleContext() *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	return c
}

// The console download reads every project the file name can mean, as the
// wire does, when it asks whether a name is reserved.
func TestMirrorReservationDenied_PyPIReadsEveryReading(t *testing.T) {
	denier := &fakeMirrorDenier{}
	denier.setDenied("django-2fa")
	deps := Deps{MirrorDenier: denier}
	mirror := registries.Registry{TenantID: "t1", Ecosystem: ecosystem.PyPI, Kind: registries.KindMirror, Slug: "m", Addressing: registries.AddressingPath}
	principal := auth.Principal{TenantID: "t1"}

	for _, tc := range []struct {
		name, path string
		want       bool
	}{
		{"django", "https/h/packages/django-2fa-1.0.tar.gz", true},
		{"django-2fa", "https/h/packages/django-2fa-1.0.tar.gz", true},
		{"django", "https/h/packages/django-4.0.tar.gz", false},
		{"requests", "https/h/packages/requests-2.0-py3-none-any.whl", false},
	} {
		rec := catalog.Record{Ecosystem: "pypi", Name: tc.name, Path: tc.path}
		denied, failed := mirrorReservationDenied(pypiConsoleContext(), deps, principal, mirror, rec, nil)
		if failed || denied != tc.want {
			t.Errorf("%s %s: denied=%v failed=%v, want denied=%v", tc.name, tc.path, denied, failed, tc.want)
		}
	}
}

// The console download refuses what the files route would: a blocked reading
// of the file name, and a file without a readable version.
func TestMirrorDownload_PyPIFileIsJudgedLikeTheWire(t *testing.T) {
	const sdist = "https/files.example/packages/django-2fa-1.0.tar.gz"
	download := func(t *testing.T, name, path string, setup func(*cache.Gateway)) artifactDownloadResponse {
		t.Helper()
		deps, _, gw, _ := mirrorDownloadEnv(t, ecosystem.PyPI, "https://pypi.example", name, "1.0", path)
		setup(gw)
		code, body := mirrorDownload(t, deps, ecosystem.PyPI, name, "1.0", path)
		if code != http.StatusOK {
			t.Fatalf("status = %d", code)
		}
		return body
	}
	none := func(*cache.Gateway) {}

	if body := download(t, "django", sdist, none); body.Status != "ok" {
		t.Fatalf("control: unblocked file: %+v", body)
	}
	for name, setup := range map[string]func(*cache.Gateway){
		"blocklist": func(g *cache.Gateway) {
			g.Blocklist = &nameBlocklist{blocked: map[string]bool{"django-2fa": true}}
		},
		"reputation": func(g *cache.Gateway) {
			g.Reputation = namedReputation{block: map[string]bool{"django-2fa": true}}
		},
	} {
		if body := download(t, "django", sdist, setup); body.Status != "not_available" {
			t.Errorf("%s: a file whose other reading is blocked was handed a URL: %+v", name, body)
		}
	}
	if body := download(t, "foo", "https/files.example/packages/foo-1.0.exe", none); body.Status != "not_available" {
		t.Errorf("a file without a readable version was handed a URL: %+v", body)
	}
}
