package composerhosted_test

import (
	"crypto/sha1" //nolint:gosec // the dist shasum Composer verifies is a sha1
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/composerpackage"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type p2Doc struct {
	Packages map[string][]map[string]any `json:"packages"`
}

func decodeP2(t *testing.T, body []byte, name string) []map[string]any {
	t.Helper()
	var doc p2Doc
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("p2 body is not JSON: %v (%s)", err, body)
	}
	return doc.Packages[name]
}

func TestUploadThenPackagesJSONP2AndZip(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildZip(t, zipSpec{name: "acme/widgets", extra: map[string]any{"require": map[string]any{"php": ">=8.1"}}, dir: "acme-widgets-abc123/"})
		rec := e.upload(t, router, e.hosted, "v1.2.3", zipBytes)
		requireStatus(t, rec, http.StatusCreated)
		var resp map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if resp["name"] != "acme/widgets" || resp["version"] != "v1.2.3" {
			t.Fatalf("upload response = %v", resp)
		}

		rec = get(router, composerPath(hostedSlug, "packages.json"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		var root map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &root); err != nil {
			t.Fatal(err)
		}
		if got, want := root["metadata-url"], publicBase+"/composer/"+hostedSlug+"/p2/%package%.json"; got != want {
			t.Fatalf("metadata-url = %v, want %s", got, want)
		}

		rec = get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		entries := decodeP2(t, rec.Body.Bytes(), "acme/widgets")
		if len(entries) != 1 {
			t.Fatalf("p2 entries = %v", entries)
		}
		entry := entries[0]
		if entry["version"] != "v1.2.3" || entry["version_normalized"] != "1.2.3.0" || entry["name"] != "acme/widgets" {
			t.Fatalf("entry = %v", entry)
		}
		if _, ok := entry["require"]; !ok {
			t.Fatalf("the package's own composer.json fields are missing: %v", entry)
		}
		if tm, _ := entry["time"].(string); !strings.HasSuffix(tm, "+00:00") {
			t.Fatalf("time = %v, want ISO 8601 with offset", entry["time"])
		}
		dist, _ := entry["dist"].(map[string]any)
		wantRef := composerpackage.Reference(sha256Hex(zipBytes))
		wantURL := publicBase + "/composer/" + hostedSlug + "/files/acme/widgets/v1.2.3/" + wantRef + ".zip"
		if dist["type"] != "zip" || dist["url"] != wantURL || dist["reference"] != wantRef {
			t.Fatalf("dist = %v, want zip at %s with reference %s", dist, wantURL, wantRef)
		}
		sum := sha1.Sum(zipBytes) //nolint:gosec // see the import
		if dist["shasum"] != hex.EncodeToString(sum[:]) {
			t.Fatalf("dist shasum = %v, want the sha1 of the zip", dist["shasum"])
		}

		// The dist URL path (after the host) downloads the exact bytes.
		rec = get(router, strings.TrimPrefix(wantURL, publicBase), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if rec.Header().Get("Content-Type") != "application/zip" || rec.Header().Get("Content-Length") != strconv.Itoa(len(zipBytes)) {
			t.Fatalf("zip headers = %v", rec.Header())
		}
		if string(rec.Body.Bytes()) != string(zipBytes) {
			t.Fatal("the downloaded zip differs from the uploaded one")
		}
	})
}

// The plain p2 document holds tagged versions and the ~dev one the branches,
// as on Packagist; a document with no version is a 404.
func TestP2SplitsTaggedAndDevVersions(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		e.mustUpload(t, router, "1.1.0-beta1", pkgZip(t, "acme/widgets"))
		e.mustUpload(t, router, "dev-main", pkgZip(t, "acme/widgets"))
		e.mustUpload(t, router, "2.x-dev", pkgZip(t, "acme/widgets"))

		rec := get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		var tagged []string
		for _, en := range decodeP2(t, rec.Body.Bytes(), "acme/widgets") {
			tagged = append(tagged, en["version"].(string))
		}
		if strings.Join(tagged, ",") != "1.1.0-beta1,1.0.0" {
			t.Fatalf("plain document versions = %v", tagged)
		}

		rec = get(router, composerPath(hostedSlug, "p2/acme/widgets~dev.json"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		var dev []string
		norm := map[string]string{}
		for _, en := range decodeP2(t, rec.Body.Bytes(), "acme/widgets") {
			dev = append(dev, en["version"].(string))
			norm[en["version"].(string)] = en["version_normalized"].(string)
		}
		if strings.Join(dev, ",") != "2.x-dev,dev-main" || norm["dev-main"] != "dev-main" || norm["2.x-dev"] != "2.9999999.9999999.9999999-dev" {
			t.Fatalf("~dev document = %v %v", dev, norm)
		}

		// A package with only tags has no ~dev document.
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/tagged-only"))
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/tagged-only~dev.json"), "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/tagged-only.json"), "kurra_test"), http.StatusOK)
		// Both an unknown package and a malformed path are 404s.
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/nope.json"), "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme.json"), "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/a/b/c.json"), "kurra_test"), http.StatusNotFound)
	})
}

// A version with a slash (a branch name) round-trips through its dist URL.
func TestBranchVersionWithSlashDownloads(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildZip(t, zipSpec{name: "acme/widgets", payload: "branch"})
		e.mustUpload(t, router, "dev-feature/x", zipBytes)
		rec := get(router, composerPath(hostedSlug, "p2/acme/widgets~dev.json"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		dist := decodeP2(t, rec.Body.Bytes(), "acme/widgets")[0]["dist"].(map[string]any)
		rec = get(router, strings.TrimPrefix(dist["url"].(string), publicBase), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != string(zipBytes) {
			t.Fatal("zip differs")
		}
	})
}

// A source URL in the package's own composer.json is not served: kurra holds
// the zip only.
func TestP2DropsSourceAndOverridesDist(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildZip(t, zipSpec{name: "acme/widgets", extra: map[string]any{
			"source": map[string]any{"type": "git", "url": "https://github.com/acme/widgets.git", "reference": "x"},
			"dist":   map[string]any{"type": "zip", "url": "https://evil.example/x.zip"},
		}})
		e.mustUpload(t, router, "1.0.0", zipBytes)
		rec := get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if strings.Contains(rec.Body.String(), "github.com") || strings.Contains(rec.Body.String(), "evil.example") {
			t.Fatalf("p2 leaked a foreign URL: %s", rec.Body.String())
		}
	})
}

func TestDuplicateVersionSemantics(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", buildZip(t, zipSpec{name: "acme/widgets", payload: "one"}))

		for _, c := range []struct{ name, version string }{
			{"same bytes", "1.0.0"}, {"another spelling", "v1.0.0"}, {"padded", "1.0.0.0"},
		} {
			rec := e.upload(t, router, e.hosted, c.version, buildZip(t, zipSpec{name: "acme/widgets", payload: "one"}))
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "previously published") {
				t.Fatalf("%s: status = %d, body = %s; want 409", c.name, rec.Code, rec.Body.String())
			}
		}
		rec := e.upload(t, router, e.hosted, "1.0.0", buildZip(t, zipSpec{name: "acme/widgets", payload: "different"}))
		requireStatus(t, rec, http.StatusConflict)

		// The first upload's bytes still stand.
		rec = get(router, e.zipPath(t, router, "acme/widgets", "1.0.0"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if string(rec.Body.Bytes()) != string(buildZip(t, zipSpec{name: "acme/widgets", payload: "one"})) {
			t.Fatal("a refused duplicate changed the stored zip")
		}

		// The same name and version in another registry is not a duplicate.
		requireStatus(t, e.upload(t, router, e.second, "1.0.0", pkgZip(t, "acme/widgets")), http.StatusCreated)
		requireStatus(t, get(router, composerPath(otherSlug, "p2/acme/widgets.json"), "kurra_test"), http.StatusOK)
	})
}

func TestRemovedVersionCannotBePublishedAgain(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.tombstone("acme/widgets", "1.0.0")
		for _, v := range []string{"1.0.0", "v1.0"} {
			rec := e.upload(t, router, e.hosted, v, pkgZip(t, "acme/widgets"))
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "removed") {
				t.Fatalf("upload of removed %s: status = %d, body = %s", v, rec.Code, rec.Body.String())
			}
		}
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.1", pkgZip(t, "acme/widgets")), http.StatusCreated)
		// The refused uploads left nothing behind.
		requireStatus(t, get(router, composerPath(hostedSlug, "files/acme/widgets/1.0.0.zip"), "kurra_test"), http.StatusNotFound)
	})
}

func TestLicense(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := pkgZip(t, "acme/widgets")
		e.mustUpload(t, router, "1.0.0", zipBytes)

		e.ent.licensed.Store(false)
		rec := e.upload(t, router, e.hosted, "1.0.1", zipBytes)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
			t.Fatalf("unlicensed upload: status = %d, body = %s", rec.Code, rec.Body.String())
		}
		// Reads never check the license.
		requireStatus(t, get(router, composerPath(hostedSlug, "packages.json"), "kurra_test"), http.StatusOK)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test"), http.StatusOK)
		rec = get(router, e.zipPath(t, router, "acme/widgets", "1.0.0"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != string(zipBytes) {
			t.Fatal("zip differs")
		}
	})
}

// The admin route is registry-scoped: an unknown, other-tenant or mirror
// registry is refused, and so is a caller of another tenant.
func TestUploadRouteTargets(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := pkgZip(t, "acme/widgets")

		rec := e.upload(t, router, e.mirror, "1.0.0", zipBytes)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "mirror") {
			t.Fatalf("upload to a mirror: status = %d, body = %s", rec.Code, rec.Body.String())
		}
		requireStatus(t, e.upload(t, router, "00000000-0000-4000-8000-0000000000ff", "1.0.0", zipBytes), http.StatusNotFound)
		requireStatus(t, e.upload(t, router, "not-a-uuid", "1.0.0", zipBytes), http.StatusNotFound)

		// A caller of another tenant addressing this tenant's registry.
		req := newUploadRequest(t, tokenOther, e.uploadPath(e.hosted), "1.0.0", zipBytes)
		if rec := serve(router, req); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
			t.Fatalf("another tenant's upload: status = %d, want 403 or 404", rec.Code)
		}
		// No token.
		req = newUploadRequest(t, "", e.uploadPath(e.hosted), "1.0.0", zipBytes)
		req.Header.Del("Authorization")
		requireStatus(t, serve(router, req), http.StatusUnauthorized)
		// Nothing was stored by any of them.
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test"), http.StatusNotFound)
	})
}

func TestRegistryResolutionAndAuth(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))

		// A reader reads; no token or a wrong one is 401.
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), tokenReader), http.StatusOK)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), ""), http.StatusUnauthorized)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "nope"), http.StatusUnauthorized)
		// An unknown slug and another tenant's slug are the same 404.
		requireStatus(t, get(router, composerPath("nope", "packages.json"), "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, composerPath(hostedSlug, "packages.json"), tokenOther), http.StatusNotFound)
		// The registry root itself is a route, not a redirect.
		requireStatus(t, get(router, "/composer/"+hostedSlug, "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, "/composer/nope", "kurra_test"), http.StatusNotFound)
		// Unrecognized hosted paths are 404s.
		for _, p := range []string{"dist/abc", "api/security-advisories", "p2/acme/widgets.txt", "files/acme/widgets", "files/acme/widgets/1.0.0.tar", "files/acme/widgets/9.9.9.zip", "other.json"} {
			requireStatus(t, get(router, composerPath(hostedSlug, p), "kurra_test"), http.StatusNotFound)
		}
		// A hosted registry advertises no advisory API: a POST to it is a
		// refused write, not a lookup.
		req := httptest.NewRequest(http.MethodPost, composerPath(hostedSlug, "api/security-advisories/"), strings.NewReader("packages[]=acme/widgets"))
		req.SetBasicAuth("token", "kurra_test")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		requireStatus(t, serve(router, req), http.StatusMethodNotAllowed)
	})
}

// Hosted and mirror slugs are different registries: a hosted slug never
// answers for the mirror's address, and a removed registry is gone at once.
func TestRemovedRegistryIsNotFound(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test"), http.StatusOK)
		e.removeRegistry()
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, composerPath(hostedSlug, "files/acme/widgets/1.0.0.zip"), "kurra_test"), http.StatusNotFound)
	})
}

// The old unprefixed routes no longer exist, and a hosted miss never reaches
// the mirror's upstream.
func TestNoFallThroughAndNoUnprefixedRoutes(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		before := e.upstreamHits.Load()

		// "mirrored/pkg" exists upstream; the hosted registry does not have
		// it, so it is a miss, with no upstream request.
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/mirrored/pkg.json"), "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/mirrored/pkg~dev.json"), "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, composerPath(hostedSlug, "packages.json")+"/../x", "kurra_test"), http.StatusBadRequest)
		if got := e.upstreamHits.Load(); got != before {
			t.Fatalf("a hosted miss made %d upstream requests", got-before)
		}

		// A removed or never-uploaded name stays a 404 after an upload of
		// another version of it.
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "mirrored/pkg"))
		requireStatus(t, get(router, composerPath(hostedSlug, "files/mirrored/pkg/2.0.0.zip"), "kurra_test"), http.StatusNotFound)
		if got := e.upstreamHits.Load(); got != before {
			t.Fatalf("a hosted miss made %d upstream requests", got-before)
		}

		// The earlier unprefixed addressing is gone: the first segment is a
		// slug, so these are the slug lookup's 404, never a file or a mirror.
		for _, p := range []string{"/composer/packages.json", "/composer/p2/mirrored/pkg.json"} {
			requireStatus(t, get(router, p, "kurra_test"), http.StatusNotFound)
		}
		if got := e.upstreamHits.Load(); got != before {
			t.Fatalf("unprefixed requests made %d upstream requests", got-before)
		}
	})
}

// The mirror keeps its own behaviour and URLs, built on the base URL.
func TestMirrorRegistryStillProxies(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		rec := get(router, composerPath(mirrorSlug, "packages.json"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if !strings.Contains(rec.Body.String(), publicBase+"/composer/"+mirrorSlug+"/p2/%package%.json") {
			t.Fatalf("mirror packages.json = %s", rec.Body.String())
		}
		rec = get(router, composerPath(mirrorSlug, "p2/mirrored/pkg.json"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		dist := decodeP2(t, rec.Body.Bytes(), "mirrored/pkg")[0]["dist"].(map[string]any)
		url := dist["url"].(string)
		if !strings.HasPrefix(url, publicBase+"/composer/"+mirrorSlug+"/dist/") {
			t.Fatalf("mirror dist url = %s", url)
		}
		rec = get(router, strings.TrimPrefix(url, publicBase), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != "mirror-zip" {
			t.Fatalf("mirror dist body = %q", rec.Body.String())
		}
		// A mirror has no hosted routes.
		requireStatus(t, get(router, composerPath(mirrorSlug, "files/mirrored/pkg/1.0.0.zip"), "kurra_test"), http.StatusNotFound)
	})
}

// The generated URLs are built on the configured base URL, never the
// request's Host.
func TestGeneratedURLsUseBaseURLNotHost(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))

	for _, path := range []string{"packages.json", "p2/acme/widgets.json"} {
		req := httptest.NewRequest(http.MethodGet, composerPath(hostedSlug, path), nil)
		req.Host = "attacker.example"
		req.Header.Set("X-Forwarded-Host", "attacker.example")
		req.SetBasicAuth("token", "kurra_test")
		rec := serve(router, req)
		requireStatus(t, rec, http.StatusOK)
		if strings.Contains(rec.Body.String(), "attacker.example") || !strings.Contains(rec.Body.String(), publicBase) {
			t.Fatalf("%s names the request's host: %s", path, rec.Body.String())
		}
	}
}
