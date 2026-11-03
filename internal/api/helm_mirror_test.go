package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/helmrepo"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeChartRepo is an upstream classic chart repository: an index.yaml and the
// files it points at, with a count of what was asked for and the credentials
// that came with it.
type fakeChartRepo struct {
	*httptest.Server
	mu    sync.Mutex
	index string
	// indexStatus replaces the index's answer when not zero.
	indexStatus int
	files       map[string][]byte
	hits        map[string]int
	auth        map[string]string
}

func newFakeChartRepo(t *testing.T) *fakeChartRepo {
	t.Helper()
	f := &fakeChartRepo{files: map[string][]byte{}, hits: map[string]int{}, auth: map[string]string{}}
	t.Cleanup(registry.ForgetIndexMemos)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.hits[r.URL.Path]++
		f.auth[r.URL.Path] = r.Header.Get("Authorization")
		if strings.HasSuffix(r.URL.Path, "/index.yaml") {
			if f.indexStatus != 0 {
				http.Error(w, "upstream index trouble", f.indexStatus)
				return
			}
			etag := fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(f.index)))
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			_, _ = io.WriteString(w, f.index)
			return
		}
		body, ok := f.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeChartRepo) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *fakeChartRepo) hitCount(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[path]
}

func (f *fakeChartRepo) authOf(path string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.auth[path]
}

func helmDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// helmIndexOf renders an index.yaml listing the given entries of one chart.
func helmIndexOf(entries ...string) string {
	return "apiVersion: v1\nentries:\n" + strings.Join(entries, "")
}

func helmIndexEntry(name, version, url, digest string) string {
	s := fmt.Sprintf("  %s:\n  - name: %s\n    version: %s\n    urls:\n    - %s\n", name, name, version, url)
	if digest != "" {
		s += "    digest: " + digest + "\n"
	}
	return s
}

var helmMirrorSeq int

type helmMirrorEnv struct {
	t      *testing.T
	deps   Deps
	router http.Handler
	repo   *fakeChartRepo
	reg    registries.Registry
}

// newHelmMirrorEnv serves a classic Helm mirror of a fake upstream for tenant
// t1, slug "up", with the given settings. extra registries may be added with
// addMirror.
func newHelmMirrorEnv(t *testing.T, deps Deps, settings map[string]any) *helmMirrorEnv {
	t.Helper()
	e := &helmMirrorEnv{t: t, deps: deps, repo: newFakeChartRepo(t)}
	e.reg = e.mirror("up", settings)
	e.rebuild(e.reg)
	return e
}

func (e *helmMirrorEnv) mirror(slug string, settings map[string]any) registries.Registry {
	helmMirrorSeq++
	return registries.Registry{
		ID: fmt.Sprintf("99999999-0000-4000-8000-%012d", helmMirrorSeq), TenantID: "t1", Ecosystem: ecosystem.Helm, Kind: registries.KindMirror,
		Slug: slug, Addressing: registries.AddressingPath, State: registries.StateActive,
		UpstreamURL: e.repo.URL + "/stable", Settings: settings,
	}
}

func (e *helmMirrorEnv) rebuild(rows ...registries.Registry) {
	e.deps.RegistryResolver = helmResolver(rows...)
	e.router = NewRouter(e.deps)
}

func (e *helmMirrorEnv) get(slug, path string) *httptest.ResponseRecorder {
	return e.do(http.MethodGet, slug, path, nil)
}

func (e *helmMirrorEnv) do(method, slug, path string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/helm/"+slug+path, nil)
	req.SetBasicAuth("helm", "kurra_test")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func (e *helmMirrorEnv) storedKeys(reg registries.Registry) []string {
	e.t.Helper()
	store, err := e.deps.Gateway.TenantStorage(e.t.Context(), reg.TenantID)
	if err != nil {
		e.t.Fatal(err)
	}
	ps, ok := store.(storage.PrefixStore)
	if !ok {
		e.t.Fatal("storage does not list prefixes")
	}
	page, err := ps.ListPrefix(e.t.Context(), registries.StoragePrefix(reg.ID), "", 1000)
	if err != nil {
		e.t.Fatal(err)
	}
	var keys []string
	for _, o := range page.Objects {
		keys = append(keys, o.Key)
	}
	return keys
}

func (e *helmMirrorEnv) sidecar(reg registries.Registry, name, version string) (helmSidecar, bool) {
	e.t.Helper()
	store, err := e.deps.Gateway.TenantStorage(e.t.Context(), reg.TenantID)
	if err != nil {
		e.t.Fatal(err)
	}
	rc, err := store.Get(e.t.Context(), helmSidecarKey(reg.ID, name, version))
	if err != nil {
		return helmSidecar{}, false
	}
	defer func() { _ = rc.Close() }()
	var s helmSidecar
	if err := json.NewDecoder(rc).Decode(&s); err != nil {
		e.t.Fatal(err)
	}
	return s, true
}

func helmChartPath(name, version string) string {
	return "/charts/" + name + "/" + name + "-" + version + ".tgz"
}

func newHelmMirrorDeps(t *testing.T) Deps {
	deps, _, _ := newOCITestDeps(t)
	return deps
}

// The index lists the upstream's charts with every URL pointing at this
// registry, is parsed once per upstream document however many times it is
// asked for, and answers a conditional request with a 304.
func TestHelmMirror_IndexIsRewrittenParsedOnceAndRevalidates(t *testing.T) {
	e := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	e.repo.set(func() {
		e.repo.index = helmIndexOf(
			helmIndexEntry("nginx", "1.2.0", "charts/nginx-1.2.0.tgz", ""),
			helmIndexEntry("redis", "7.0.0", "https://other.example.net/redis-7.0.0.tgz", ""))
	})

	before := helmrepo.Parses()
	rec := e.get("up", "/index.yaml")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/yaml") {
		t.Fatalf("index = %d %v", rec.Code, rec.Header())
	}
	body := rec.Body.String()
	for _, want := range []string{"charts/nginx/nginx-1.2.0.tgz", "charts/redis/redis-7.0.0.tgz"} {
		if !strings.Contains(body, want) {
			t.Fatalf("index lacks %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, "other.example.net") || strings.Contains(body, e.repo.URL) {
		t.Fatalf("an upstream URL reached the client:\n%s", body)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	for range 3 {
		if rec := e.get("up", "/index.yaml"); rec.Code != http.StatusOK || rec.Body.String() != body {
			t.Fatalf("repeat = %d", rec.Code)
		}
	}
	if n := helmrepo.Parses() - before; n != 1 {
		t.Fatalf("%d parses for four requests of an unchanged index, want 1", n)
	}
	if rec := e.do(http.MethodGet, "up", "/index.yaml", map[string]string{"If-None-Match": etag}); rec.Code != http.StatusNotModified {
		t.Fatalf("conditional = %d", rec.Code)
	}
	if rec := e.do(http.MethodHead, "up", "/index.yaml", nil); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD = %d with %d body bytes", rec.Code, rec.Body.Len())
	}

	// A changed upstream document is parsed once more.
	e.repo.set(func() {
		e.repo.index = helmIndexOf(helmIndexEntry("nginx", "1.3.0", "charts/nginx-1.3.0.tgz", ""))
	})
	rec = e.get("up", "/index.yaml")
	if !strings.Contains(rec.Body.String(), "1.3.0") || strings.Contains(rec.Body.String(), "redis") || helmrepo.Parses()-before != 2 {
		t.Fatalf("changed index: %d parses\n%s", helmrepo.Parses()-before, rec.Body)
	}
}

// A chart is fetched from the URL the index lists, verified against the
// index's digest, stored under the registry's own prefix and served from there
// without asking the upstream for anything again.
func TestHelmMirror_ChartIsFetchedVerifiedCachedAndServedWithoutTheUpstream(t *testing.T) {
	e := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	chart := []byte("chart-archive-bytes")
	e.repo.set(func() {
		e.repo.index = helmIndexOf(helmIndexEntry("nginx", "1.2.0", "charts/nginx-1.2.0.tgz", helmDigest(chart)))
		e.repo.files["/stable/charts/nginx-1.2.0.tgz"] = chart
	})

	rec := e.get("up", helmChartPath("nginx", "1.2.0"))
	if rec.Code != http.StatusOK || rec.Body.String() != string(chart) {
		t.Fatalf("chart = %d %q", rec.Code, rec.Body)
	}
	indexHits := e.repo.hitCount("/stable/index.yaml")
	for range 2 {
		if rec := e.get("up", helmChartPath("nginx", "1.2.0")); rec.Code != http.StatusOK || rec.Body.String() != string(chart) {
			t.Fatalf("cached chart = %d", rec.Code)
		}
	}
	if rec := e.do(http.MethodHead, "up", helmChartPath("nginx", "1.2.0"), nil); rec.Code != http.StatusOK || rec.Header().Get("Content-Length") != fmt.Sprint(len(chart)) {
		t.Fatalf("HEAD = %d %v", rec.Code, rec.Header())
	}
	if e.repo.hitCount("/stable/charts/nginx-1.2.0.tgz") != 1 || e.repo.hitCount("/stable/index.yaml") != indexHits {
		t.Fatalf("the upstream was asked again: chart %d, index %d (was %d)",
			e.repo.hitCount("/stable/charts/nginx-1.2.0.tgz"), e.repo.hitCount("/stable/index.yaml"), indexHits)
	}
	keys := e.storedKeys(e.reg)
	if len(keys) != 2 {
		t.Fatalf("stored under the registry prefix: %v, want the chart and its record", keys)
	}
	if s, ok := e.sidecar(e.reg, "nginx", "1.2.0"); !ok || !s.DigestVerified || s.Digest != helmDigest(chart) {
		t.Fatalf("record = %+v, %v", s, ok)
	}

	// A version the index does not list, and names that are not charts, are
	// a 404 that never reaches a chart URL.
	for _, path := range []string{helmChartPath("nginx", "9.9.9"), helmChartPath("nosuch", "1.0.0"), "/charts/nginx/nginx-1.2.0.zip", "/charts/..%2f/x-1.tgz"} {
		if rec := e.get("up", path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
	if rec := e.get("up", "/charts/nginx/nginx-1.2.0.tgz.prov"); rec.Code != http.StatusNotFound {
		t.Errorf("a missing provenance file = %d, want 404", rec.Code)
	}
}

// The index's digest is the only integrity check there is: bytes that do not
// match it are refused and not cached, and an entry without one is cached with
// a warning flag, without kurra inventing a digest for the index.
func TestHelmMirror_DigestMismatchIsRefusedAndMissingDigestIsFlagged(t *testing.T) {
	e := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	e.repo.set(func() {
		e.repo.index = helmIndexOf(
			helmIndexEntry("bad", "1.0.0", "bad-1.0.0.tgz", helmDigest([]byte("something else"))),
			helmIndexEntry("loose", "1.0.0", "loose-1.0.0.tgz", ""))
		e.repo.files["/stable/bad-1.0.0.tgz"] = []byte("tampered")
		e.repo.files["/stable/loose-1.0.0.tgz"] = []byte("no digest")
	})

	if rec := e.get("up", helmChartPath("bad", "1.0.0")); rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "tampered") {
		t.Fatalf("mismatching chart = %d %q", rec.Code, rec.Body)
	}
	if keys := e.storedKeys(e.reg); len(keys) != 0 {
		t.Fatalf("a chart that failed its digest left %v behind", keys)
	}
	if _, ok := e.sidecar(e.reg, "bad", "1.0.0"); ok {
		t.Fatal("a record was kept for a chart that failed its digest")
	}

	rec := e.get("up", helmChartPath("loose", "1.0.0"))
	if rec.Code != http.StatusOK || rec.Body.String() != "no digest" {
		t.Fatalf("chart without a digest = %d %q", rec.Code, rec.Body)
	}
	if s, ok := e.sidecar(e.reg, "loose", "1.0.0"); !ok || s.DigestVerified || s.Digest != "" {
		t.Fatalf("record = %+v, %v: the digest-less chart must be flagged", s, ok)
	}
	index := e.get("up", "/index.yaml").Body.String()
	if _, after, found := strings.Cut(index, `"loose":`); !found || strings.Contains(after, "digest:") {
		t.Fatalf("an invented digest in the index:\n%s", index)
	}
}

// A chart URL on a host other than the repository's is fetched only when the
// registry lists the host, and never with the registry's credential.
func TestHelmMirror_ChartHostsAndCredentials(t *testing.T) {
	deps := newHelmMirrorDeps(t)
	deps.Gateway.UpstreamCredentials = fixedCredentials{}
	e := newHelmMirrorEnv(t, deps, nil)
	other := newFakeChartRepo(t)
	other.set(func() { other.files["/offsite-1.0.0.tgz"] = []byte("offsite") })
	e.repo.set(func() {
		e.repo.index = helmIndexOf(
			helmIndexEntry("home", "1.0.0", "home-1.0.0.tgz", ""),
			helmIndexEntry("offsite", "1.0.0", other.URL+"/offsite-1.0.0.tgz", ""))
		e.repo.files["/stable/home-1.0.0.tgz"] = []byte("home")
	})
	u := strings.TrimPrefix(other.URL, "http://")

	withCred := e.mirror("cred", map[string]any{})
	withCred.UpstreamCredentialID = "cred-1"
	listed := e.mirror("listed", map[string]any{registries.SettingChartHosts: []any{u}})
	listed.UpstreamCredentialID = "cred-1"
	e.rebuild(e.reg, withCred, listed)

	// Unlisted: refused, with a message that says what to change, before any
	// request to that host.
	rec := e.get("up", helmChartPath("offsite", "1.0.0"))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "chart_hosts") || other.hitCount("/offsite-1.0.0.tgz") != 0 {
		t.Fatalf("unlisted host = %d %q", rec.Code, rec.Body)
	}
	// The repository's own files carry the credential, the index included.
	if rec := e.get("cred", helmChartPath("home", "1.0.0")); rec.Code != http.StatusOK {
		t.Fatalf("credentialed chart = %d", rec.Code)
	}
	if !strings.HasPrefix(e.repo.authOf("/stable/home-1.0.0.tgz"), "Basic ") || !strings.HasPrefix(e.repo.authOf("/stable/index.yaml"), "Basic ") {
		t.Fatalf("authorization: chart %q, index %q", e.repo.authOf("/stable/home-1.0.0.tgz"), e.repo.authOf("/stable/index.yaml"))
	}
	// Listed: fetched, anonymously.
	rec = e.get("listed", helmChartPath("offsite", "1.0.0"))
	if rec.Code != http.StatusOK || rec.Body.String() != "offsite" {
		t.Fatalf("listed host = %d %q", rec.Code, rec.Body)
	}
	if got := other.authOf("/offsite-1.0.0.tgz"); got != "" {
		t.Fatalf("the credential reached another host: %q", got)
	}
}

// A credential that is configured but cannot be resolved fails closed on every
// route: nothing is fetched anonymously.
func TestHelmMirror_UnresolvableCredentialFailsClosed(t *testing.T) {
	e := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	e.repo.set(func() {
		e.repo.index = helmIndexOf(helmIndexEntry("nginx", "1.0.0", "nginx-1.0.0.tgz", ""))
		e.repo.files["/stable/nginx-1.0.0.tgz"] = []byte("x")
	})
	reg := e.mirror("locked", nil)
	reg.UpstreamCredentialID = "cred-1"
	e.rebuild(reg)

	for _, path := range []string{"/index.yaml", helmChartPath("nginx", "1.0.0")} {
		if rec := e.get("locked", path); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "credential") {
			t.Errorf("GET %s = %d %q", path, rec.Code, rec.Body)
		}
	}
	if n := e.repo.hitCount("/stable/index.yaml") + e.repo.hitCount("/stable/nginx-1.0.0.tgz"); n != 0 {
		t.Fatalf("%d anonymous requests reached the upstream", n)
	}
}

// When the upstream is down the last good index is served, marked stale, and
// charts already cached are served regardless.
func TestHelmMirror_ServesStaleWhenTheUpstreamIsDown(t *testing.T) {
	e := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	chart := []byte("chart")
	e.repo.set(func() {
		e.repo.index = helmIndexOf(helmIndexEntry("nginx", "1.0.0", "nginx-1.0.0.tgz", helmDigest(chart)))
		e.repo.files["/stable/nginx-1.0.0.tgz"] = chart
	})
	fresh := e.get("up", "/index.yaml")
	if fresh.Code != http.StatusOK || fresh.Header().Get("X-Kurra-Stale") != "" {
		t.Fatalf("fresh index = %d %v", fresh.Code, fresh.Header())
	}
	if rec := e.get("up", helmChartPath("nginx", "1.0.0")); rec.Code != http.StatusOK {
		t.Fatalf("chart = %d", rec.Code)
	}

	// With no copy to fall back on the failure is a 502 and the upstream's
	// words are not relayed.
	cold := e.mirror("cold", nil)
	e.rebuild(e.reg, cold)
	e.repo.set(func() { e.repo.indexStatus = http.StatusInternalServerError })
	if rec := e.get("cold", "/index.yaml"); rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "trouble") {
		t.Fatalf("cold index = %d %q", rec.Code, rec.Body)
	}

	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusTooManyRequests} {
		e.repo.set(func() { e.repo.indexStatus = status })
		rec := e.get("up", "/index.yaml")
		if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" || rec.Header().Get("Warning") == "" || rec.Body.String() != fresh.Body.String() {
			t.Fatalf("upstream %d: index = %d %v", status, rec.Code, rec.Header())
		}
		if rec := e.get("up", helmChartPath("nginx", "1.0.0")); rec.Code != http.StatusOK || rec.Body.String() != string(chart) {
			t.Fatalf("upstream %d: cached chart = %d", status, rec.Code)
		}
	}
}

// How the upstream's answers for the index reach the client.
func TestHelmMirror_IndexStatusMapping(t *testing.T) {
	e := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	for _, tc := range []struct {
		name   string
		status int
		index  string
		want   int
	}{
		{"not found", http.StatusNotFound, "", http.StatusNotFound},
		// The upstream refusing kurra's credential is not a bad token of the client's.
		{"unauthorized", http.StatusUnauthorized, "", http.StatusBadGateway},
		{"forbidden", http.StatusForbidden, "", http.StatusBadGateway},
		{"not an index", 0, "<html>sign in</html>", http.StatusBadGateway},
		{"anchors", 0, "apiVersion: v1\nx: &a [1]\ny: *a\nentries: {}\n", http.StatusBadGateway},
	} {
		reg := e.mirror("s"+strings.ReplaceAll(tc.name, " ", ""), nil)
		e.rebuild(reg)
		e.repo.set(func() { e.repo.indexStatus, e.repo.index = tc.status, tc.index })
		rec := e.get(reg.Slug, "/index.yaml")
		if rec.Code != tc.want || strings.Contains(rec.Body.String(), "sign in") || strings.Contains(rec.Body.String(), "trouble") {
			t.Errorf("%s: %d %q, want %d", tc.name, rec.Code, rec.Body, tc.want)
		}
	}
}

// By default the mirror lists exactly what the upstream lists; a mirror that
// merges pruned versions also lists the versions it cached that the upstream
// has since dropped, and only those. Either way a cached chart is served.
func TestHelmMirror_MergesPrunedVersionsOnlyWhenAsked(t *testing.T) {
	e := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	merging := e.mirror("merging", map[string]any{registries.SettingMergePrunedVersions: true})
	e.rebuild(e.reg, merging)
	old, current, never := []byte("old"), []byte("current"), []byte("never")
	e.repo.set(func() {
		e.repo.index = helmIndexOf(
			helmIndexEntry("nginx", "1.0.0", "nginx-1.0.0.tgz", helmDigest(old)) +
				"  - name: nginx\n    version: 2.0.0\n    urls: [nginx-2.0.0.tgz]\n    digest: " + helmDigest(current) + "\n" +
				"  - name: nginx\n    version: 0.5.0\n    urls: [nginx-0.5.0.tgz]\n")
		e.repo.files["/stable/nginx-1.0.0.tgz"] = old
		e.repo.files["/stable/nginx-2.0.0.tgz"] = current
		e.repo.files["/stable/nginx-0.5.0.tgz"] = never
	})
	for _, slug := range []string{"up", "merging"} {
		for _, v := range []string{"1.0.0", "2.0.0"} {
			if rec := e.get(slug, helmChartPath("nginx", v)); rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d", slug, v, rec.Code)
			}
		}
	}

	// The upstream prunes 1.0.0 and 0.5.0.
	e.repo.set(func() {
		e.repo.index = helmIndexOf("  nginx:\n  - name: nginx\n    version: 2.0.0\n    urls: [nginx-2.0.0.tgz]\n    digest: " + helmDigest(current) + "\n")
	})

	plain := e.get("up", "/index.yaml").Body.String()
	if strings.Contains(plain, "1.0.0") || !strings.Contains(plain, "2.0.0") {
		t.Fatalf("default mirror index:\n%s", plain)
	}
	merged := e.get("merging", "/index.yaml").Body.String()
	if !strings.Contains(merged, "nginx-1.0.0.tgz") || !strings.Contains(merged, "2.0.0") {
		t.Fatalf("merging mirror index lacks the pruned cached version:\n%s", merged)
	}
	if strings.Contains(merged, "0.5.0") {
		t.Fatalf("a pruned version that was never cached is listed:\n%s", merged)
	}
	if strings.Count(merged, "version: 2.0.0") != 1 {
		t.Fatalf("a listed version appears twice:\n%s", merged)
	}
	// Every mirror still serves the cached chart a lockfile pins.
	for _, slug := range []string{"up", "merging"} {
		if rec := e.get(slug, helmChartPath("nginx", "1.0.0")); rec.Code != http.StatusOK || rec.Body.String() != string(old) {
			t.Fatalf("%s: pruned cached chart = %d", slug, rec.Code)
		}
	}

	// A version cached afterwards shows up in the next index.
	e.repo.set(func() {
		e.repo.index = helmIndexOf(helmIndexEntry("nginx", "3.0.0", "nginx-3.0.0.tgz", ""))
		e.repo.files["/stable/nginx-3.0.0.tgz"] = []byte("three")
	})
	if rec := e.get("merging", helmChartPath("nginx", "3.0.0")); rec.Code != http.StatusOK {
		t.Fatalf("new chart = %d", rec.Code)
	}
	e.repo.set(func() { e.repo.index = helmIndexOf(helmIndexEntry("nginx", "4.0.0", "nginx-4.0.0.tgz", "")) })
	merged = e.get("merging", "/index.yaml").Body.String()
	for _, v := range []string{"1.0.0", "2.0.0", "3.0.0", "4.0.0"} {
		if !strings.Contains(merged, "nginx-"+v+".tgz") {
			t.Errorf("merged index lacks %s:\n%s", v, merged)
		}
	}
}

// Reservations of the organisation's hosted registries remove their charts
// from the index and refuse their downloads, cached ones included. The record
// of names once hosted does not: chart references are repository-qualified.
func TestHelmMirror_ReservedChartsAreHiddenAndRefusedButEverHostedOnesAreNot(t *testing.T) {
	deps, rs, hostedID := helmDenyDeps(t, []string{"mychart"})
	e := newHelmMirrorEnv(t, deps, nil)
	e.repo.set(func() {
		e.repo.index = helmIndexOf(
			helmIndexEntry("acme-db", "1.0.0", "acme-db-1.0.0.tgz", ""),
			helmIndexEntry("mychart", "1.0.0", "mychart-1.0.0.tgz", ""),
			helmIndexEntry("notacme", "1.0.0", "notacme-1.0.0.tgz", ""))
		for _, n := range []string{"acme-db", "mychart", "notacme"} {
			e.repo.files["/stable/"+n+"-1.0.0.tgz"] = []byte(n)
		}
	})
	for _, n := range []string{"acme-db", "mychart", "notacme"} {
		if rec := e.get("up", helmChartPath(n, "1.0.0")); rec.Code != http.StatusOK {
			t.Fatalf("%s before the reservation = %d", n, rec.Code)
		}
	}
	if _, err := rs.Add(t.Context(), "t1", hostedID, "acme-", "u"); err != nil {
		t.Fatal(err)
	}

	index := e.get("up", "/index.yaml").Body.String()
	if strings.Contains(index, "acme-db") || !strings.Contains(index, "mychart") || !strings.Contains(index, "notacme") {
		t.Fatalf("index after the reservation:\n%s", index)
	}
	hits := e.repo.hitCount("/stable/acme-db-1.0.0.tgz")
	for _, path := range []string{helmChartPath("acme-db", "1.0.0"), "/charts/acme-db/acme-db-1.0.0.tgz.prov"} {
		rec := e.get("up", path)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved by a hosted registry") || strings.Contains(rec.Body.String(), "team") {
			t.Fatalf("GET %s = %d %q", path, rec.Code, rec.Body)
		}
	}
	if e.repo.hitCount("/stable/acme-db-1.0.0.tgz") != hits {
		t.Fatal("a reserved chart was fetched again")
	}
	for _, n := range []string{"mychart", "notacme"} {
		if rec := e.get("up", helmChartPath(n, "1.0.0")); rec.Code != http.StatusOK {
			t.Errorf("%s = %d, want 200", n, rec.Code)
		}
	}

	// A failed lookup refuses the index and the charts alike.
	deps.MirrorDenier = erroringDenier{}
	e.deps = deps
	e.rebuild(e.reg)
	for _, path := range []string{"/index.yaml", helmChartPath("notacme", "1.0.0")} {
		if rec := e.get("up", path); rec.Code != http.StatusBadGateway {
			t.Errorf("GET %s with a failing lookup = %d, want 502", path, rec.Code)
		}
	}
}

// Reads need helm:pull; a mirror takes no writes; another tenant's slug is
// not found.
func TestHelmMirror_PermissionsWritesAndTenants(t *testing.T) {
	e := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	e.repo.set(func() {
		e.repo.index = helmIndexOf(helmIndexEntry("nginx", "1.0.0", "nginx-1.0.0.tgz", ""))
		e.repo.files["/stable/nginx-1.0.0.tgz"] = []byte("x")
	})

	for _, perm := range []rbac.Permission{rbac.PermissionOCIPull, rbac.PermissionHelmPublish} {
		denied := *e
		denied.deps = withPermissions(t, e.deps, perm)
		denied.rebuild(e.reg)
		for _, path := range []string{"/index.yaml", helmChartPath("nginx", "1.0.0")} {
			if rec := denied.get("up", path); rec.Code != http.StatusForbidden {
				t.Errorf("%s with only %s = %d", path, perm, rec.Code)
			}
		}
	}
	if n := e.repo.hitCount("/stable/index.yaml"); n != 0 {
		t.Fatalf("%d upstream requests for refused callers", n)
	}

	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/charts"},
		{http.MethodPut, "/index.yaml"}, {http.MethodDelete, helmChartPath("nginx", "1.0.0")},
	} {
		rec := e.do(tc.method, "up", tc.path, nil)
		if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Header().Get("Allow"), "GET") {
			t.Errorf("%s %s = %d %v", tc.method, tc.path, rec.Code, rec.Header())
		}
	}
	// The publisher token lacks helm:delete, so the ChartMuseum delete is a 403
	// before the 405.
	if rec := e.do(http.MethodDelete, "up", "/api/charts/nginx/1.0.0", nil); rec.Code != http.StatusForbidden {
		t.Errorf("DELETE /api/charts/nginx/1.0.0 = %d, want 403", rec.Code)
	}

	other := *e
	other.deps.Tokens = &fakeOCITokenStore{validToken: "kurra_test", principal: auth.Principal{TenantID: "t2", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)}}
	other.rebuild(e.reg)
	for _, path := range []string{"/index.yaml", helmChartPath("nginx", "1.0.0")} {
		if rec := other.get("up", path); rec.Code != http.StatusNotFound {
			t.Errorf("another tenant: GET %s = %d, want 404", path, rec.Code)
		}
	}
}

// Provenance files are fetched next to the chart, cached, and a missing one is
// a plain 404.
func TestHelmMirror_ProvenanceIsServedAndCached(t *testing.T) {
	e := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	e.repo.set(func() {
		e.repo.index = helmIndexOf(helmIndexEntry("nginx", "1.0.0", "nginx-1.0.0.tgz", ""))
		e.repo.files["/stable/nginx-1.0.0.tgz"] = []byte("chart")
		e.repo.files["/stable/nginx-1.0.0.tgz.prov"] = []byte("-----BEGIN PGP SIGNED MESSAGE-----")
	})
	prov := "/charts/nginx/nginx-1.0.0.tgz.prov"
	for range 2 {
		if rec := e.get("up", prov); rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "-----BEGIN PGP") {
			t.Fatalf("provenance = %d %q", rec.Code, rec.Body)
		}
	}
	if n := e.repo.hitCount("/stable/nginx-1.0.0.tgz.prov"); n != 1 {
		t.Fatalf("%d upstream requests for a cached provenance file", n)
	}
	// Fetching a provenance file alone leaves no chart record behind.
	if _, ok := e.sidecar(e.reg, "nginx", "1.0.0"); ok {
		t.Fatal("a provenance download recorded a chart")
	}
}

// An OCI mirror has no classic repository.
func TestHelmMirror_OCIMirrorHasNoClassicRoutes(t *testing.T) {
	e := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	oci := e.mirror("ocimirror", map[string]any{registries.SettingHelmOCI: true})
	oci.Addressing, oci.Hostname = registries.AddressingHostname, "ocimirror.registry.test"
	e.rebuild(oci)
	for _, path := range []string{"/index.yaml", helmChartPath("nginx", "1.0.0")} {
		if rec := e.get("ocimirror", path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
	if n := e.repo.hitCount("/stable/index.yaml"); n != 0 {
		t.Fatalf("%d upstream requests for an OCI mirror's classic route", n)
	}
}

// The artifact detail of a chart a classic mirror cached says whether its
// bytes were checked against the index's digest.
func TestHelmMirror_ArtifactDetailReportsAnUncheckedChart(t *testing.T) {
	e := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
	checked := []byte("checked")
	e.repo.set(func() {
		e.repo.index = helmIndexOf(
			helmIndexEntry("good", "1.0.0", "good-1.0.0.tgz", helmDigest(checked)),
			helmIndexEntry("loose", "1.0.0", "loose-1.0.0.tgz", ""))
		e.repo.files["/stable/good-1.0.0.tgz"] = checked
		e.repo.files["/stable/loose-1.0.0.tgz"] = []byte("unchecked")
	})
	for _, n := range []string{"good", "loose"} {
		if rec := e.get("up", helmChartPath(n, "1.0.0")); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d", n, rec.Code)
		}
	}
	reader := &fakeCatalogReader{records: map[string]catalog.Record{}}
	for _, n := range []string{"good", "loose", "absent"} {
		reader.records["helm/"+n+"/1.0.0/"+n+"-1.0.0.tgz"] = catalog.Record{Ecosystem: "helm", Name: n, Version: "1.0.0", Path: n + "-1.0.0.tgz", UpstreamID: e.reg.ID}
	}
	reader.records["helm/lib//manifests/sha256:abc"] = catalog.Record{Ecosystem: "helm", Name: "lib", Path: "manifests/sha256:abc", UpstreamID: e.reg.ID}
	e.deps.Catalog = reader

	detail := func(name, version, path string) artifactDetail {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/lookup?ecosystem=helm&name="+name+"&version="+version+"&path="+path, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})
		lookupArtifactHandler(e.deps)(c)
		if w.Code != http.StatusOK {
			t.Fatalf("lookup %s = %d %s", name, w.Code, w.Body)
		}
		var d artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := detail("good", "1.0.0", "good-1.0.0.tgz"); d.Integrity == nil || !d.Integrity.DigestVerified || d.Integrity.Digest != helmDigest(checked) || d.Integrity.Warning != "" {
		t.Fatalf("checked chart: %+v", d.Integrity)
	}
	if d := detail("loose", "1.0.0", "loose-1.0.0.tgz"); d.Integrity == nil || d.Integrity.DigestVerified || d.Integrity.Warning == "" {
		t.Fatalf("unchecked chart: %+v", d.Integrity)
	}
	if d := detail("absent", "1.0.0", "absent-1.0.0.tgz"); d.Integrity != nil {
		t.Fatalf("a chart with no record has integrity %+v", d.Integrity)
	}
	if d := detail("lib", "", "manifests/sha256:abc"); d.Integrity != nil {
		t.Fatalf("an OCI manifest has integrity %+v", d.Integrity)
	}
}
