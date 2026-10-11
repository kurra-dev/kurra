package pypihosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

type indexDoc struct {
	Meta     map[string]string `json:"meta"`
	Name     string            `json:"name"`
	Versions []string          `json:"versions"`
	Files    []struct {
		Filename       string            `json:"filename"`
		URL            string            `json:"url"`
		Hashes         map[string]string `json:"hashes"`
		Size           int64             `json:"size"`
		RequiresPython string            `json:"requires-python"`
		UploadTime     string            `json:"upload-time"`
		CoreMetadata   map[string]string `json:"core-metadata"`
		Yanked         any               `json:"yanked"`
	} `json:"files"`
}

func getIndex(t *testing.T, e *env, path, token string) indexDoc {
	t.Helper()
	rec := get(e.router(), path, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
	}
	var doc indexDoc
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("GET %s: invalid JSON: %v", path, err)
	}
	return doc
}

func TestUpload_ThenGetSimpleIndexAndFile(t *testing.T) {
	e := newEnv(t)
	router := e.router()

	mustUpload(t, router, uploadSpec{
		name: "My-Package", version: "1.0.0", content: []byte("sdist-bytes"),
		edit:  func(f map[string]string) { f["requires_python"] = ">=3.9" },
		extra: map[string][]string{"classifiers": {"Programming Language :: Python :: 3", "License :: OSI Approved :: MIT License"}},
	})

	// Real pip and twine normalize before building the URL; the upload itself
	// declared "My-Package".
	doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test")
	if doc.Name != "my-package" || doc.Meta["api-version"] != "1.3" {
		t.Fatalf("index name = %q, api-version = %q, want my-package and 1.3", doc.Name, doc.Meta["api-version"])
	}
	if len(doc.Versions) != 1 || doc.Versions[0] != "1.0.0" {
		t.Fatalf("index versions = %v, want [1.0.0]", doc.Versions)
	}
	if len(doc.Files) != 1 {
		t.Fatalf("index files = %+v", doc.Files)
	}
	f := doc.Files[0]
	if f.Filename != "My-Package-1.0.0.tar.gz" || f.Size != int64(len("sdist-bytes")) || f.RequiresPython != ">=3.9" {
		t.Fatalf("file entry = %+v", f)
	}
	// URLs carry the registry prefix and the configured public base URL.
	if want := publicBase + "/pypi/main/files/my-package/My-Package-1.0.0.tar.gz"; f.URL != want {
		t.Fatalf("file url = %q, want %q", f.URL, want)
	}
	if ok, _ := regexp.MatchString(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{6}Z$`, f.UploadTime); !ok {
		t.Fatalf("upload-time = %q, want the six-digit UTC format", f.UploadTime)
	}
	sha, _, _ := digests([]byte("sdist-bytes"))
	if f.Hashes["sha256"] != sha {
		t.Fatalf("hashes = %v, want sha256 %s", f.Hashes, sha)
	}

	rec := get(router, "/pypi/main/files/my-package/My-Package-1.0.0.tar.gz", "kurra_test")
	if rec.Code != http.StatusOK || rec.Body.String() != "sdist-bytes" {
		t.Fatalf("file GET: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Length") != "11" {
		t.Fatalf("Content-Length = %q, want 11", rec.Header().Get("Content-Length"))
	}
}

// Whatever Host the request carries, generated URLs use the configured
// public base URL.
func TestIndex_FileURLsUseConfiguredBaseURLNotHost(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})

	req := newRequestWithHost("/pypi/main/simple/my-package/", "evil.example.org")
	rec := serve(router, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "evil.example.org") || !strings.Contains(rec.Body.String(), publicBase+"/pypi/main/files/") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// Content is stored under the registry's storage prefix at a key derived
// from its sha256, so two files with the same bytes share one object and a
// registry purge deletes all of them.
func TestUpload_StoresContentAddressedUnderRegistryPrefix(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	same := []byte("shared bytes")
	mustUpload(t, router, uploadSpec{version: "1.0.0", content: same})
	mustUpload(t, router, uploadSpec{version: "2.0.0", content: same})
	mustUpload(t, router, uploadSpec{version: "3.0.0", content: []byte("other bytes")})

	sha, _, _ := digests(same)
	if ok, err := e.blobs.Exists(t.Context(), registries.StoragePrefix(hostedID)+"pypi/blobs/sha256/"+sha); err != nil || !ok {
		t.Fatalf("object at the content-addressed key missing: exists=%v err=%v", ok, err)
	}
	if e.blobs.Len() != 2 {
		t.Fatalf("stored objects = %d, want 2 (one per distinct content, nothing outside the registry prefix)", e.blobs.Len())
	}
	for _, v := range []string{"1.0.0", "2.0.0"} {
		rec := get(router, "/pypi/main/files/my-package/my-package-"+v+".tar.gz", "kurra_test")
		if rec.Body.String() != string(same) {
			t.Fatalf("file %s body = %q", v, rec.Body.String())
		}
	}
}

// A wheel's METADATA is stored, advertised as core-metadata and served at
// <file>.metadata; an sdist has none and its .metadata is a 404.
func TestUpload_WheelMetadataServedWhenPresent(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	wheel := buildWheel(t, "demo_pkg", "1.0", ">=3.8")
	mustUpload(t, router, uploadSpec{name: "demo-pkg", version: "1.0", filetype: "bdist_wheel", content: wheel})
	mustUpload(t, router, uploadSpec{name: "demo-pkg", version: "1.0"})

	doc := getIndex(t, e, "/pypi/main/simple/demo-pkg/", "kurra_test")
	byName := map[string]int{}
	for i, f := range doc.Files {
		byName[f.Filename] = i
	}
	whl := doc.Files[byName["demo_pkg-1.0-py3-none-any.whl"]]
	if whl.RequiresPython != ">=3.8" || whl.CoreMetadata["sha256"] == "" {
		t.Fatalf("wheel entry = %+v, want requires-python from METADATA and a core-metadata hash", whl)
	}
	sdist := doc.Files[byName["demo-pkg-1.0.tar.gz"]]
	if sdist.CoreMetadata != nil {
		t.Fatalf("sdist advertises core-metadata: %+v", sdist)
	}

	rec := get(router, "/pypi/main/files/demo-pkg/demo_pkg-1.0-py3-none-any.whl.metadata", "kurra_test")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Requires-Python: >=3.8") {
		t.Fatalf(".metadata GET: status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if sha, _, _ := digests(rec.Body.Bytes()); sha != whl.CoreMetadata["sha256"] {
		t.Fatalf("served metadata sha256 %s, index says %s", sha, whl.CoreMetadata["sha256"])
	}
	if rec := get(router, "/pypi/main/files/demo-pkg/demo-pkg-1.0.tar.gz.metadata", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("sdist .metadata: status = %d, want 404", rec.Code)
	}
	if rec := get(router, "/pypi/main/files/demo-pkg/nothing.whl.metadata", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown .metadata: status = %d, want 404", rec.Code)
	}
}

// The same project in two hosted registries of one tenant is two independent
// projects: different content, and removing a release in one leaves the other.
func TestHostedRegistries_SameProjectInTwoRegistriesIsIndependent(t *testing.T) {
	e := newEnv(t)
	e.addHosted("t1", "other")
	router := e.router()

	mustUpload(t, router, uploadSpec{slug: "main", content: []byte("bytes-in-main")})
	mustUpload(t, router, uploadSpec{slug: "other", content: []byte("bytes-in-other")})

	for slug, want := range map[string]string{"main": "bytes-in-main", "other": "bytes-in-other"} {
		rec := get(router, "/pypi/"+slug+"/files/my-package/my-package-1.0.0.tar.gz", "kurra_test")
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("%s: status = %d, body = %q, want %q", slug, rec.Code, rec.Body.String(), want)
		}
		doc := getIndex(t, e, "/pypi/"+slug+"/simple/my-package/", "kurra_test")
		if want := publicBase + "/pypi/" + slug + "/files/my-package/my-package-1.0.0.tar.gz"; doc.Files[0].URL != want {
			t.Fatalf("%s: url = %q, want %q", slug, doc.Files[0].URL, want)
		}
	}

	if rec := doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t1/registries/"+hostedID+"/pypi-packages/my-package/1.0.0", tokenAdmin); rec.Code != http.StatusNoContent {
		t.Fatalf("remove in main: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("removed file in main: status = %d, want 404", rec.Code)
	}
	if rec := get(router, "/pypi/other/files/my-package/my-package-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusOK {
		t.Fatalf("file in other after removing in main: status = %d, want 200", rec.Code)
	}
}

// Another tenant's registry with the same slug is a different registry: its
// uploads and reads never touch tenant t1's.
func TestHostedRegistries_SameSlugInAnotherTenantIsIsolated(t *testing.T) {
	e := newEnv(t)
	other := e.addHosted("t2", hostedSlug)
	router := e.router()

	mustUpload(t, router, uploadSpec{content: []byte("t1-bytes")})

	// t2 sees none of t1's content under the same slug.
	if rec := get(router, "/pypi/main/simple/my-package/", tokenOther); rec.Code != http.StatusNotFound {
		t.Fatalf("t2 index of t1's project: status = %d, want 404", rec.Code)
	}
	if rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", tokenOther); rec.Code != http.StatusNotFound {
		t.Fatalf("t2 file of t1's project: status = %d, want 404", rec.Code)
	}

	// t2's own upload lands in t2's registry and leaves t1's alone.
	mustUpload(t, router, uploadSpec{token: tokenOther, content: []byte("t2-bytes")})
	if rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", tokenOther); rec.Body.String() != "t2-bytes" {
		t.Fatalf("t2 file = %q", rec.Body.String())
	}
	if rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", "kurra_test"); rec.Body.String() != "t1-bytes" {
		t.Fatalf("t1 file = %q after t2's upload", rec.Body.String())
	}
	if _, err := e.packages.GetPackage(t.Context(), "t1", other.ID, "my-package"); err == nil {
		t.Fatal("t1 can read the project of t2's registry")
	}
	if _, err := e.packages.GetPackage(t.Context(), "t2", hostedID, "my-package"); err == nil {
		t.Fatal("t2 can read the project of t1's registry")
	}

	// The admin route does not cross tenants either.
	if rec := doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t1/registries/"+other.ID+"/pypi-packages/my-package/1.0.0", tokenAdmin); rec.Code != http.StatusNotFound {
		t.Fatalf("t1 removing in t2's registry: status = %d, want 404", rec.Code)
	}
	if rec := doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t2/registries/"+hostedID+"/pypi-packages/my-package/1.0.0", tokenOtherAdmin); rec.Code != http.StatusNotFound {
		t.Fatalf("t2 removing in t1's registry: status = %d, want 404", rec.Code)
	}
	if rec := doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t2/registries/"+other.ID+"/pypi-packages/my-package/1.0.0", tokenAdmin); rec.Code != http.StatusForbidden {
		t.Fatalf("t1 token on t2's tenant: status = %d, want 403", rec.Code)
	}
}

// A removed registry answers 404 on every route, upload included.
func TestHostedRegistries_RemovedRegistryIs404(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})

	e.resolver.Invalidate(e.regs.remove(hostedID))
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/pypi/main/simple/my-package/"},
		{http.MethodGet, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz"},
	} {
		if rec := doRequest(router, tc.method, tc.path, "kurra_test", ""); rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s on a removed registry: status = %d, want 404", tc.method, tc.path, rec.Code)
		}
	}
	if rec := upload(t, router, uploadSpec{version: "2.0.0"}); rec.Code != http.StatusNotFound {
		t.Fatalf("upload to a removed registry: status = %d, want 404", rec.Code)
	}
}

// A hosted registry never falls through to pypi.org: a project it does not
// have, a removed file and a missing .metadata are 404s, and nothing reaches
// the upstream.
func TestHostedRegistry_NeverFallsThroughToUpstream(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{name: "private-pkg"})
	if rec := doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t1/registries/"+hostedID+"/pypi-packages/private-pkg/1.0.0", tokenAdmin); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: status = %d", rec.Code)
	}

	for _, path := range []string{
		"/pypi/main/simple/left-pad/",                           // a public project the registry never had
		"/pypi/main/files/left-pad/left-pad-1.0.0.tar.gz",       // its file
		"/pypi/main/files/private-pkg/private-pkg-1.0.0.tar.gz", // a removed file
		"/pypi/main/files/private-pkg/private-pkg-1.0.0.tar.gz.metadata",
		"/pypi/main/files/private-pkg/packages/ab/cd/private-pkg-1.0.0.tar.gz",
	} {
		if rec := get(router, path, "kurra_test"); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if n := e.upstreamHits.Load(); n != 0 {
		t.Fatalf("upstream received %d requests, want 0", n)
	}
}

// A mirror registry keeps its behaviour: it proxies its upstream, rewrites
// file URLs to its own prefix, and cannot be uploaded to.
func TestMirrorRegistry_ProxiesRewritesAndRefusesUploads(t *testing.T) {
	e := newEnv(t)
	router := e.router()

	rec := get(router, "/pypi/pypi/simple/left-pad/", "kurra_test")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), publicBase+"/pypi/pypi/files/left-pad/") {
		t.Fatalf("mirror index: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if e.upstreamHits.Load() != 1 {
		t.Fatalf("upstream hits = %d, want 1", e.upstreamHits.Load())
	}
	if rec := upload(t, router, uploadSpec{slug: mirrorSlug}); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("upload to a mirror: status = %d, want 405", rec.Code)
	}
}

// The old unprefixed routes are gone, and an unknown slug is a 404.
func TestRoutes_UnprefixedAndUnknownSlugAre404(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})

	for _, path := range []string{
		"/pypi/simple/my-package/",
		"/pypi/files/my-package/my-package-1.0.0.tar.gz",
		"/pypi/nosuch/simple/my-package/",
		"/pypi/nosuch/files/my-package/my-package-1.0.0.tar.gz",
	} {
		if rec := get(router, path, "kurra_test"); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	for _, path := range []string{"/pypi/legacy/", "/pypi/nosuch/legacy/"} {
		rec := doRequest(router, http.MethodPost, path, "kurra_test", "")
		// The router may first redirect to the path without its trailing
		// slash; that path must be a 404 too.
		if rec.Code == http.StatusTemporaryRedirect {
			rec = doRequest(router, http.MethodPost, rec.Header().Get("Location"), "kurra_test", "")
		}
		if rec.Code != http.StatusNotFound {
			t.Fatalf("POST %s: status = %d, want 404", path, rec.Code)
		}
	}
	if e.upstreamHits.Load() != 0 {
		t.Fatalf("upstream hits = %d, want 0", e.upstreamHits.Load())
	}
}

// Reads need a valid token; uploads need the pypi:publish permission, which
// a reader token lacks.
func TestRoutes_TokenPermissions(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})

	if rec := get(router, "/pypi/main/simple/my-package/", "bad-token"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("index with a bad token: status = %d, want 401", rec.Code)
	}
	if rec := get(router, "/pypi/main/simple/my-package/", tokenReader); rec.Code != http.StatusOK {
		t.Fatalf("index with a reader token: status = %d, want 200", rec.Code)
	}
	rec := upload(t, router, uploadSpec{token: tokenReader, version: "2.0.0"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("upload with a reader token: status = %d, want 403", rec.Code)
	}
	if strings.HasPrefix(strings.TrimSpace(rec.Body.String()), "{") {
		t.Fatalf("403 body = %q, want plain text (pip and twine print it)", rec.Body.String())
	}
}

func TestUpload_UnlicensedOrgForbidden(t *testing.T) {
	e := newEnv(t)
	e.ent.licensed = false
	router := e.router()

	rec := upload(t, router, uploadSpec{})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unlicensed upload: status = %d, want 403", rec.Code)
	}
	// twine prints the response body, so it must say why.
	if !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("403 body = %q, want a not-licensed message", rec.Body.String())
	}
	if _, err := e.packages.GetPackage(t.Context(), "t1", hostedID, "my-package"); err == nil {
		t.Fatal("refused upload was stored")
	}
}

// A license that lapses after the upload stops further uploads but never
// reads or removal: the tenant keeps serving and can still remove what it
// uploaded.
func TestHosted_LapsedLicenseKeepsReadingAndRemoval(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})

	e.ent.licensed = false

	if rec := upload(t, router, uploadSpec{version: "1.0.1"}); rec.Code != http.StatusForbidden {
		t.Fatalf("lapsed upload: status = %d, want 403", rec.Code)
	}
	if rec := get(router, "/pypi/main/simple/my-package/", "kurra_test"); rec.Code != http.StatusOK {
		t.Fatalf("lapsed index GET: status = %d, want 200", rec.Code)
	}
	if rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusOK {
		t.Fatalf("lapsed file GET: status = %d, want 200", rec.Code)
	}
	if rec := doAdminRequest(router, http.MethodDelete, "/api/v1/tenants/t1/registries/"+hostedID+"/pypi-packages/my-package/1.0.0", tokenAdmin); rec.Code != http.StatusNoContent {
		t.Fatalf("lapsed admin delete: status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}
}

// Removal is a soft delete: the file leaves the index and every route at
// once, the release is tombstoned so the version cannot be uploaded again,
// and removing it twice is a 404. The content stays in storage.
func TestAdminDelete_SoftRemovesRelease(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})
	blobs := e.blobs.Len()

	path := "/api/v1/tenants/t1/registries/" + hostedID + "/pypi-packages/My_Package/1.0"
	if rec := doAdminRequest(router, http.MethodDelete, path, tokenAdmin); rec.Code != http.StatusNoContent {
		t.Fatalf("admin delete (another spelling of the version): status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doAdminRequest(router, http.MethodDelete, path, tokenAdmin); rec.Code != http.StatusNotFound {
		t.Fatalf("admin delete (already gone): status = %d, want 404", rec.Code)
	}
	if doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test"); len(doc.Files) != 0 || len(doc.Versions) != 0 {
		t.Fatalf("index after removal = %+v, want no files or versions", doc)
	}
	if rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("file after removal: status = %d, want 404", rec.Code)
	}
	if e.blobs.Len() != blobs {
		t.Fatalf("objects = %d, want %d: soft removal keeps the content", e.blobs.Len(), blobs)
	}
	if rec := upload(t, router, uploadSpec{version: "1.0.0.0", filename: "my-package-1.0.0.0.tar.gz"}); rec.Code != http.StatusForbidden {
		t.Fatalf("upload of a removed version (another spelling): status = %d, want 403", rec.Code)
	}

	// Another registry, or a mirror, is not touched by this route.
	mirror := "/api/v1/tenants/t1/registries/" + mirrorID + "/pypi-packages/my-package/1.0.0"
	if rec := doAdminRequest(router, http.MethodDelete, mirror, tokenAdmin); rec.Code != http.StatusConflict {
		t.Fatalf("admin delete on a mirror: status = %d, want 409", rec.Code)
	}
}

// fakeCatalogRecorder is a minimal catalog.Recorder that records every
// RecordCache call for a test to inspect.
type fakeCatalogRecorder struct {
	mu    sync.Mutex
	calls []catalogCall
}

type catalogCall struct {
	key    string
	art    registry.Artifact
	sha256 string
	sri    string
}

func (f *fakeCatalogRecorder) RecordCache(_ context.Context, _, storageKey string, art registry.Artifact, _ int64, sha256, _, sri string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, catalogCall{storageKey, art, sha256, sri})
	return nil
}

func (f *fakeCatalogRecorder) RecordAccess(context.Context, string) error { return nil }

// Uploaded files get a catalog row (the console's package detail page reads
// it), keyed by the content-addressed storage key.
func TestUpload_RecordsCatalogEntry(t *testing.T) {
	e := newEnv(t)
	recorder := &fakeCatalogRecorder{}
	e.deps.Gateway.Catalog = recorder
	router := e.router()

	mustUpload(t, router, uploadSpec{content: []byte("v1")})

	if len(recorder.calls) != 1 {
		t.Fatalf("RecordCache calls = %d, want 1", len(recorder.calls))
	}
	call := recorder.calls[0]
	sha, _, _ := digests([]byte("v1"))
	if call.art.Ecosystem != "pypi-published" || call.art.Name != "my-package" || call.key != pypipackage.BlobKey(hostedID, sha) {
		t.Fatalf("recorded = %+v, want ecosystem pypi-published, name my-package, key %s", call, pypipackage.BlobKey(hostedID, sha))
	}
	if call.sha256 != sha || call.sri == "" {
		t.Fatalf("recorded sha256/sri = %q/%q", call.sha256, call.sri)
	}
}
