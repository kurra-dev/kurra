package pypihosted_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
)

// adminCases runs a test against the in-memory store and, when a database is
// available, the Postgres one.
func adminCases(t *testing.T, fn func(t *testing.T, e *env)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) { fn(t, newEnv(t)) })
	t.Run("postgres", func(t *testing.T) { fn(t, newPostgresEnv(t)) })
}

// pkgURL is the admin route of a project of the hosted registry.
func (e *env) pkgURL(name string, parts ...string) string {
	return "/api/v1/tenants/" + e.tenant + "/registries/" + e.hosted + "/pypi-packages/" + name + joinParts(parts)
}

func joinParts(parts []string) string {
	out := ""
	for _, p := range parts {
		out += "/" + p
	}
	return out
}

// adminDo calls an admin route with a token.
func (e *env) adminDo(method, path, token string) *httptest.ResponseRecorder {
	if method == http.MethodPost {
		return adminPost(e.router(), path, token, "")
	}
	return doAdminRequest(e.router(), method, path, token)
}

func (e *env) mustAdmin(t *testing.T, want int, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	rec := e.adminDo(method, path, token)
	if rec.Code != want {
		t.Fatalf("%s %s: status = %d, want %d, body = %s", method, path, rec.Code, want, rec.Body.String())
	}
	return rec
}

func uploadSdistAndWheel(t *testing.T, e *env, name, version string) {
	t.Helper()
	router := e.router()
	mustUpload(t, router, uploadSpec{name: name, version: version, content: []byte("sdist " + name + version)})
	mustUpload(t, router, uploadSpec{name: name, version: version, filetype: "bdist_wheel", content: buildWheel(t, strings.ReplaceAll(name, "-", "_"), version, ">=3.9")})
}

// Removing a release takes it out of the index, the file, its .metadata and
// provenance routes at once, never reaches the public mirror, keeps the
// content, and leaves a project with no files answering 200. The version
// cannot be published again in any spelling of it.
func TestAdmin_RemoveReleaseIsGoneEverywhere(t *testing.T) {
	adminCases(t, func(t *testing.T, e *env) {
		router := e.router()
		uploadSdistAndWheel(t, e, "my-package", "1.0.0")
		mustUpload(t, router, uploadSpec{name: "my-package", version: "2.0.0"})
		blobs := e.blobs.Len()

		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0"), tokenAdmin)

		doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test")
		if len(doc.Files) != 1 || doc.Files[0].Filename != "my-package-2.0.0.tar.gz" || len(doc.Versions) != 1 {
			t.Fatalf("index = %+v, want only 2.0.0", doc)
		}
		wheel := "my_package-1.0.0-py3-none-any.whl"
		for _, path := range []string{
			"/pypi/main/files/my-package/my-package-1.0.0.tar.gz",
			"/pypi/main/files/my-package/" + wheel,
			"/pypi/main/files/my-package/" + wheel + ".metadata",
			"/pypi/main/integrity/my-package/1.0.0/" + wheel + "/provenance",
		} {
			if rec := get(router, path, "kurra_test"); rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
			}
			if rec := send(router, http.MethodHead, path, nil); rec.Code != http.StatusNotFound {
				t.Fatalf("HEAD %s: status = %d, want 404", path, rec.Code)
			}
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("the public mirror got %d requests, want 0", e.upstreamHits.Load())
		}
		if e.blobs.Len() != blobs {
			t.Fatalf("objects = %d, want %d: removal keeps the content", e.blobs.Len(), blobs)
		}

		// Every spelling of the version is refused; a different version is
		// not (1.0.0.post0 is not 1.0).
		for _, version := range []string{"1.0.0", "1.0", "01.0", "1.0.0.0", "v1.0"} {
			rec := upload(t, router, uploadSpec{name: "my-package", version: version, filename: "my-package-" + version + ".zip"})
			if rec.Code != http.StatusForbidden {
				t.Fatalf("upload of removed version spelled %q: status = %d, want 403 (body %s)", version, rec.Code, rec.Body.String())
			}
		}
		for _, version := range []string{"1.0", "01.0", "1.0.0.0"} {
			rec := upload(t, router, uploadSpec{name: "my-package", version: version, filetype: "bdist_wheel", filename: "my_package-" + version + "-py3-none-any.whl", content: buildWheel(t, "my_package", version, ">=3")})
			if rec.Code != http.StatusForbidden {
				t.Fatalf("upload of removed version spelled %q: status = %d, want 403 (body %s)", version, rec.Code, rec.Body.String())
			}
		}
		mustUpload(t, router, uploadSpec{name: "my-package", version: "1.0.0.post0"})
		// The removed filename is refused even with the same bytes.
		rec := upload(t, router, uploadSpec{name: "my-package", version: "1.0.0", content: []byte("sdist my-package1.0.0")})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "removed") {
			t.Fatalf("re-upload of the removed filename: status = %d, body = %s", rec.Code, rec.Body.String())
		}

		// A project whose releases are all removed answers 200 with nothing.
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "2.0.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0.post0"), tokenAdmin)
		doc = getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test")
		if len(doc.Files) != 0 || len(doc.Versions) != 0 {
			t.Fatalf("index = %+v, want an empty project", doc)
		}
		if rec := get(router, "/pypi/main/simple/never-published/", "kurra_test"); rec.Code != http.StatusNotFound {
			t.Fatalf("an unknown project: status = %d, want 404", rec.Code)
		}
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.pkgURL("my-package", "2.0.0"), tokenAdmin)
	})
}

// Removing one file leaves the release and its other files, records the
// filename for good, and does not tombstone the version.
func TestAdmin_RemoveFile(t *testing.T) {
	adminCases(t, func(t *testing.T, e *env) {
		router := e.router()
		uploadSdistAndWheel(t, e, "my-package", "1.0.0")
		wheel := "my_package-1.0.0-py3-none-any.whl"

		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "files", wheel), tokenAdmin)

		doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test")
		if len(doc.Files) != 1 || doc.Files[0].Filename != "my-package-1.0.0.tar.gz" || len(doc.Versions) != 1 {
			t.Fatalf("index = %+v, want only the sdist", doc)
		}
		for _, path := range []string{"/pypi/main/files/my-package/" + wheel, "/pypi/main/files/my-package/" + wheel + ".metadata"} {
			if rec := get(router, path, "kurra_test"); rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
			}
		}
		if rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusOK {
			t.Fatalf("the release's other file: status = %d, want 200", rec.Code)
		}

		// The filename is not reusable, with the same bytes or others.
		for _, content := range [][]byte{buildWheel(t, "my_package", "1.0.0", ">=3.9"), buildWheel(t, "my_package", "1.0.0", ">=3.8")} {
			rec := upload(t, router, uploadSpec{name: "my-package", filetype: "bdist_wheel", content: content})
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "removed") {
				t.Fatalf("re-upload of the removed filename: status = %d, body = %s", rec.Code, rec.Body.String())
			}
		}
		// The release is not tombstoned: another file of it uploads.
		mustUpload(t, router, uploadSpec{name: "my-package", filetype: "bdist_wheel", pyversion: "py2", filename: "my_package-1.0.0-py2-none-any.whl", content: buildWheel(t, "my_package", "1.0.0", ">=2")})

		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.pkgURL("my-package", "files", wheel), tokenAdmin)
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.pkgURL("my-package", "files", "nope.whl"), tokenAdmin)
	})
}

// Removing a project removes every release; the name stays the registry's
// and a new version publishes.
func TestAdmin_RemoveProject(t *testing.T) {
	adminCases(t, func(t *testing.T, e *env) {
		router := e.router()
		uploadSdistAndWheel(t, e, "my-package", "1.0.0")
		mustUpload(t, router, uploadSpec{name: "my-package", version: "2.0.0"})

		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("My_Package"), tokenAdmin)

		if doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test"); len(doc.Files) != 0 || len(doc.Versions) != 0 {
			t.Fatalf("index = %+v, want an empty project", doc)
		}
		for _, v := range []string{"1.0.0", "2.0.0"} {
			if rec := upload(t, router, uploadSpec{name: "my-package", version: v, filename: "my-package-" + v + ".zip"}); rec.Code != http.StatusForbidden {
				t.Fatalf("upload of removed %s: status = %d, want 403", v, rec.Code)
			}
		}
		mustUpload(t, router, uploadSpec{name: "my-package", version: "3.0.0"})
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package"), tokenAdmin)
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.pkgURL("my-package"), tokenAdmin)
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("the public mirror got %d requests, want 0", e.upstreamHits.Load())
		}
	})
}

type adminResult struct {
	Name     string   `json:"name"`
	State    string   `json:"state"`
	Versions []string `json:"versions"`
	Files    []string `json:"files"`
}

func decodeResult(t *testing.T, rec *httptest.ResponseRecorder) adminResult {
	t.Helper()
	var r adminResult
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return r
}

// Removal, yank and unyank need pypi:delete, which pypi:publish does not
// imply; restore stays registries:admin.
func TestAdmin_RemovalNeedsPyPIDelete(t *testing.T) {
	e := newEnv(t)
	uploadSdistAndWheel(t, e, "my-package", "1.0.0")
	wheel := "my_package-1.0.0-py3-none-any.whl"

	for _, path := range []string{e.pkgURL("my-package", "1.0.0"), e.pkgURL("my-package", "files", wheel), e.pkgURL("my-package")} {
		e.mustAdmin(t, http.StatusForbidden, http.MethodDelete, path, "kurra_test")
	}
	for _, action := range []string{"yank", "unyank"} {
		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, e.pkgURL("my-package", "1.0.0", action), "kurra_test")
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("my-package", "1.0.0", action), tokenDeleter)
	}
	e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenDeleter)
	e.mustAdmin(t, http.StatusForbidden, http.MethodPost, e.pkgURL("my-package", "1.0.0", "restore"), tokenDeleter)
	e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("my-package", "1.0.0", "restore"), tokenAdmin)
}

// Restore brings a release back inside the retention window: served and
// indexed again and its tombstone cleared (so another file uploads). Outside
// the window, after a purge, or for a release that was never removed it is a
// 409; it needs registries:admin.
func TestAdmin_RestoreRelease(t *testing.T) {
	adminCases(t, func(t *testing.T, e *env) {
		router := e.router()
		uploadSdistAndWheel(t, e, "my-package", "1.0.0")
		sdist := "/pypi/main/files/my-package/my-package-1.0.0.tar.gz"
		restore := e.pkgURL("my-package", "1.0", "restore")

		e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin) // not removed
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenAdmin)
		if rec := get(router, sdist, "kurra_test"); rec.Code != http.StatusNotFound {
			t.Fatalf("removed file: status = %d", rec.Code)
		}

		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, restore, "kurra_test") // pypi:publish is not registries:admin
		e.mustAdmin(t, http.StatusNotFound, http.MethodPost, e.pkgURL("my-package", "9.9.9", "restore"), tokenAdmin)
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodPost, restore, tokenAdmin))
		if res.Name != "my-package" || res.State != "ready" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("restore result = %+v", res)
		}
		doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test")
		if len(doc.Files) != 2 || len(doc.Versions) != 1 {
			t.Fatalf("index after the restore = %+v, want both files", doc)
		}
		if rec := get(router, sdist, "kurra_test"); rec.Code != http.StatusOK {
			t.Fatalf("restored file: status = %d, want 200", rec.Code)
		}
		if rec := get(router, "/pypi/main/files/my-package/my_package-1.0.0-py3-none-any.whl.metadata", "kurra_test"); rec.Code != http.StatusOK {
			t.Fatalf("restored .metadata: status = %d, want 200", rec.Code)
		}
		mustUpload(t, router, uploadSpec{name: "my-package", filetype: "bdist_wheel", pyversion: "py2", filename: "my_package-1.0.0-py2-none-any.whl", content: buildWheel(t, "my_package", "1.0.0", ">=2")})
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin) // active again

		// Past the retention period (30 days).
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenAdmin)
		e.ageRemovals("my-package", 31*24*time.Hour)
		rec := e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin)
		if !strings.Contains(rec.Body.String(), "retention") {
			t.Fatalf("restore after retention: body = %s", rec.Body.String())
		}
		if rec := get(router, sdist, "kurra_test"); rec.Code != http.StatusNotFound {
			t.Fatalf("file after a refused restore: status = %d, want 404", rec.Code)
		}

		// After a purge.
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("my-package", "1.0.0", "purge"), tokenAdmin)
		rec = e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin)
		if !strings.Contains(rec.Body.String(), "purged") {
			t.Fatalf("restore after purge: body = %s", rec.Body.String())
		}
	})
}

// A file removed on its own restores within the window, and one removed with
// its release only through the release.
func TestAdmin_RestoreFile(t *testing.T) {
	adminCases(t, func(t *testing.T, e *env) {
		router := e.router()
		uploadSdistAndWheel(t, e, "my-package", "1.0.0")
		wheel := "my_package-1.0.0-py3-none-any.whl"
		restore := e.pkgURL("my-package", "files", wheel, "restore")

		e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin) // ready
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "files", wheel), tokenAdmin)
		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, restore, "kurra_test")
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodPost, restore, tokenAdmin))
		if res.State != "ready" || len(res.Files) != 1 || res.Files[0] != wheel {
			t.Fatalf("restore result = %+v", res)
		}
		if rec := get(router, "/pypi/main/files/my-package/"+wheel, "kurra_test"); rec.Code != http.StatusOK {
			t.Fatalf("restored file: status = %d, want 200", rec.Code)
		}

		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "files", wheel), tokenAdmin)
		e.ageRemovals("my-package", 31*24*time.Hour)
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin)

		// A file of a removed release is restored through the release.
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, e.pkgURL("my-package", "files", "my-package-1.0.0.tar.gz", "restore"), tokenAdmin)
		e.mustAdmin(t, http.StatusNotFound, http.MethodPost, e.pkgURL("my-package", "files", "nope.whl", "restore"), tokenAdmin)
	})
}

// Purge deletes the content that no other file references, keeps the
// permanent tombstone and the filenames, is repeatable, and needs
// registries:hard_delete.
func TestAdmin_PurgeDeletesOnlyUnreferencedBlobs(t *testing.T) {
	adminCases(t, func(t *testing.T, e *env) {
		router := e.router()
		shared := []byte("identical bytes in two projects")
		mustUpload(t, router, uploadSpec{name: "one-pkg", content: shared})
		mustUpload(t, router, uploadSpec{name: "two-pkg", content: shared})
		uploadSdistAndWheel(t, e, "my-package", "1.0.0") // sdist, wheel and its metadata: 3 objects
		base := e.blobs.Len()
		if base != 4 {
			t.Fatalf("objects = %d, want 4 (one shared, sdist, wheel, metadata)", base)
		}

		purge := e.pkgURL("my-package", "1.0.0", "purge")
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, purge, tokenAdmin) // not removed
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, purge, "kurra_test") // pypi:publish is not registries:hard_delete
		if e.blobs.Len() != base {
			t.Fatalf("a refused purge deleted objects: %d, want %d", e.blobs.Len(), base)
		}
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodPost, purge, tokenAdmin))
		if res.State != "purged" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("purge result = %+v", res)
		}
		if e.blobs.Len() != base-3 {
			t.Fatalf("objects = %d, want %d: the release's three objects are gone", e.blobs.Len(), base-3)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, purge, tokenAdmin) // repeatable

		// The permanent record: neither the version nor the filename comes back.
		if rec := upload(t, router, uploadSpec{name: "my-package", version: "1", filename: "my-package-1.zip"}); rec.Code != http.StatusForbidden {
			t.Fatalf("upload of the purged version: status = %d, want 403", rec.Code)
		}
		if rec := upload(t, router, uploadSpec{name: "my-package", content: []byte("new")}); rec.Code != http.StatusBadRequest {
			t.Fatalf("upload of the purged filename: status = %d, want 400", rec.Code)
		}

		// The shared object stays until the last file using it is purged.
		for _, name := range []string{"one-pkg", "two-pkg"} {
			e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL(name, "1.0.0"), tokenAdmin)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("one-pkg", "1.0.0", "purge"), tokenAdmin)
		if e.blobs.Len() != 1 {
			t.Fatalf("objects = %d, want the shared one kept while two-pkg references it", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("two-pkg", "purge"), tokenAdmin) // whole project
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want none after the last reference was purged", e.blobs.Len())
		}
	})
}

// Purging one file deletes its objects only when nothing else uses them.
func TestAdmin_PurgeFileAndProject(t *testing.T) {
	adminCases(t, func(t *testing.T, e *env) {
		uploadSdistAndWheel(t, e, "my-package", "1.0.0")
		wheel := "my_package-1.0.0-py3-none-any.whl"
		purge := e.pkgURL("my-package", "files", wheel, "purge")

		e.mustAdmin(t, http.StatusConflict, http.MethodPost, purge, tokenAdmin) // ready
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "files", wheel), tokenAdmin)
		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, purge, "kurra_test")
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodPost, purge, tokenAdmin))
		if res.State != "purged" || len(res.Files) != 1 || res.Files[0] != wheel {
			t.Fatalf("purge result = %+v", res)
		}
		if e.blobs.Len() != 1 {
			t.Fatalf("objects = %d, want only the sdist left", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, purge, tokenAdmin)
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, e.pkgURL("my-package", "files", wheel, "restore"), tokenAdmin)

		// A project with an active release cannot be purged.
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, e.pkgURL("my-package", "purge"), tokenAdmin)
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package"), tokenAdmin)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("my-package", "purge"), tokenAdmin)
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want none", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusNotFound, http.MethodPost, e.pkgURL("never-there", "purge"), tokenAdmin)
	})
}

// Removal, restore and purge are not gated on the hosted-registry license;
// an upload is.
func TestAdmin_AllowedDuringLicenseLapse(t *testing.T) {
	adminCases(t, func(t *testing.T, e *env) {
		router := e.router()
		uploadSdistAndWheel(t, e, "my-package", "1.0.0")
		mustUpload(t, router, uploadSpec{name: "my-package", version: "2.0.0"})
		e.ent.licensed = false

		if rec := upload(t, router, uploadSpec{name: "my-package", version: "3.0.0"}); rec.Code != http.StatusForbidden {
			t.Fatalf("unlicensed upload: status = %d, want 403", rec.Code)
		}
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("my-package", "1.0.0", "restore"), tokenAdmin)
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "files", "my-package-2.0.0.tar.gz"), tokenAdmin)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("my-package", "files", "my-package-2.0.0.tar.gz", "restore"), tokenAdmin)
		e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("my-package", "1.0.0", "purge"), tokenAdmin)
		if rec := get(router, "/pypi/main/files/my-package/my-package-2.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusOK {
			t.Fatalf("reads under a lapse: status = %d, want 200", rec.Code)
		}
	})
}

// The admin routes stay inside the tenant and the hosted registry.
func TestAdmin_TenantAndRegistryScope(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	uploadSdistAndWheel(t, e, "my-package", "1.0.0")
	t2 := e.addHosted("t2", "main")

	// The path names another tenant than the token's.
	for _, c := range []struct{ method, tail, token string }{
		{http.MethodDelete, "/1.0.0", tokenAdmin},
		{http.MethodDelete, "", tokenAdmin},
		{http.MethodDelete, "/files/my-package-1.0.0.tar.gz", tokenAdmin},
		{http.MethodPost, "/1.0.0/restore", tokenAdmin},
		{http.MethodPost, "/1.0.0/purge", tokenAdmin},
	} {
		path := "/api/v1/tenants/t2/registries/" + t2.ID + "/pypi-packages/my-package" + c.tail
		if rec := e.adminDo(c.method, path, c.token); rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s with a t1 token: status = %d, want 403", c.method, path, rec.Code)
		}
	}
	// A t2 token against t1's registry.
	if rec := e.adminDo(http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenOther); rec.Code != http.StatusForbidden {
		t.Fatalf("t2 token on t1: status = %d, want 403", rec.Code)
	}
	// t1's registry id under t1's own path but t2's registry: not found.
	foreign := "/api/v1/tenants/t1/registries/" + t2.ID + "/pypi-packages/my-package/1.0.0"
	if rec := e.adminDo(http.MethodDelete, foreign, tokenAdmin); rec.Code != http.StatusNotFound {
		t.Fatalf("t2's registry under t1's path: status = %d, want 404", rec.Code)
	}
	// The mirror registry holds nothing removable.
	mirror := "/api/v1/tenants/t1/registries/" + mirrorID + "/pypi-packages/my-package/1.0.0"
	if rec := e.adminDo(http.MethodDelete, mirror, tokenAdmin); rec.Code != http.StatusConflict {
		t.Fatalf("a mirror: status = %d, want 409", rec.Code)
	}
	// Nothing happened to t1's release, and t2's registry has no such name.
	if rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusOK {
		t.Fatalf("t1's file after the refused calls: status = %d, want 200", rec.Code)
	}
	if rec := e.adminDo(http.MethodDelete, "/api/v1/tenants/t2/registries/"+t2.ID+"/pypi-packages/my-package/1.0.0", tokenOther); rec.Code == http.StatusNoContent {
		t.Fatalf("t2 removed a release it never had")
	}
}

// The same project in two hosted registries of a tenant is two projects: a
// removal in one leaves the other.
func TestAdmin_RemovalIsPerRegistry(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	other := e.addHosted("t1", "second")
	mustUpload(t, router, uploadSpec{})
	mustUpload(t, router, uploadSpec{slug: "second"})

	e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenAdmin)
	if rec := get(router, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("removed in main: status = %d", rec.Code)
	}
	if rec := get(router, "/pypi/second/files/my-package/my-package-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusOK {
		t.Fatalf("the other registry's file: status = %d, want 200", rec.Code)
	}
	if rec := upload(t, router, uploadSpec{slug: "second", version: "1.0", filename: "my-package-1.0.zip"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("a second sdist in the untouched registry: status = %d", rec.Code)
	}
	_ = other
}

// Removal, restore and purge are audited through the governance seam, with
// the administrator as the actor.
func TestAdmin_Audit(t *testing.T) {
	e := newEnv(t)
	gov := &fakeGovernance{}
	e.handler.Governance = gov
	uploadSdistAndWheel(t, e, "my-package", "1.0.0")
	wheel := "my_package-1.0.0-py3-none-any.whl"

	e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "files", wheel), tokenAdmin)
	e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("my-package", "files", wheel, "restore"), tokenAdmin)
	e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package"), tokenAdmin)
	e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("my-package", "1.0.0", "restore"), tokenAdmin)
	e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenAdmin)
	e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("my-package", "1.0.0", "purge"), tokenAdmin)

	want := []string{
		"publish", "publish",
		"delete", "change:" + audit.ActionHostedRestore,
		"delete", "change:" + audit.ActionHostedRestore,
		"delete", "change:" + audit.ActionHostedPurge,
	}
	if got := gov.kinds(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for _, ev := range gov.events[2:] {
		if !strings.Contains(ev.Detail, "via=admin") || ev.Registry.ID != hostedID || ev.OrganizationID != "org1" || ev.Name != "my-package" {
			t.Fatalf("event = %+v", ev)
		}
	}
	if ev := gov.events[2]; ev.Actor != "user-admin" || !strings.Contains(ev.Detail, "scope=file") || !strings.Contains(ev.Detail, wheel) {
		t.Fatalf("file removal event = %+v", ev)
	}
	if ev := gov.events[7]; ev.Actor != "user-admin" || !strings.Contains(ev.Detail, "scope=release") {
		t.Fatalf("purge event = %+v", ev)
	}
}

// The ever-hosted release guard asks whether all content of a name is purged.
func TestAdmin_AllVersionsPurged(t *testing.T) {
	e := newEnv(t)
	mustUpload(t, e.router(), uploadSpec{})
	ctx := t.Context()
	if ok, err := e.handler.AllVersionsPurged(ctx, "t1", "pypi", "My_Package"); err != nil || ok {
		t.Fatalf("AllVersionsPurged with a live release = %v, %v, want false", ok, err)
	}
	e.mustAdmin(t, http.StatusNoContent, http.MethodDelete, e.pkgURL("my-package", "1.0.0"), tokenAdmin)
	if ok, _ := e.handler.AllVersionsPurged(ctx, "t1", "pypi", "my-package"); ok {
		t.Fatal("AllVersionsPurged with a removed release = true, want false")
	}
	e.mustAdmin(t, http.StatusOK, http.MethodPost, e.pkgURL("my-package", "1.0.0", "purge"), tokenAdmin)
	if ok, err := e.handler.AllVersionsPurged(ctx, "t1", "pypi", "my-package"); err != nil || !ok {
		t.Fatalf("AllVersionsPurged after the purge = %v, %v, want true", ok, err)
	}
	if ok, _ := e.handler.AllVersionsPurged(ctx, "t1", "npm", "my-package"); ok {
		t.Fatal("AllVersionsPurged answered for another ecosystem")
	}
}
