package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

const nugetMirrorBase = "https://kurra.example.com"

// fakeNuGetUpstream is a NuGet v3 feed: a service index, a flat container, two
// registration hives (the second gzipped), and its search service on another
// host, as nuget.org has. It serves the packages newtonsoft.json 13.0.3,
// acme.secret 1.0.0 and other.pkg 2.0.0, tags package bytes with its name, and
// records what each host saw.
type fakeNuGetUpstream struct {
	name string
	id   string
	// feed holds the service index, the flat container and the registration
	// hives; search holds the search services; alt is a second host the flat
	// container can be advertised on.
	feed, search, alt *httptest.Server

	mu          sync.Mutex
	feedAuths   []string
	searchAuths []string
	altAuths    []string
	feedPaths   []string
	queries     []url.Values
	feedHits    atomic.Int32
	searchHits  atomic.Int32
	altHits     atomic.Int32
	// flatOnAlt advertises the flat container on the alt host.
	flatOnAlt atomic.Bool
	// noSemVer2 leaves the SemVer 2.0.0 registration hive out of the index.
	noSemVer2 atomic.Bool
	// indexBody, when set, replaces the service index document.
	indexBody atomic.Value
	// nupkg, when set ([]byte), is served as every package's content, and sigs,
	// when set (string), as the repository signatures document.
	nupkg atomic.Value
	sigs  atomic.Value
	// catalog serves each version's catalog entry, on a host of its own as
	// nuget.org's is not the registration's; its package hash is that of the
	// bytes served unless catalogHash (a base64 SHA-512) says otherwise, and
	// noCatalog makes it answer 404 as a feed without a catalog does.
	catalog     *httptest.Server
	catalogHash atomic.Value
	noCatalog   atomic.Bool
}

// packageBytes is what the flat container serves for a package.
func (u *fakeNuGetUpstream) packageBytes(id, version string) []byte {
	if b, ok := u.nupkg.Load().([]byte); ok {
		return b
	}
	return []byte(nugetPackageBytes(u.name, id, version))
}

func (u *fakeNuGetUpstream) catalogEntryURL(id, version string) string {
	return u.catalog.URL + "/" + id + "." + version + ".json"
}

var nugetFakePackages = map[string]string{"newtonsoft.json": "13.0.3", "acme.secret": "1.0.0", "other.pkg": "2.0.0"}

func nugetPackageBytes(upstream, id, version string) string {
	return "nupkg-from-" + upstream + ":" + id + "/" + version
}

func newFakeNuGetUpstream(t *testing.T, name string) *fakeNuGetUpstream {
	t.Helper()
	u := &fakeNuGetUpstream{name: name, id: strconv.FormatInt(fakeNuGetUpstreams.Add(1), 10)}
	flat := func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/flat/")
		parts := strings.Split(rest, "/")
		if parts[0] == nugetMultiID && len(parts) == 2 && parts[1] == "index.json" {
			_, _ = w.Write([]byte(`{"versions":["` + strings.Join(nugetMultiVersions, `","`) + `"]}`))
			return
		}
		version, ok := nugetFakePackages[parts[0]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		switch {
		case len(parts) == 2 && parts[1] == "index.json":
			_, _ = w.Write([]byte(`{"versions":["` + version + `"]}`))
		case len(parts) == 3 && parts[1] == version && parts[2] == parts[0]+"."+version+".nupkg":
			_, _ = w.Write(u.packageBytes(parts[0], version))
		case len(parts) == 3 && parts[1] == version && parts[2] == parts[0]+".nuspec":
			_, _ = w.Write([]byte("<package><id>" + parts[0] + "</id></package>"))
		default:
			http.NotFound(w, r)
		}
	}
	u.alt = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.altHits.Add(1)
		u.mu.Lock()
		u.altAuths = append(u.altAuths, r.Header.Get("Authorization"))
		u.mu.Unlock()
		flat(w, r)
	}))
	u.catalog = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for id, version := range nugetFakePackages {
			if u.noCatalog.Load() || r.URL.Path != "/"+id+"."+version+".json" {
				continue
			}
			hash, _ := u.catalogHash.Load().(string)
			if hash == "" {
				sum := sha512.Sum512(u.packageBytes(id, version))
				hash = base64.StdEncoding.EncodeToString(sum[:])
			}
			_, _ = w.Write([]byte(`{"id":"` + id + `","version":"` + version + `","packageHash":"` + hash + `","packageHashAlgorithm":"SHA512"}`))
			return
		}
		http.NotFound(w, r)
	}))
	u.search = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.searchHits.Add(1)
		u.mu.Lock()
		u.searchAuths = append(u.searchAuths, r.Header.Get("Authorization"))
		u.queries = append(u.queries, r.URL.Query())
		u.mu.Unlock()
		hive := u.feed.URL + "/reg1/"
		if r.URL.Query().Get("semVerLevel") == "2.0.0" {
			hive = u.feed.URL + "/reg2/"
		}
		switch r.URL.Path {
		case "/query":
			if r.URL.Query().Get("q") == "multi" {
				_, _ = w.Write([]byte(nugetMultiSearch(hive)))
				return
			}
			_, _ = w.Write([]byte(`{"totalHits":3,"data":[` +
				nugetSearchRow(hive, "Newtonsoft.Json", "13.0.3") + `,` +
				nugetSearchRow(hive, "Acme.Secret", "1.0.0") + `,` +
				nugetSearchRow(hive, "Other.Pkg", "2.0.0") + `]}`))
		case "/autocomplete":
			if id := r.URL.Query().Get("id"); id == nugetMultiID {
				_, _ = w.Write([]byte(`{"totalHits":3,"data":["` + strings.Join(nugetMultiVersions, `","`) + `"]}`))
				return
			} else if id != "" {
				_, _ = w.Write([]byte(`{"totalHits":1,"data":["` + nugetFakePackages[strings.ToLower(id)] + `"]}`))
				return
			}
			_, _ = w.Write([]byte(`{"totalHits":3,"data":["Newtonsoft.Json","Acme.Secret","Other.Pkg"]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	u.feed = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.feedHits.Add(1)
		u.mu.Lock()
		u.feedAuths = append(u.feedAuths, r.Header.Get("Authorization"))
		u.feedPaths = append(u.feedPaths, r.URL.Path)
		u.mu.Unlock()
		switch {
		case r.URL.Path == "/v3/index.json":
			if body, ok := u.indexBody.Load().(string); ok {
				_, _ = w.Write([]byte(body))
				return
			}
			_, _ = w.Write([]byte(u.serviceIndex()))
		case r.URL.Path == "/sigs/index.json":
			if body, ok := u.sigs.Load().(string); ok {
				_, _ = w.Write([]byte(body))
				return
			}
			http.NotFound(w, r)
		case strings.HasPrefix(r.URL.Path, "/flat/"):
			flat(w, r)
		case strings.HasPrefix(r.URL.Path, "/reg1/"), strings.HasPrefix(r.URL.Path, "/reg2/"):
			u.registration(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.feed.Close)
	t.Cleanup(u.search.Close)
	t.Cleanup(u.alt.Close)
	t.Cleanup(u.catalog.Close)
	return u
}

func nugetSearchRow(hive, id, version string) string {
	lower := strings.ToLower(id)
	return `{"@id":"` + hive + lower + `/index.json","registration":"` + hive + lower + `/index.json","id":"` + id + `","version":"` + version +
		`","projectUrl":"https://project.example/` + lower + `","versions":[{"version":"` + version + `","@id":"` + hive + lower + `/` + version + `.json"}]}`
}

func (u *fakeNuGetUpstream) serviceIndex() string {
	flatBase := u.feed.URL
	if u.flatOnAlt.Load() {
		flatBase = u.alt.URL
	}
	resources := []string{
		`{"@id":"` + u.feed.URL + `/publish","@type":"PackagePublish/2.0.0"}`,
		`{"@id":"` + u.feed.URL + `/symbols","@type":"SymbolPackagePublish/4.9.0"}`,
		`{"@id":"` + u.feed.URL + `/sigs/index.json","@type":"RepositorySignatures/5.0.0"}`,
		`{"@id":"` + u.feed.URL + `/catalog/index.json","@type":"Catalog/3.0.0"}`,
		`{"@id":"` + u.feed.URL + `/vuln/index.json","@type":"VulnerabilityInfo/6.7.0"}`,
		`{"@id":"` + u.feed.URL + `/readme/{lower_id}","@type":"ReadmeUriTemplate/6.13.0"}`,
		`{"@id":"` + flatBase + `/flat/","@type":"PackageBaseAddress/3.0.0"}`,
		`{"@id":"` + u.feed.URL + `/reg1/","@type":"RegistrationsBaseUrl"}`,
		`{"@id":"` + u.search.URL + `/query","@type":"SearchQueryService"}`,
		`{"@id":"` + u.search.URL + `/autocomplete","@type":"SearchAutocompleteService"}`,
	}
	if !u.noSemVer2.Load() {
		resources = append(resources, `{"@id":"`+u.feed.URL+`/reg2/","@type":"RegistrationsBaseUrl/3.6.0"}`)
	}
	return `{"version":"3.0.0","resources":[` + strings.Join(resources, ",") + `]}`
}

// registration answers a registration index, page or leaf of one of the
// packages. The second hive is stored gzipped.
func (u *fakeNuGetUpstream) registration(w http.ResponseWriter, r *http.Request) {
	hiveName := "reg1"
	if strings.HasPrefix(r.URL.Path, "/reg2/") {
		hiveName = "reg2"
	}
	hive := u.feed.URL + "/" + hiveName + "/"
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"+hiveName+"/"), "/")
	id := parts[0]
	if id == nugetMultiID {
		u.multiRegistration(w, hive, parts[1:])
		return
	}
	version, ok := nugetFakePackages[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	flat := u.feed.URL
	if u.flatOnAlt.Load() {
		flat = u.alt.URL
	}
	index := hive + id + "/index.json"
	leaf := `{"@id":"` + hive + id + `/` + version + `.json","catalogEntry":{"@id":"` + u.catalogEntryURL(id, version) + `",` +
		`"id":"` + id + `","version":"` + version + `","listed":false,"published":"1900-01-01T00:00:00+00:00",` +
		`"dependencyGroups":[{"@id":"https://catalog.example/dg","targetFramework":".NETStandard2.0","dependencies":[{"@id":"https://catalog.example/dep","id":"dep","range":"[1.0.0, )","registration":"` + hive + `dep/index.json"}]}]},` +
		`"packageContent":"` + flat + `/flat/` + id + `/` + version + `/` + id + `.` + version + `.nupkg","registration":"` + index + `"}`
	var doc string
	switch {
	case len(parts) == 2 && parts[1] == "index.json":
		doc = `{"@id":"` + index + `","count":1,"items":[{"@id":"` + hive + id + `/page/` + version + `/` + version + `.json","count":1,"lower":"` + version + `","upper":"` + version + `","parent":"` + index + `","items":[` + leaf + `]}]}`
	case len(parts) == 4 && parts[1] == "page":
		doc = `{"@id":"` + hive + id + `/page/` + version + `/` + version + `.json","count":1,"lower":"` + version + `","upper":"` + version + `","parent":"` + index + `","items":[` + leaf + `]}`
	case len(parts) == 2 && parts[1] == version+".json":
		doc = `{"@id":"` + hive + id + `/` + version + `.json","catalogEntry":"` + u.catalogEntryURL(id, version) + `","listed":true,"packageContent":"` +
			flat + `/flat/` + id + `/` + version + `/` + id + `.` + version + `.nupkg","published":"2020-01-01T00:00:00+00:00","registration":"` + index + `"}`
	default:
		http.NotFound(w, r)
		return
	}
	if hiveName == "reg2" {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write([]byte(doc))
		_ = zw.Close()
		_, _ = w.Write(buf.Bytes())
		return
	}
	_, _ = w.Write([]byte(doc))
}

func (u *fakeNuGetUpstream) sawFeedAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.feedAuths...)
}

func (u *fakeNuGetUpstream) sawSearchAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.searchAuths...)
}

func (u *fakeNuGetUpstream) sawAltAuth() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.altAuths...)
}

func (u *fakeNuGetUpstream) totalHits() int32 {
	return u.feedHits.Load() + u.searchHits.Load() + u.altHits.Load()
}

// fakeNuGetUpstreams numbers the fake upstreams of the test binary.
var fakeNuGetUpstreams atomic.Int64

// indexURL is unique to u. The adapter remembers registration pages for the
// whole process, keyed by this URL, and a closed fake's loopback port is often
// handed to the next test's: a shared URL would answer one test with another's
// catalog host. The feed routes on the path, so the query only tells them apart.
func (u *fakeNuGetUpstream) indexURL() string {
	return u.feed.URL + "/v3/index.json?upstream=" + u.id
}

func (u *fakeNuGetUpstream) hostsInBody(body string) []string {
	var found []string
	for _, s := range []*httptest.Server{u.feed, u.search, u.alt} {
		if strings.Contains(body, s.URL) {
			found = append(found, s.URL)
		}
	}
	return found
}

// nugetMirrorEnv is tenant t1 with two NuGet mirrors of different upstreams
// and credentials.
type nugetMirrorEnv struct {
	deps     Deps
	router   http.Handler
	store    *fakeRegistryStore
	storage  *memstore.Store
	resolver *registries.Resolver
	creds    *fakeUpstreamCreds
	a, b     *fakeNuGetUpstream
	regA     registries.Registry
	regB     registries.Registry
}

func newNuGetMirrorEnv(t *testing.T) *nugetMirrorEnv {
	t.Helper()
	env := &nugetMirrorEnv{
		store:   newFakeRegistryStore(),
		storage: memstore.New(),
		creds:   &fakeUpstreamCreds{},
		a:       newFakeNuGetUpstream(t, "a"),
		b:       newFakeNuGetUpstream(t, "b"),
	}
	env.creds.put("t1", "cred-a", "bearer", "secret-a")
	env.creds.put("t1", "cred-b", "bearer", "secret-b")
	env.regA = env.create(t, registries.Registry{TenantID: "t1", Ecosystem: ecosystem.NuGet, Kind: registries.KindMirror, Slug: "mirror-a", DisplayName: "a", UpstreamURL: env.a.indexURL(), UpstreamCredentialID: "cred-a"})
	env.regB = env.create(t, registries.Registry{TenantID: "t1", Ecosystem: ecosystem.NuGet, Kind: registries.KindMirror, Slug: "mirror-b", DisplayName: "b", UpstreamURL: env.b.indexURL(), UpstreamCredentialID: "cred-b"})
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
		BaseURL:              nugetMirrorBase,
	}
	return env
}

func (e *nugetMirrorEnv) create(t *testing.T, r registries.Registry) registries.Registry {
	t.Helper()
	out, err := e.store.Create(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// do sends a request through one router, built on the first call (so a test
// sets e.deps before it) and kept, as a server's is.
func (e *nugetMirrorEnv) do(method, path string) *httptest.ResponseRecorder {
	if e.router == nil {
		e.router = NewRouter(e.deps)
	}
	req := httptest.NewRequest(method, path, nil)
	req.SetBasicAuth("token", "kurra_test")
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func (e *nugetMirrorEnv) get(path string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, path)
}

func decodeNuGetJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("body is not a JSON object: %v\n%s", err, rec.Body.String())
	}
	return doc
}

const (
	nugetA = "/nuget/mirror-a"
	nugetB = "/nuget/mirror-b"
)

// Two mirrors of one tenant read the index, the version list and the package
// from their own upstream with their own credential.
func TestNuGetMirrors_AreIndependent(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	for _, tc := range []struct {
		prefix string
		up     *fakeNuGetUpstream
		auth   string
	}{
		{nugetA, env.a, "Bearer secret-a"},
		{nugetB, env.b, "Bearer secret-b"},
	} {
		if rec := env.get(tc.prefix + "/v3/index.json"); rec.Code != http.StatusOK {
			t.Fatalf("%s index: status = %d, body = %s", tc.prefix, rec.Code, rec.Body.String())
		}
		if rec := env.get(tc.prefix + "/v3-flatcontainer/newtonsoft.json/index.json"); rec.Code != http.StatusOK || rec.Body.String() != `{"versions":["13.0.3"]}` {
			t.Fatalf("%s versions: status = %d, body = %s", tc.prefix, rec.Code, rec.Body.String())
		}
		rec := env.get(tc.prefix + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg")
		if rec.Code != http.StatusOK || rec.Body.String() != nugetPackageBytes(tc.up.name, "newtonsoft.json", "13.0.3") {
			t.Fatalf("%s nupkg: status = %d, body = %q", tc.prefix, rec.Code, rec.Body.String())
		}
		if len(tc.up.sawFeedAuth()) == 0 {
			t.Fatalf("%s upstream saw no request", tc.prefix)
		}
		for _, got := range tc.up.sawFeedAuth() {
			if got != tc.auth {
				t.Fatalf("%s upstream saw Authorization %q, want %q", tc.prefix, got, tc.auth)
			}
		}
	}
}

// The service index lists what kurra serves under the registry's prefix and
// nothing of the upstream: no publish, repository signature, catalog,
// vulnerability or readme resource, and no upstream URL.
func TestNuGetMirror_ServiceIndexIsTheRegistrysOwn(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	rec := env.get(nugetA + "/v3/index.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	doc := decodeNuGetJSON(t, rec)
	got := map[string]string{}
	for _, r := range doc["resources"].([]any) {
		m := r.(map[string]any)
		got[m["@type"].(string)] = m["@id"].(string)
	}
	reg := nugetMirrorBase + nugetA
	want := map[string]string{
		"PackageBaseAddress/3.0.0":             reg + "/v3-flatcontainer/",
		"RegistrationsBaseUrl":                 reg + "/v3/registration/",
		"RegistrationsBaseUrl/3.0.0-beta":      reg + "/v3/registration/",
		"RegistrationsBaseUrl/3.0.0-rc":        reg + "/v3/registration/",
		"RegistrationsBaseUrl/3.6.0":           reg + "/v3/registration-semver2/",
		"SearchQueryService":                   reg + "/v3/search",
		"SearchQueryService/3.0.0-beta":        reg + "/v3/search",
		"SearchQueryService/3.0.0-rc":          reg + "/v3/search",
		"SearchQueryService/3.5.0":             reg + "/v3/search",
		"SearchAutocompleteService":            reg + "/v3/autocomplete",
		"SearchAutocompleteService/3.0.0-beta": reg + "/v3/autocomplete",
		"SearchAutocompleteService/3.0.0-rc":   reg + "/v3/autocomplete",
		"SearchAutocompleteService/3.5.0":      reg + "/v3/autocomplete",
	}
	for typ, id := range want {
		if got[typ] != id {
			t.Errorf("%s = %q, want %q", typ, got[typ], id)
		}
	}
	for typ := range got {
		if _, ok := want[typ]; !ok {
			t.Errorf("service index lists %s, which a mirror does not serve", typ)
		}
	}
	if leaked := env.a.hostsInBody(rec.Body.String()); len(leaked) != 0 {
		t.Fatalf("service index names the upstream: %v", leaked)
	}
}

// An upstream without a SemVer 2.0.0 hive or search services is mirrored
// without them, and the routes of what it lacks are 404.
func TestNuGetMirror_OffersOnlyWhatTheUpstreamHas(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	env.a.indexBody.Store(`{"version":"3.0.0","resources":[{"@id":"` + env.a.feed.URL + `/flat/","@type":"PackageBaseAddress/3.0.0"}]}`)
	rec := env.get(nugetA + "/v3/index.json")
	if rec.Code != http.StatusOK || strings.Count(rec.Body.String(), `"@type"`) != 1 {
		t.Fatalf("index: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{
		"/v3/registration/newtonsoft.json/index.json",
		"/v3/registration-semver2/newtonsoft.json/index.json",
		"/v3/search?q=x",
		"/v3/autocomplete?q=x",
	} {
		if rec := env.get(nugetA + path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
}

// A service index that is not one, or that has no flat container, is a 502
// and never reaches the client as the upstream's own body.
func TestNuGetMirror_InvalidServiceIndexIs502(t *testing.T) {
	for name, body := range map[string]string{
		"html":           `<html><a href="/flat/">nuget</a></html>`,
		"truncated":      `{"resources":[{"@id":"x","@type":"PackageBaseAddress/3.0.0"}`,
		"no resources":   `{"version":"3.0.0"}`,
		"resources map":  `{"resources":{"@id":"x"}}`,
		"no flat":        `{"version":"3.0.0","resources":[{"@id":"https://example.org/q","@type":"SearchQueryService"}]}`,
		"flat is a file": `{"version":"3.0.0","resources":[{"@id":"file:///etc/passwd","@type":"PackageBaseAddress/3.0.0"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			env := newNuGetMirrorEnv(t)
			env.a.indexBody.Store(body)
			rec := env.get(nugetA + "/v3/index.json")
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502; body = %q", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "PackageBaseAddress") || strings.Contains(rec.Body.String(), "nuget") {
				t.Fatalf("response leaked the upstream document: %s", rec.Body.String())
			}
		})
	}
}

// A package is stored under the registry's own prefix and a second request is
// a cache hit; the version list reads the service index once, not once per
// package.
func TestNuGetMirror_PackagesAreStoredUnderTheRegistryPrefix(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	path := nugetA + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg"
	for i := 0; i < 2; i++ {
		if rec := env.get(path); rec.Code != http.StatusOK {
			t.Fatalf("download %d: status = %d", i, rec.Code)
		}
	}
	if n := env.a.altHits.Load() + env.a.feedHits.Load(); n != 3 {
		t.Fatalf("upstream hit %d times, want the index, the registration (for the package's hash) and the package once each", n)
	}
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 1 || env.storage.Len() != 1 {
		t.Fatalf("objects under the registry prefix = %v, store holds %d, want exactly the one package", page.Objects, env.storage.Len())
	}

	before := env.a.feedHits.Load()
	for _, id := range []string{"newtonsoft.json", "other.pkg", "acme.secret"} {
		if rec := env.get(nugetA + "/v3-flatcontainer/" + id + "/index.json"); rec.Code != http.StatusOK {
			t.Fatalf("versions %s: status = %d", id, rec.Code)
		}
	}
	if n := env.a.feedHits.Load() - before; n != 3 {
		t.Fatalf("three version lists cost %d upstream requests, want 3 (the discovered resources are reused)", n)
	}
}

// The version list and package routes answer HEAD, and ids and versions are
// compared lowercase.
// A package whose bytes are not the hash the catalog states is refused, and
// nothing is stored for a later client to be served.
func TestNuGetMirror_RefusesAPackageThatIsNotTheCatalogHash(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	other := sha512.Sum512([]byte("what the catalog was written for"))
	env.a.catalogHash.Store(base64.StdEncoding.EncodeToString(other[:]))

	path := nugetA + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg"
	for i := 0; i < 2; i++ {
		if rec := env.get(path); rec.Code != http.StatusBadGateway {
			t.Fatalf("download %d: status = %d, want 502; body = %q", i, rec.Code, rec.Body.String())
		}
	}
	if n := env.storage.Len(); n != 0 {
		t.Fatalf("store holds %d objects after a refused package, want none", n)
	}
}

// A package that is the catalog's hash is served and stored as before.
func TestNuGetMirror_ServesAPackageThatIsTheCatalogHash(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	path := nugetA + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg"
	rec := env.get(path)
	if rec.Code != http.StatusOK || rec.Body.String() != nugetPackageBytes("a", "newtonsoft.json", "13.0.3") {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if n := env.storage.Len(); n != 1 {
		t.Fatalf("store holds %d objects, want the package", n)
	}
}

// A feed with no catalog states no hash: the package is served as before.
func TestNuGetMirror_ServesAPackageWhenTheFeedHasNoCatalog(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	env.a.noCatalog.Store(true)
	rec := env.get(nugetA + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg")
	if rec.Code != http.StatusOK || rec.Body.String() != nugetPackageBytes("a", "newtonsoft.json", "13.0.3") {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

// A catalog that is failing when the package is asked for is not "no hash":
// the package is not fetched unchecked.
func TestNuGetMirror_RefusesAPackageWhenTheCatalogCannotBeRead(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	env.a.catalog.Close()
	rec := env.get(nugetA + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body = %q", rec.Code, rec.Body.String())
	}
	if n := env.storage.Len(); n != 0 {
		t.Fatalf("store holds %d objects, want none", n)
	}
}

func TestNuGetMirror_HeadAndCase(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	for _, path := range []string{
		"/v3/index.json",
		"/v3-flatcontainer/Newtonsoft.Json/index.json",
		"/v3-flatcontainer/Newtonsoft.Json/13.0.3/newtonsoft.json.13.0.3.nupkg",
		"/v3/registration/Newtonsoft.Json/index.json",
	} {
		rec := env.do(http.MethodHead, nugetA+path)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
			t.Errorf("HEAD %s: status = %d, body = %q", path, rec.Code, rec.Body.String())
		}
	}
	if rec := env.get(nugetA + "/v3-flatcontainer/Newtonsoft.Json/13.0.3/Newtonsoft.Json.13.0.3.nupkg"); rec.Code != http.StatusOK {
		t.Fatalf("mixed-case package: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if rec := env.get(nugetA + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.nuspec"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<package>") {
		t.Fatalf("nuspec: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// A package the upstream does not have is a 404 like nuget.org's, never a
// 502, and so is an unknown id's version list.
func TestNuGetMirror_MissIs404(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	for _, path := range []string{
		"/v3-flatcontainer/nope/1.0.0/nope.1.0.0.nupkg",
		"/v3-flatcontainer/newtonsoft.json/9.9.9/newtonsoft.json.9.9.9.nupkg",
		"/v3-flatcontainer/nope/index.json",
		"/v3/registration/nope/index.json",
	} {
		if rec := env.get(nugetA + path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
}

// The file name must be the one the id and version give, and ids and versions
// that could change a path are refused before any request.
func TestNuGetMirror_BindsNamesAndRefusesMalformedPaths(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	before := env.a.totalHits()
	for _, path := range []string{
		"/v3-flatcontainer/newtonsoft.json/13.0.3/other.pkg.2.0.0.nupkg",
		"/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.4.nupkg",
		"/v3-flatcontainer/newtonsoft.json/13.0.3/other.pkg.nuspec",
		"/v3-flatcontainer/newtonsoft.json/13.0.3/anything.zip",
		"/v3-flatcontainer/../13.0.3/x.nupkg",
		"/v3-flatcontainer/newtonsoft.json/../newtonsoft.json..nupkg",
		"/v3-flatcontainer/new%2Fton/13.0.3/new%2Fton.13.0.3.nupkg",
		"/v3-flatcontainer/n%C3%A9/1.0.0/n%C3%A9.1.0.0.nupkg",
		"/v3/registration/newtonsoft.json/..%2F..%2Fx.json",
		"/v3/registration/newtonsoft.json/page/../x.json",
		"/v3/registration/newtonsoft.json/notjson",
	} {
		if rec := env.get(nugetA + path); rec.Code != http.StatusNotFound && rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.totalHits() != before {
		t.Fatalf("a malformed request reached the upstream (%d requests)", env.a.totalHits()-before)
	}
}

// A removed mirror is a 404 on every route without contacting its upstream,
// and its sibling is unaffected.
func TestNuGetMirror_RemovedMirrorIs404(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	if rec := env.get(nugetA + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	removed, err := env.store.Remove(context.Background(), "t1", env.regA.ID)
	if err != nil {
		t.Fatal(err)
	}
	env.resolver.Invalidate(removed)

	before := env.a.totalHits()
	for _, path := range []string{
		"/v3/index.json",
		"/v3-flatcontainer/newtonsoft.json/index.json",
		"/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg",
		"/v3/registration/newtonsoft.json/index.json",
		"/v3/search?q=x",
		"/v3/autocomplete?q=x",
	} {
		if rec := env.get(nugetA + path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.totalHits() != before {
		t.Fatal("a removed mirror still contacted its upstream")
	}
	if rec := env.get(nugetB + "/v3-flatcontainer/newtonsoft.json/index.json"); rec.Code != http.StatusOK {
		t.Fatalf("mirror-b: status = %d", rec.Code)
	}
}

// A mirror whose credential cannot be resolved fails closed: no anonymous
// request reaches its upstream, on any route.
func TestNuGetMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	// The credential belongs to another tenant, as if the row pointed at it.
	env.creds.creds = map[string]upstreamcred.Resolved{}
	env.creds.put("t2", "cred-a", "bearer", "secret-a")

	for _, path := range []string{
		"/v3/index.json",
		"/v3-flatcontainer/newtonsoft.json/index.json",
		"/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg",
		"/v3/registration/newtonsoft.json/index.json",
		"/v3/search?q=x",
		"/v3/autocomplete?q=x",
	} {
		if rec := env.get(nugetA + path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream without its credential", env.a.totalHits())
	}
}

// A mirror with no credential fetches anonymously: no Authorization header
// reaches any host, not even the client's own token.
func TestNuGetMirror_NoCredentialIsAnonymous(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	anon := newFakeNuGetUpstream(t, "anon")
	anon.flatOnAlt.Store(true)
	env.create(t, registries.Registry{TenantID: "t1", Ecosystem: ecosystem.NuGet, Kind: registries.KindMirror, Slug: "anon", DisplayName: "anon", UpstreamURL: anon.indexURL()})
	for _, path := range []string{
		"/v3/index.json",
		"/v3-flatcontainer/newtonsoft.json/index.json",
		"/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg",
		"/v3/registration/newtonsoft.json/index.json",
		"/v3/search?q=json",
	} {
		if rec := env.get("/nuget/anon" + path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
	}
	for _, got := range append(append(anon.sawFeedAuth(), anon.sawSearchAuth()...), anon.sawAltAuth()...) {
		if got != "" {
			t.Fatalf("anonymous mirror sent Authorization %q", got)
		}
	}
}

// The credential goes to the service index's own origin only: a flat
// container or a search service on another host never receives it.
func TestNuGetMirror_CredentialIsNotSentToAnotherHost(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	env.a.flatOnAlt.Store(true)
	pkg := env.get(nugetA + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg")
	if pkg.Code != http.StatusOK || pkg.Body.String() != nugetPackageBytes("a", "newtonsoft.json", "13.0.3") {
		t.Fatalf("package: status = %d, body = %q", pkg.Code, pkg.Body.String())
	}
	if rec := env.get(nugetA + "/v3/search?q=json"); rec.Code != http.StatusOK {
		t.Fatalf("search: status = %d", rec.Code)
	}
	if env.a.altHits.Load() == 0 || env.a.searchHits.Load() == 0 {
		t.Fatal("the other hosts were not used")
	}
	for _, got := range append(env.a.sawAltAuth(), env.a.sawSearchAuth()...) {
		if got != "" {
			t.Fatalf("a second host received Authorization %q", got)
		}
	}
	if auths := env.a.sawFeedAuth(); len(auths) == 0 || auths[0] != "Bearer secret-a" {
		t.Fatalf("the index host saw %v, want the credential", auths)
	}
}

// With the upstream down, the version list and the registration are served
// from the last good copy, flagged stale; a first request is a 502.
func TestNuGetMirror_ServesStaleWhenUpstreamDown(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	paths := []string{"/v3/index.json", "/v3-flatcontainer/newtonsoft.json/index.json", "/v3/registration/newtonsoft.json/index.json"}
	for _, p := range paths {
		if rec := env.get(nugetA + p); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", p, rec.Code)
		}
	}
	env.a.feed.Close()
	for _, p := range paths {
		rec := env.get(nugetA + p)
		if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
			t.Fatalf("GET %s: status = %d, X-Kurra-Stale = %q, want a stale 200", p, rec.Code, rec.Header().Get("X-Kurra-Stale"))
		}
	}
	if rec := env.get(nugetA + "/v3-flatcontainer/other.pkg/index.json"); rec.Code != http.StatusBadGateway {
		t.Fatalf("never-fetched list with the upstream down: status = %d, want 502", rec.Code)
	}
}

// An upstream that refuses kurra's credential is a 502, so a client does not
// conclude that its own token is bad.
func TestNuGetMirror_UpstreamUnauthorizedIs502(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	deny := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer deny.Close()
	env.create(t, registries.Registry{TenantID: "t1", Ecosystem: ecosystem.NuGet, Kind: registries.KindMirror, Slug: "locked", DisplayName: "locked", UpstreamURL: deny.URL + "/v3/index.json"})
	if rec := env.get("/nuget/locked/v3/index.json"); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
}

// Registration documents are served from the matching hive with every page,
// leaf, registration and package URL under the registry; listed, published and
// the catalog URLs are kept, and nothing of the upstream is left but the
// catalog.
func TestNuGetMirror_RegistrationIsRewrittenToTheRegistry(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	for _, tc := range []struct {
		name, route, hive string
	}{
		{"semver1", "registration", "/v3/registration/"},
		{"semver2 (gzipped upstream)", "registration-semver2", "/v3/registration-semver2/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			own := nugetMirrorBase + nugetA + tc.hive
			base := nugetA + "/v3/" + tc.route + "/newtonsoft.json/"

			index := env.get(base + "index.json")
			if index.Code != http.StatusOK {
				t.Fatalf("index: status = %d, body = %s", index.Code, index.Body.String())
			}
			doc := decodeNuGetJSON(t, index)
			if doc["@id"] != own+"newtonsoft.json/index.json" {
				t.Fatalf("index @id = %v", doc["@id"])
			}
			pageDoc := doc["items"].([]any)[0].(map[string]any)
			if pageDoc["@id"] != own+"newtonsoft.json/page/13.0.3/13.0.3.json" || pageDoc["parent"] != own+"newtonsoft.json/index.json" {
				t.Fatalf("page = %v", pageDoc)
			}
			leaf := pageDoc["items"].([]any)[0].(map[string]any)
			if leaf["@id"] != own+"newtonsoft.json/13.0.3.json" || leaf["registration"] != own+"newtonsoft.json/index.json" {
				t.Fatalf("leaf = %v", leaf)
			}
			if want := nugetMirrorBase + nugetA + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg"; leaf["packageContent"] != want {
				t.Fatalf("packageContent = %v, want %v", leaf["packageContent"], want)
			}
			entry := leaf["catalogEntry"].(map[string]any)
			if entry["@id"] != env.a.catalogEntryURL("newtonsoft.json", "13.0.3") || entry["listed"] != false || entry["published"] != "1900-01-01T00:00:00+00:00" {
				t.Fatalf("catalogEntry = %v", entry)
			}
			dep := entry["dependencyGroups"].([]any)[0].(map[string]any)["dependencies"].([]any)[0].(map[string]any)
			if dep["registration"] != own+"dep/index.json" {
				t.Fatalf("dependency registration = %v", dep["registration"])
			}
			if leaked := env.a.hostsInBody(index.Body.String()); len(leaked) != 0 {
				t.Fatalf("registration index names the upstream: %v", leaked)
			}

			// Every URL kurra hands out can be followed back to kurra.
			page := env.get(strings.TrimPrefix(pageDoc["@id"].(string), nugetMirrorBase))
			if page.Code != http.StatusOK || decodeNuGetJSON(t, page)["lower"] != "13.0.3" {
				t.Fatalf("page: status = %d, body = %s", page.Code, page.Body.String())
			}
			one := env.get(strings.TrimPrefix(leaf["@id"].(string), nugetMirrorBase))
			if one.Code != http.StatusOK {
				t.Fatalf("leaf: status = %d, body = %s", one.Code, one.Body.String())
			}
			leafDoc := decodeNuGetJSON(t, one)
			if leafDoc["listed"] != true || leafDoc["published"] != "2020-01-01T00:00:00+00:00" || leafDoc["catalogEntry"] != env.a.catalogEntryURL("newtonsoft.json", "13.0.3") {
				t.Fatalf("leaf document = %v", leafDoc)
			}
			if leafDoc["@id"] != own+"newtonsoft.json/13.0.3.json" || leafDoc["packageContent"] == nil {
				t.Fatalf("leaf document URLs = %v", leafDoc)
			}
			if leaked := env.a.hostsInBody(one.Body.String()); len(leaked) != 0 {
				t.Fatalf("registration leaf names the upstream: %v", leaked)
			}
		})
	}
}

// A package content URL on a host other than the upstream's flat container is
// pointed at the registry from the package's id and version.
func TestNuGetMirror_RegistrationPackageContentOnAnotherHost(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	env.a.flatOnAlt.Store(true)
	rec := env.get(nugetA + "/v3/registration/newtonsoft.json/index.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), nugetMirrorBase+nugetA+"/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg") {
		t.Fatalf("packageContent not on the registry: %s", rec.Body.String())
	}
	if leaked := env.a.hostsInBody(rec.Body.String()); len(leaked) != 0 {
		t.Fatalf("registration names the upstream: %v", leaked)
	}
}

// A registration document that cannot be rewritten is a 502, never the
// upstream's body.
func TestNuGetMirror_UnrewritableRegistrationIs502(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v3/index.json":
			_, _ = w.Write([]byte(`{"resources":[{"@id":"http://` + r.Host + `/flat/","@type":"PackageBaseAddress/3.0.0"},{"@id":"http://` + r.Host + `/reg/","@type":"RegistrationsBaseUrl"}]}`))
		case strings.HasSuffix(r.URL.Path, "/foreign/index.json"):
			_, _ = w.Write([]byte(`{"@id":"https://elsewhere.example/reg/foreign/index.json","count":0,"items":[]}`))
		default:
			_, _ = w.Write([]byte(`<html>not json</html>`))
		}
	}))
	defer bad.Close()
	env.create(t, registries.Registry{TenantID: "t1", Ecosystem: ecosystem.NuGet, Kind: registries.KindMirror, Slug: "bad", DisplayName: "bad", UpstreamURL: bad.URL + "/v3/index.json"})
	for _, path := range []string{"/nuget/bad/v3/registration/foreign/index.json", "/nuget/bad/v3/registration/other/index.json"} {
		rec := env.get(path)
		if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "elsewhere.example") || strings.Contains(rec.Body.String(), "html") {
			t.Fatalf("GET %s: status = %d, body = %q, want 502 without the upstream body", path, rec.Code, rec.Body.String())
		}
	}
}

// Search forwards only the allowed parameters (take and skip limited), rewrites
// the registration URLs of the result to the registry, keeps what is not a
// registration URL, and does not cache.
func TestNuGetMirror_SearchIsProxiedAndRewritten(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	rec := env.get(nugetA + "/v3/search?q=json&take=5000&skip=10&prerelease=true&evil=1&semVerLevel=2.0.0&packageType=Dependency")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	env.a.mu.Lock()
	q := env.a.queries[0]
	env.a.mu.Unlock()
	if q.Get("evil") != "" || q.Get("q") != "json" || q.Get("take") != "1000" || q.Get("skip") != "10" || q.Get("prerelease") != "true" ||
		q.Get("semVerLevel") != "2.0.0" || q.Get("packageType") != "Dependency" {
		t.Fatalf("forwarded query = %v", q)
	}
	doc := decodeNuGetJSON(t, rec)
	row := doc["data"].([]any)[0].(map[string]any)
	own := nugetMirrorBase + nugetA + "/v3/registration-semver2/"
	if row["registration"] != own+"newtonsoft.json/index.json" || row["@id"] != own+"newtonsoft.json/index.json" {
		t.Fatalf("row = %v", row)
	}
	if v := row["versions"].([]any)[0].(map[string]any); v["@id"] != own+"newtonsoft.json/13.0.3.json" {
		t.Fatalf("version = %v", v)
	}
	if row["projectUrl"] != "https://project.example/newtonsoft.json" {
		t.Fatalf("projectUrl = %v", row["projectUrl"])
	}
	if leaked := env.a.hostsInBody(rec.Body.String()); len(leaked) != 0 {
		t.Fatalf("search result names the upstream: %v", leaked)
	}

	env.get(nugetA + "/v3/search?q=json")
	if env.a.searchHits.Load() != 2 {
		t.Fatalf("search hit the upstream %d times for 2 requests", env.a.searchHits.Load())
	}
	own = nugetMirrorBase + nugetA + "/v3/registration/"
	plain := decodeNuGetJSON(t, env.get(nugetA+"/v3/search?q=json"))
	if plain["data"].([]any)[0].(map[string]any)["registration"] != own+"newtonsoft.json/index.json" {
		t.Fatalf("plain hive row = %v", plain["data"].([]any)[0])
	}
}

func TestNuGetMirror_SearchRefusesBadParameters(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	for _, q := range []string{"?skip=-1", "?take=abc", "?prerelease=maybe"} {
		if rec := env.get(nugetA + "/v3/search" + q); rec.Code != http.StatusBadRequest {
			t.Errorf("search%s: status = %d, want 400", q, rec.Code)
		}
	}
	if rec := env.get(nugetA + "/v3/autocomplete?id=../x"); rec.Code != http.StatusBadRequest {
		t.Errorf("autocomplete id: status = %d, want 400", rec.Code)
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream", env.a.totalHits())
	}
}

func TestNuGetMirror_Autocomplete(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	ids := decodeNuGetJSON(t, env.get(nugetA+"/v3/autocomplete?q=j"))
	if n := len(ids["data"].([]any)); n != 3 {
		t.Fatalf("ids = %v", ids)
	}
	versions := decodeNuGetJSON(t, env.get(nugetA+"/v3/autocomplete?id=Newtonsoft.Json"))
	if v := versions["data"].([]any); len(v) != 1 || v[0] != "13.0.3" {
		t.Fatalf("versions = %v", versions)
	}
}

// Mirror writes stay refused without touching the upstream. Unlist and relist
// need nuget:delete, which a publisher lacks, so they are a 403 before the 405.
func TestNuGetMirror_WritesAreRefused(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodPut, nugetA + "/v3/push", http.StatusMethodNotAllowed},
		{http.MethodPut, nugetA + "/v3/push/", http.StatusMethodNotAllowed},
		{http.MethodDelete, nugetA + "/v3/push/newtonsoft.json/13.0.3", http.StatusForbidden},
		{http.MethodPost, nugetA + "/v3/push/newtonsoft.json/13.0.3", http.StatusForbidden},
	} {
		if rec := env.do(tc.method, tc.path); rec.Code != tc.want {
			t.Errorf("%s %s: status = %d, want %d", tc.method, tc.path, rec.Code, tc.want)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream", env.a.totalHits())
	}
}

// A hosted registry in a build without the hosted handler answers 404 and
// never reaches a mirror.
func TestNuGetHandlers_HostedWithoutHandlerIs404(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	env.create(t, registries.Registry{TenantID: "t1", Ecosystem: ecosystem.NuGet, Kind: registries.KindHosted, Slug: "main", DisplayName: "main"})
	for _, path := range []string{
		"/v3/index.json",
		"/v3-flatcontainer/x/index.json",
		"/v3-flatcontainer/x/1.0.0/x.1.0.0.nupkg",
		"/v3/registration/x/index.json",
		"/v3/search",
		"/v3/autocomplete",
	} {
		if rec := env.get("/nuget/main" + path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 || env.b.totalHits() != 0 {
		t.Fatal("a hosted registry reached a mirror upstream")
	}
}
