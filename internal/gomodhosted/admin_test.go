package gomodhosted_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
)

// adminPath is the admin route of a registry's removal, restore or purge.
func (e *env) adminPath(registryID, action string) string {
	return e.uploadPath(registryID) + "/" + action
}

// adminBody is the JSON body of an admin call.
type adminBody map[string]string

// adminDo calls an admin route of the hosted registry with a bearer token.
func (e *env) adminDo(action, token string, body adminBody) *httptest.ResponseRecorder {
	return e.adminDoAt(e.adminPath(e.hosted, action), token, body)
}

func (e *env) adminDoAt(path, token string, body adminBody) *httptest.ResponseRecorder {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	return serve(e.router(), req)
}

func (e *env) mustAdmin(t *testing.T, want int, action, token string, body adminBody) *httptest.ResponseRecorder {
	t.Helper()
	rec := e.adminDo(action, token, body)
	if rec.Code != want {
		t.Fatalf("%s %v: status = %d, want %d, body = %s", action, body, rec.Code, want, rec.Body.String())
	}
	return rec
}

type adminResult struct {
	Module   string   `json:"module"`
	State    string   `json:"state"`
	Versions []string `json:"versions"`
}

func decodeResult(t *testing.T, rec *httptest.ResponseRecorder) adminResult {
	t.Helper()
	var r adminResult
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return r
}

// uploadVersion uploads a module version built for it to the hosted registry.
func (e *env) uploadVersion(t *testing.T, router http.Handler, modulePath, version string) {
	t.Helper()
	e.mustUpload(t, router, modulePath, version, buildModuleZip(t, modulePath, version))
}

// Every route that serves a removed version answers 404 at once, GET and HEAD:
// the three version files, and the version leaves the list and @latest. The
// version cannot be uploaded again in any spelling, other versions are
// untouched, the content stays, and nothing reaches the mirror.
func TestAdmin_RemoveVersionIsGoneEverywhere(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"v1.0.0", "v1.1.0", "v1.2.0"} {
			e.uploadVersion(t, router, testModule, v)
		}
		blobs := e.blobs.Len()
		listETag := get(router, moduleListPath(testModule)).Header().Get("ETag")

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": testModule, "version": "v1.2.0+meta"}))
		if res.Module != testModule || res.State != "removed" || len(res.Versions) != 1 || res.Versions[0] != "v1.2.0" {
			t.Fatalf("remove result = %+v", res)
		}

		for _, ext := range []string{"info", "mod", "zip"} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				requireStatus(t, do(router, method, moduleURL(hostedSlug, testModule, "v1.2.0."+ext), nil), http.StatusNotFound)
			}
			requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.1.0."+ext)), http.StatusOK)
		}
		list := get(router, moduleListPath(testModule))
		requireStatus(t, list, http.StatusOK)
		if list.Header().Get("ETag") == listETag || list.Body.String() != "v1.0.0\nv1.1.0\n" {
			t.Fatalf("list = %q (ETag %s before %s), want the removed version gone and a new ETag", list.Body.String(), list.Header().Get("ETag"), listETag)
		}
		latest := get(router, goPath(hostedSlug, testModule+"/@latest"))
		requireStatus(t, latest, http.StatusOK)
		if !strings.Contains(latest.Body.String(), `"Version":"v1.1.0"`) {
			t.Fatalf("@latest = %s, want the highest remaining release", latest.Body.String())
		}

		// The version is never uploaded again, whatever the module path's
		// letter case, and a refused upload writes nothing.
		for _, path := range []string{testModule, "example.com/ACME/foo"} {
			rec := e.upload(t, router, e.hosted, path, "v1.2.0", buildModuleZip(t, path, "v1.2.0"))
			requireStatus(t, rec, http.StatusConflict)
			if !strings.Contains(rec.Body.String(), "removed") {
				t.Fatalf("upload over a removed version (%s): body = %s", path, rec.Body.String())
			}
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("the mirror's upstream got %d requests, want 0", e.upstreamHits.Load())
		}
		if e.blobs.Len() != blobs {
			t.Fatalf("objects = %d, want %d: removal keeps the content and a refused upload writes none", e.blobs.Len(), blobs)
		}

		// A version removed once is not removed again; unknown modules and
		// versions are 404.
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"module": testModule, "version": "v1.2.0"})
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"module": testModule, "version": "v9.9.9"})
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"module": "example.com/acme/nothing", "version": "v1.0.0"})
		// Another letter case is another module.
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"module": "example.com/ACME/foo", "version": "v1.0.0"})
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusOK)
	})
}

// Removing a module removes every published version; the path stays the
// registry's and a new version uploads.
func TestAdmin_RemoveModule(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"v1.0.0", "v1.1.0", "v1.2.0"} {
			e.uploadVersion(t, router, testModule, v)
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": testModule, "version": "v1.0.0"})

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": testModule, "reason": "bad release train"}))
		if res.State != "removed" || len(res.Versions) != 2 || res.Versions[0] != "v1.1.0" || res.Versions[1] != "v1.2.0" {
			t.Fatalf("remove result = %+v, want only the versions still published", res)
		}
		for _, v := range []string{"v1.0.0", "v1.1.0", "v1.2.0"} {
			requireStatus(t, get(router, moduleURL(hostedSlug, testModule, v+".zip")), http.StatusNotFound)
			requireStatus(t, e.upload(t, router, e.hosted, testModule, v, buildModuleZip(t, testModule, v)), http.StatusConflict)
		}
		requireStatus(t, get(router, moduleListPath(testModule)), http.StatusNotFound)
		requireStatus(t, get(router, goPath(hostedSlug, testModule+"/@latest")), http.StatusNotFound)
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"module": testModule})

		e.uploadVersion(t, router, testModule, "v1.3.0")
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.3.0.zip")), http.StatusOK)
		if got := get(router, moduleListPath(testModule)).Body.String(); got != "v1.3.0\n" {
			t.Fatalf("list = %q, want only the new version", got)
		}
	})
}

// A removal also takes pseudo-versions and +incompatible versions out of
// service under their canonical key.
func TestAdmin_RemovesPseudoAndIncompatibleVersions(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const pseudo = "v0.0.0-20200101000000-aaaaaaaaaaaa"
		rec := e.uploadFields(t, router, "kurra_test", testModule, pseudo, buildModuleZip(t, testModule, pseudo), map[string]string{"allow_pseudo": "true"})
		requireStatus(t, rec, http.StatusCreated)
		const legacy, incompatible = "example.com/legacy", "v2.0.0+incompatible"
		legacyZip := buildModuleZipFiles(t, legacy, incompatible, map[string]string{"foo.go": "package foo\n"})
		e.mustUpload(t, router, legacy, incompatible, legacyZip)

		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": testModule, "version": pseudo})
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": legacy, "version": incompatible})
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, pseudo+".info")), http.StatusNotFound)
		requireStatus(t, get(router, moduleURL(hostedSlug, legacy, incompatible+".info")), http.StatusNotFound)
		// v2.0.0 without the suffix is a different version.
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"module": legacy, "version": "v2.0.0"})
		requireStatus(t, e.upload(t, router, e.hosted, legacy, incompatible, legacyZip), http.StatusConflict)
		rec = e.uploadFields(t, router, "kurra_test", testModule, pseudo, buildModuleZip(t, testModule, pseudo), map[string]string{"allow_pseudo": "true"})
		requireStatus(t, rec, http.StatusConflict)
	})
}

// Restore brings a version back inside the retention window, clears the
// tombstone and moves the list's ETag; outside the window, after a purge, or
// for a version never removed it is a 409; and it needs registries:admin.
func TestAdmin_Restore(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.uploadVersion(t, router, testModule, "v1.0.0")
		restore := adminBody{"module": testModule, "version": "v1.0.0"}

		e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, restore) // not removed
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, restore)

		e.mustAdmin(t, http.StatusForbidden, "restore", "kurra_test", restore) // go:publish is not registries:admin
		e.mustAdmin(t, http.StatusForbidden, "restore", tokenReader, restore)
		e.mustAdmin(t, http.StatusNotFound, "restore", tokenAdmin, adminBody{"module": testModule, "version": "v9.9.9"})
		e.mustAdmin(t, http.StatusUnprocessableEntity, "restore", tokenAdmin, adminBody{"module": testModule})
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusNotFound)

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, adminBody{"module": testModule, "version": "v1.0.0+meta"}))
		if res.Module != testModule || res.State != "ready" || len(res.Versions) != 1 || res.Versions[0] != "v1.0.0" {
			t.Fatalf("restore result = %+v", res)
		}
		for _, ext := range []string{"info", "mod", "zip"} {
			requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0."+ext)), http.StatusOK)
		}
		if got := get(router, moduleListPath(testModule)).Body.String(); got != "v1.0.0\n" {
			t.Fatalf("list after the restore = %q", got)
		}
		// It exists again, so an upload is a duplicate, not a removal.
		rec := e.upload(t, router, e.hosted, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
		requireStatus(t, rec, http.StatusConflict)
		if strings.Contains(rec.Body.String(), "removed") {
			t.Fatalf("upload over a restored version: body = %s", rec.Body.String())
		}
		e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, restore) // ready again

		// Past the retention period (30 days).
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, restore)
		e.ageRemovals(testModule, 31*24*time.Hour)
		rec = e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, restore)
		if !strings.Contains(rec.Body.String(), "retention") {
			t.Fatalf("restore after retention: body = %s", rec.Body.String())
		}
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusNotFound)

		// After a purge.
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, restore)
		rec = e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, restore)
		if !strings.Contains(rec.Body.String(), "purged") {
			t.Fatalf("restore after purge: body = %s", rec.Body.String())
		}
	})
}

// Purge deletes the zip no other version references, keeps the permanent
// tombstone, is repeatable and needs registries:hard_delete.
func TestAdmin_PurgeDeletesContentAndKeepsTheTombstone(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.uploadVersion(t, router, "example.com/acme/other", "v1.0.0")
		e.uploadVersion(t, router, testModule, "v1.0.0")
		base := e.blobs.Len()
		if base != 2 {
			t.Fatalf("objects = %d, want 2", base)
		}

		purge := adminBody{"module": testModule, "version": "v1.0.0"}
		e.mustAdmin(t, http.StatusConflict, "purge", tokenAdmin, purge) // not removed
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, purge)
		e.mustAdmin(t, http.StatusForbidden, "purge", "kurra_test", purge)
		e.mustAdmin(t, http.StatusForbidden, "purge", tokenReader, purge)
		if e.blobs.Len() != base {
			t.Fatalf("a refused purge deleted objects: %d, want %d", e.blobs.Len(), base)
		}
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, purge))
		if res.State != "purged" || len(res.Versions) != 1 || res.Versions[0] != "v1.0.0" {
			t.Fatalf("purge result = %+v", res)
		}
		if e.blobs.Len() != base-1 {
			t.Fatalf("objects = %d, want %d: the version's own object is gone", e.blobs.Len(), base-1)
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, purge) // repeatable
		e.mustAdmin(t, http.StatusNotFound, "purge", tokenAdmin, adminBody{"module": testModule, "version": "v9.9.9"})

		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusNotFound)
		requireStatus(t, e.upload(t, router, e.hosted, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0")), http.StatusConflict)
		if e.blobs.Len() != base-1 {
			t.Fatalf("a refused re-upload wrote an object: %d", e.blobs.Len())
		}
		requireStatus(t, get(router, moduleURL(hostedSlug, "example.com/acme/other", "v1.0.0.zip")), http.StatusOK)
	})
}

// Content lives under its registry's own prefix: purging a version in one
// registry never deletes another registry's copy of the same archive.
func TestAdmin_PurgeLeavesAnotherRegistrysCopy(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")
		e.mustUpload(t, router, testModule, "v1.0.0", zipBytes)
		requireStatus(t, e.upload(t, router, e.second, testModule, "v1.0.0", zipBytes), http.StatusCreated)
		if e.blobs.Len() != 2 {
			t.Fatalf("objects = %d, want one per registry", e.blobs.Len())
		}

		body := adminBody{"module": testModule, "version": "v1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, body)
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, body)
		if e.blobs.Len() != 1 {
			t.Fatalf("objects = %d, want the other registry's copy kept", e.blobs.Len())
		}
		requireStatus(t, get(router, moduleURL(otherSlug, testModule, "v1.0.0.zip")), http.StatusOK)
	})
}

// Purging a module with a published version is a 409 and changes nothing;
// purging after removing every version deletes every object.
func TestAdmin_PurgeModuleNeedsEveryVersionRemoved(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.uploadVersion(t, router, testModule, "v1.0.0")
		e.uploadVersion(t, router, testModule, "v1.1.0")
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": testModule, "version": "v1.0.0"})

		e.mustAdmin(t, http.StatusConflict, "purge", tokenAdmin, adminBody{"module": testModule})
		if e.blobs.Len() != 2 {
			t.Fatalf("a refused purge deleted objects: %d", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": testModule})
		e.mustAdmin(t, http.StatusForbidden, "purge", "kurra_test", adminBody{"module": testModule})
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"module": testModule}))
		if res.State != "purged" || len(res.Versions) != 2 {
			t.Fatalf("purge result = %+v", res)
		}
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want 0", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusNotFound, "purge", tokenAdmin, adminBody{"module": "example.com/acme/nothing"})
	})
}

// A lapsed license refuses uploading but never removal, restore, purge or the
// reads.
func TestAdmin_NotGatedByTheLicense(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"v1.0.0", "v1.2.0"} {
			e.uploadVersion(t, router, testModule, v)
		}
		e.ent.licensed.Store(false)

		requireStatus(t, e.upload(t, router, e.hosted, testModule, "v1.3.0", buildModuleZip(t, testModule, "v1.3.0")), http.StatusForbidden)
		one := adminBody{"module": testModule, "version": "v1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		requireStatus(t, get(router, moduleListPath(testModule)), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, one)
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": testModule})
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"module": testModule})
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.2.0.zip")), http.StatusNotFound)
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want 0 after the purge", e.blobs.Len())
		}
	})
}

// A removed registry's content can still be purged (its rows go with the
// registry's retention), but not removed or restored.
func TestAdmin_PurgeAllowedOnARemovedRegistry(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.uploadVersion(t, router, testModule, "v1.0.0")
		e.uploadVersion(t, router, testModule, "v1.2.0")
		one := adminBody{"module": testModule, "version": "v1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		e.removeRegistry()

		e.mustAdmin(t, http.StatusNotFound, "restore", tokenAdmin, one)
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"module": testModule, "version": "v1.2.0"})
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, one)
		if e.blobs.Len() != 1 {
			t.Fatalf("objects = %d, want only the purged version's object gone", e.blobs.Len())
		}
	})
}

// Removal needs go:delete, which go:publish does not imply; restore stays
// registries:admin.
func TestAdmin_RemovalNeedsGoDelete(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	e.uploadVersion(t, router, testModule, "v1.0.0")
	body := adminBody{"module": testModule, "version": "v1.0.0"}

	e.mustAdmin(t, http.StatusForbidden, "remove", "kurra_test", body)
	e.mustAdmin(t, http.StatusOK, "remove", tokenDeleter, body)
	e.mustAdmin(t, http.StatusForbidden, "restore", tokenDeleter, body)
	e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, body)
}

// The admin routes act only on a hosted Go registry of the caller's own
// tenant: another tenant's administrator, a mirror and an unknown registry are
// refused, and an administrator of this tenant cannot reach another tenant's
// path.
func TestAdmin_RegistryAndTenantScope(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.uploadVersion(t, router, testModule, "v1.0.0")
		body := adminBody{"module": testModule, "version": "v1.0.0"}

		other := "/api/v1/tenants/other-tenant/registries/" + e.hosted + "/go-modules/remove"
		requireStatus(t, e.adminDoAt(other, tokenAdmin, body), http.StatusForbidden)
		e.mustAdmin(t, http.StatusForbidden, "remove", "kurra_test", body)
		e.mustAdmin(t, http.StatusForbidden, "remove", tokenReader, body)
		e.mustAdmin(t, http.StatusUnauthorized, "remove", "not-a-token", body)
		e.mustAdmin(t, http.StatusForbidden, "remove", tokenOther, body)

		requireStatus(t, e.adminDoAt(e.adminPath(e.mirror, "remove"), tokenAdmin, body), http.StatusConflict)
		requireStatus(t, e.adminDoAt(e.adminPath("00000000-0000-4000-8000-000000000000", "remove"), tokenAdmin, body), http.StatusNotFound)
		requireStatus(t, e.adminDoAt(e.adminPath("not-a-uuid", "remove"), tokenAdmin, body), http.StatusNotFound)

		// Another registry of the same tenant holds a module of its own.
		requireStatus(t, e.adminDoAt(e.adminPath(e.second, "remove"), tokenAdmin, body), http.StatusNotFound)
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusOK)
	})
}

// Bodies that are not a valid request are refused before anything changes.
func TestAdmin_ValidatesTheBody(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.uploadVersion(t, router, testModule, "v1.0.0")

		req := httptest.NewRequest(http.MethodPost, e.adminPath(e.hosted, "remove"), strings.NewReader("{not json"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tokenAdmin)
		requireStatus(t, serve(router, req), http.StatusBadRequest)

		for _, body := range []adminBody{
			{},
			{"module": ""},
			{"module": "not a module path"},
			{"module": testModule, "version": "master"},
			{"module": testModule, "version": "1.0.0"},
		} {
			for _, action := range []string{"remove", "purge"} {
				e.mustAdmin(t, http.StatusUnprocessableEntity, action, tokenAdmin, body)
			}
		}
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusOK)
	})
}

// A body past the JSON limit is refused with 413 before anything changes.
func TestAdmin_RefusesAnOversizedBody(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.uploadVersion(t, router, testModule, "v1.0.0")

		body := `{"module":"` + strings.Repeat("a", api.DefaultJSONBodyLimit) + `"}`
		req := httptest.NewRequest(http.MethodPost, e.adminPath(e.hosted, "remove"), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tokenAdmin)
		rec := serve(router, req)
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		var got api.ErrorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Error.Code != api.CodeBadRequest {
			t.Fatalf("error = %+v (%v), want code %q", got.Error, err, api.CodeBadRequest)
		}
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusOK)
	})
}

// Removal, restore and purge are audited with who did what, and a refused
// call is not.
func TestAdmin_AuditsEveryChange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		rec := &recorder{}
		e.handler.Governance = rec
		router := e.router()
		e.uploadVersion(t, router, testModule, "v1.0.0")
		e.uploadVersion(t, router, testModule, "v1.2.0")

		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": testModule, "version": "v1.0.0"})
		if ev := rec.last(t); ev.Kind != hosted.EventDelete || ev.Name != testModule || ev.Outcome != hosted.OutcomeSuccess ||
			!strings.Contains(ev.Detail, "via=admin") || !strings.Contains(ev.Detail, "scope=version") || !strings.Contains(ev.Detail, "v1.0.0") ||
			ev.Actor == "" || ev.Registry.ID != e.hosted {
			t.Fatalf("remove event = %+v", ev)
		}
		before := len(rec.all())
		e.mustAdmin(t, http.StatusForbidden, "remove", "kurra_test", adminBody{"module": testModule, "version": "v1.2.0"})
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"module": testModule, "version": "v9.9.9"})
		if len(rec.all()) != before {
			t.Fatalf("refused calls reported %d events", len(rec.all())-before)
		}

		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, adminBody{"module": testModule, "version": "v1.0.0"})
		if ev := rec.last(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedRestore || ev.Version != "v1.0.0" || ev.Outcome != hosted.OutcomeSuccess {
			t.Fatalf("restore event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": testModule})
		if ev := rec.last(t); ev.Kind != hosted.EventDelete || !strings.Contains(ev.Detail, "scope=module") || !strings.Contains(ev.Detail, "v1.0.0") || !strings.Contains(ev.Detail, "v1.2.0") {
			t.Fatalf("remove module event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"module": testModule, "version": "v1.0.0"})
		if ev := rec.last(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedPurge || !strings.Contains(ev.Detail, "scope=version") || !strings.Contains(ev.Detail, "v1.0.0") {
			t.Fatalf("purge event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"module": testModule})
		if ev := rec.last(t); ev.Action != audit.ActionHostedPurge || !strings.Contains(ev.Detail, "scope=module") {
			t.Fatalf("purge module event = %+v", ev)
		}
	})
}

// Removals racing uploads of the same module: whatever the interleaving, a
// version is either served and listed live, or gone from every route, and a
// removed version is never uploaded again.
func TestAdmin_RemovalRacingUpload(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.uploadVersion(t, router, testModule, "v1.0.0")

		var wg sync.WaitGroup
		start := make(chan struct{})
		run := func(fn func()) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				fn()
			}()
		}
		run(func() { e.adminDo("remove", tokenAdmin, adminBody{"module": testModule, "version": "v1.0.0"}) })
		run(func() { e.adminDo("remove", tokenAdmin, adminBody{"module": testModule}) })
		for _, v := range []string{"v1.0.0", "v1.2.0", "v1.3.0"} {
			zipBytes := buildModuleZip(t, testModule, v)
			run(func() { e.upload(t, router, e.hosted, testModule, v, zipBytes) })
		}
		close(start)
		wg.Wait()

		list := get(router, moduleListPath(testModule))
		for _, v := range []string{"v1.0.0", "v1.2.0", "v1.3.0"} {
			status := get(router, moduleURL(hostedSlug, testModule, v+".zip")).Code
			listed := strings.Contains(list.Body.String(), v+"\n")
			if listed != (status == http.StatusOK) || (status != http.StatusOK && status != http.StatusNotFound) {
				t.Fatalf("version %s: listed = %v but the zip answers %d", v, listed, status)
			}
			if !listed {
				// Never uploaded, or removed: a removed one is refused for good.
				code := e.upload(t, router, e.hosted, testModule, v, buildModuleZip(t, testModule, v)).Code
				if code != http.StatusConflict && code != http.StatusCreated {
					t.Fatalf("re-upload of %s: status = %d", v, code)
				}
			}
		}
		if got := get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")).Code; got == http.StatusOK {
			t.Fatalf("v1.0.0 was removed by two calls but is live")
		}
	})
}

// The ever-hosted release guard asks the handler whether every version of a
// path is purged, across the tenant's registries and letter cases.
func TestAdmin_AllVersionsPurged(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		ctx := t.Context()
		purged := func(path string) bool {
			ok, err := e.handler.AllVersionsPurged(ctx, e.tenant, "go", path)
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}
		if ok, _ := e.handler.AllVersionsPurged(ctx, e.tenant, "npm", testModule); ok {
			t.Fatal("another ecosystem's name reported purged")
		}
		e.uploadVersion(t, router, "example.com/Acme/Foo", "v1.0.0")
		if purged(testModule) || purged("example.com/Acme/Foo") {
			t.Fatal("an uploaded path reported purged")
		}
		body := adminBody{"module": "example.com/Acme/Foo"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, body)
		if purged("example.com/ACME/foo") {
			t.Fatal("a removed path reported purged")
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, body)
		if !purged(testModule) {
			t.Fatal("a fully purged path was not reported purged")
		}
	})
}
