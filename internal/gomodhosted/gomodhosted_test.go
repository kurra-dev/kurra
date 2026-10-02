package gomodhosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/gomodpackage"
)

const testModule = "example.com/acme/foo"

func TestUpload_ThenGetInfoModZip(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")
		rec := e.upload(t, router, e.hosted, testModule, "v1.0.0", zipBytes)
		requireStatus(t, rec, http.StatusCreated)
		var created struct {
			OK              bool
			Module, Version string
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || !created.OK || created.Module != testModule || created.Version != "v1.0.0" {
			t.Fatalf("upload body = %s", rec.Body.String())
		}

		rec = get(router, moduleURL(hostedSlug, testModule, "v1.0.0.info"))
		requireStatus(t, rec, http.StatusOK)
		var info struct{ Version string }
		if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil || info.Version != "v1.0.0" {
			t.Fatalf("info doc = %s, want Version v1.0.0", rec.Body.String())
		}

		rec = get(router, moduleURL(hostedSlug, testModule, "v1.0.0.mod"))
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != "module example.com/acme/foo\n\ngo 1.21\n" {
			t.Fatalf("mod = %q", rec.Body.String())
		}

		rec = get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip"))
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), zipBytes) {
			t.Fatalf("zip GET returned %d bytes, want the uploaded %d", rec.Body.Len(), len(zipBytes))
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(zipBytes)) {
			t.Errorf("Content-Length = %q, want %d", got, len(zipBytes))
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("a hosted read reached the upstream %d times", e.upstreamHits.Load())
		}
	})
}

func TestUpload_VersionListAndLatest(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"v1.1.0", "v1.0.0", "v1.2.0-rc.1"} {
			e.mustUpload(t, router, testModule, v, buildModuleZip(t, testModule, v))
		}

		rec := get(router, goPath(hostedSlug, testModule+"/@v/list"))
		requireStatus(t, rec, http.StatusOK)
		if got, want := rec.Body.String(), "v1.0.0\nv1.1.0\nv1.2.0-rc.1\n"; got != want {
			t.Fatalf("@v/list = %q, want %q (semver order)", got, want)
		}

		rec = get(router, goPath(hostedSlug, testModule+"/@latest"))
		requireStatus(t, rec, http.StatusOK)
		var latest struct{ Version string }
		if err := json.Unmarshal(rec.Body.Bytes(), &latest); err != nil || latest.Version != "v1.1.0" {
			t.Fatalf("@latest = %s, want v1.1.0 (highest release)", rec.Body.String())
		}
	})
}

// A module that has only prereleases resolves @latest to the highest one.
func TestLatest_OnlyPrereleases(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"v1.0.0-alpha", "v1.0.0-beta"} {
			e.mustUpload(t, router, testModule, v, buildModuleZip(t, testModule, v))
		}
		rec := get(router, goPath(hostedSlug, testModule+"/@latest"))
		requireStatus(t, rec, http.StatusOK)
		if !strings.Contains(rec.Body.String(), `"v1.0.0-beta"`) {
			t.Fatalf("@latest = %s, want v1.0.0-beta", rec.Body.String())
		}
	})
}

// The wire form escapes uppercase letters as "!" plus the lowercase letter, in
// the module path and in the version.
func TestUpload_EscapedModulePathAndVersion(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const mod = "example.com/Acme/Foo"
		e.mustUpload(t, router, mod, "v1.0.0-RC1", buildModuleZip(t, mod, "v1.0.0-RC1"))

		const escaped = "example.com/!acme/!foo"
		rec := get(router, moduleURL(hostedSlug, escaped, "v1.0.0-%21r%21c1.info"))
		requireStatus(t, rec, http.StatusOK)
		if !strings.Contains(rec.Body.String(), `"v1.0.0-RC1"`) {
			t.Fatalf("info = %s, want version v1.0.0-RC1", rec.Body.String())
		}
		requireStatus(t, get(router, moduleURL(hostedSlug, escaped, "v1.0.0-%21r%21c1.mod")), http.StatusOK)
		requireStatus(t, get(router, moduleURL(hostedSlug, escaped, "v1.0.0-%21r%21c1.zip")), http.StatusOK)

		rec = get(router, goPath(hostedSlug, escaped+"/@v/list"))
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != "v1.0.0-RC1\n" {
			t.Fatalf("@v/list = %q, want the unescaped version", rec.Body.String())
		}

		// Module paths are case sensitive: the lowercase path is another module.
		requireStatus(t, get(router, goPath(hostedSlug, "example.com/acme/foo/@v/list")), http.StatusNotFound)
	})
}

// A +incompatible version is stored and served as spelled, and a zip without
// go.mod is served the go.mod the go command would synthesize.
func TestUpload_IncompatibleVersion(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const mod = "example.com/legacy"
		const version = "v2.0.0+incompatible"
		e.mustUpload(t, router, mod, version, buildModuleZipFiles(t, mod, version, map[string]string{"foo.go": "package foo\n"}))

		rec := get(router, moduleURL(hostedSlug, mod, version+".mod"))
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != "module example.com/legacy\n" {
			t.Fatalf("mod = %q, want the synthesized go.mod", rec.Body.String())
		}
		rec = get(router, goPath(hostedSlug, mod+"/@v/list"))
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != version+"\n" {
			t.Fatalf("@v/list = %q", rec.Body.String())
		}
		requireStatus(t, get(router, moduleURL(hostedSlug, mod, version+".zip")), http.StatusOK)
	})
}

func TestUpload_DuplicateVersionIs409AndKeepsOriginal(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")
		e.mustUpload(t, router, testModule, "v1.0.0", zipBytes)

		other := buildModuleZipWith(t, testModule, "v1.0.0", "1.22", "package foo // different bytes\n")
		for name, body := range map[string][]byte{"different bytes": other, "identical bytes": zipBytes} {
			rec := e.upload(t, router, e.hosted, testModule, "v1.0.0", body)
			if rec.Code != http.StatusConflict {
				t.Fatalf("%s: status = %d, want 409, body = %s", name, rec.Code, rec.Body.String())
			}
		}
		assertServesOriginal(t, e, zipBytes, "module example.com/acme/foo\n\ngo 1.21\n")
	})
}

func assertServesOriginal(t *testing.T, e *env, zipBytes []byte, goMod string) {
	t.Helper()
	router := e.router()
	rec := get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip"))
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), zipBytes) {
		t.Fatalf("original zip: status = %d, len = %d, want 200 and the original %d bytes", rec.Code, rec.Body.Len(), len(zipBytes))
	}
	rec = get(router, moduleURL(hostedSlug, testModule, "v1.0.0.mod"))
	if rec.Code != http.StatusOK || rec.Body.String() != goMod {
		t.Fatalf("original mod: status = %d, body = %q, want %q", rec.Code, rec.Body.String(), goMod)
	}
}

// A version removed earlier is never uploaded again, whatever its bytes.
func TestUpload_TombstonedVersionIs409(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.tombstone(testModule, "v1.0.0")
		rec := e.upload(t, router, e.hosted, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "removed") {
			t.Fatalf("body = %s, want the removal named", rec.Body.String())
		}
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusNotFound)
		// The rest of the module is not blocked.
		e.mustUpload(t, router, testModule, "v1.0.1", buildModuleZip(t, testModule, "v1.0.1"))
	})
}

// failingPublishStore fails PublishVersion with a non-duplicate error once
// fail is set.
type failingPublishStore struct {
	*fakeStore
	fail bool
}

var errPublishFailed = errors.New("database unavailable")

func (f *failingPublishStore) PublishVersion(ctx context.Context, tenantID, registryID, escapedModule string, v gomodpackage.Version, store func(ctx context.Context) error) (gomodpackage.Package, gomodpackage.Version, error) {
	if f.fail {
		return gomodpackage.Package{}, gomodpackage.Version{}, errPublishFailed
	}
	return f.fakeStore.PublishVersion(ctx, tenantID, registryID, escapedModule, v, store)
}

// An upload that fails for any reason other than a duplicate must not
// overwrite or delete the zip already stored for that version.
func TestUpload_FailedUploadKeepsOriginal(t *testing.T) {
	e := newEnv(t)
	packages := &failingPublishStore{fakeStore: e.fake}
	e.handler.Store = packages
	router := e.router()

	zipBytes := buildModuleZip(t, testModule, "v1.0.0")
	e.mustUpload(t, router, testModule, "v1.0.0", zipBytes)

	packages.fail = true
	other := buildModuleZipWith(t, testModule, "v1.0.0", "1.22", "package foo // different bytes\n")
	requireStatus(t, e.upload(t, router, e.hosted, testModule, "v1.0.0", other), http.StatusInternalServerError)
	packages.fail = false

	assertServesOriginal(t, e, zipBytes, "module example.com/acme/foo\n\ngo 1.21\n")
}

func TestUpload_UnlicensedOrgForbidden(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.ent.licensed.Store(false)
		rec := e.upload(t, e.router(), e.hosted, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
		requireStatus(t, rec, http.StatusForbidden)
		if !strings.Contains(rec.Body.String(), "not licensed") {
			t.Fatalf("body = %s, want the license named", rec.Body.String())
		}
	})
}

// A license that lapses after an upload stops further uploads but never
// reads: the module keeps resolving through the proxy routes.
func TestUpload_LapsedLicenseKeepsReads(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")
		e.mustUpload(t, router, testModule, "v1.0.0", zipBytes)

		e.ent.licensed.Store(false)

		rec := e.upload(t, router, e.hosted, testModule, "v1.1.0", buildModuleZip(t, testModule, "v1.1.0"))
		requireStatus(t, rec, http.StatusForbidden)

		assertServesOriginal(t, e, zipBytes, "module example.com/acme/foo\n\ngo 1.21\n")
		rec = get(router, goPath(hostedSlug, testModule+"/@v/list"))
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "v1.0.0" {
			t.Fatalf("@v/list after lapse: status = %d, body = %q, want only v1.0.0", rec.Code, rec.Body.String())
		}
		requireStatus(t, get(router, goPath(hostedSlug, testModule+"/@latest")), http.StatusOK)
	})
}
