package composerhosted_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/hosted"
)

// metaList is the string list ev's metadata holds under key.
func metaList(ev hosted.Event, key string) []string {
	s, _ := ev.Metadata[key].([]string)
	return s
}

// adminPath is the admin route of a registry's removal, restore or purge.
func (e *env) adminPath(registryID, action string) string {
	return e.uploadPath(registryID) + "/" + action
}

// adminBody is the JSON body of an admin call.
type adminBody map[string]string

// adminCall calls an admin route of the hosted registry with a bearer token.
func (e *env) adminCall(action, token string, body adminBody) *httptest.ResponseRecorder {
	return e.adminCallAt(e.adminPath(e.hosted, action), token, body)
}

func (e *env) adminCallAt(path, token string, body adminBody) *httptest.ResponseRecorder {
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
	rec := e.adminCall(action, token, body)
	if rec.Code != want {
		t.Fatalf("%s %v: status = %d, want %d, body = %s", action, body, rec.Code, want, rec.Body.String())
	}
	return rec
}

type adminResult struct {
	Package  string   `json:"package"`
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

const widgets = "acme/widgets"

// p2Versions lists the versions of the package's plain p2 document, newest
// first, and the response.
func p2Versions(t *testing.T, router http.Handler, doc string) ([]string, *httptest.ResponseRecorder) {
	t.Helper()
	rec := get(router, composerPath(hostedSlug, "p2/"+doc+".json"), "kurra_test")
	requireStatus(t, rec, http.StatusOK)
	var versions []string
	name := strings.TrimSuffix(doc, "~dev")
	for _, entry := range decodeP2(t, rec.Body.Bytes(), name) {
		versions = append(versions, entry["version"].(string))
	}
	return versions, rec
}

// Every route that serves a removed version answers 404 at once, GET and HEAD:
// the zip, and the version leaves the p2 document. The version cannot be
// uploaded again in any spelling, other versions are untouched, the content
// stays, and nothing reaches the mirror.
func TestAdmin_RemoveVersionIsGoneEverywhere(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			e.mustUpload(t, router, v, buildZip(t, zipSpec{name: widgets, payload: v}))
		}
		zip := e.zipPath(t, router, widgets, "1.2.0")
		kept := e.zipPath(t, router, widgets, "1.1.0")
		blobs := e.blobs.Len()
		_, before := p2Versions(t, router, widgets)

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets, "version": "v1.2.0.0"}))
		if res.Package != widgets || res.State != "removed" || len(res.Versions) != 1 || res.Versions[0] != "1.2.0" {
			t.Fatalf("remove result = %+v", res)
		}

		for _, method := range []string{http.MethodGet, http.MethodHead} {
			requireStatus(t, do(router, method, zip, nil), http.StatusNotFound)
			requireStatus(t, do(router, method, kept, nil), http.StatusOK)
		}
		versions, after := p2Versions(t, router, widgets)
		if len(versions) != 2 || versions[0] != "1.1.0" || versions[1] != "1.0.0" {
			t.Fatalf("p2 versions = %v, want the removed one gone", versions)
		}
		if after.Header().Get("ETag") == before.Header().Get("ETag") {
			t.Fatal("a removal left the p2 ETag unchanged")
		}
		// A client revalidating with the old validators gets the new document.
		stale := do(router, http.MethodGet, composerPath(hostedSlug, "p2/"+widgets+".json"), map[string]string{"If-None-Match": before.Header().Get("ETag")})
		requireStatus(t, stale, http.StatusOK)

		// The version is never uploaded again, in any spelling, and a refused
		// upload writes nothing.
		for _, spelling := range []string{"1.2.0", "v1.2.0", "1.2.0.0", "1.2"} {
			rec := e.upload(t, router, e.hosted, spelling, buildZip(t, zipSpec{name: widgets, payload: "again"}))
			requireStatus(t, rec, http.StatusConflict)
			if !strings.Contains(rec.Body.String(), "removed") {
				t.Fatalf("upload over a removed version (%s): body = %s", spelling, rec.Body.String())
			}
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("the mirror's upstream got %d requests, want 0", e.upstreamHits.Load())
		}
		if e.blobs.Len() != blobs {
			t.Fatalf("objects = %d, want %d: removal keeps the content and a refused upload writes none", e.blobs.Len(), blobs)
		}

		// A version removed once is not removed again; unknown packages and
		// versions are 404.
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"package": widgets, "version": "1.2.0"})
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"package": widgets, "version": "9.9.9"})
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"package": "acme/nothing", "version": "1.0.0"})
		requireStatus(t, get(router, kept, "kurra_test"), http.StatusOK)
	})
}

// Removing a package removes every published version; the name stays the
// registry's, so its p2 document is an empty list and not a 404, and a new
// version uploads.
func TestAdmin_RemovePackageKeepsTheNameWithAnEmptyList(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			e.mustUpload(t, router, v, buildZip(t, zipSpec{name: widgets, payload: v}))
		}
		e.mustUpload(t, router, "dev-main", buildZip(t, zipSpec{name: widgets, payload: "dev"}))
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets, "reason": "bad release train"}))
		if res.State != "removed" || len(res.Versions) != 3 {
			t.Fatalf("remove result = %+v, want the three versions still published", res)
		}
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			requireStatus(t, e.upload(t, router, e.hosted, v, buildZip(t, zipSpec{name: widgets})), http.StatusConflict)
		}
		versions, _ := p2Versions(t, router, widgets)
		if len(versions) != 0 {
			t.Fatalf("p2 versions = %v, want an empty list", versions)
		}
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/"+widgets+"~dev.json"), "kurra_test"), http.StatusNotFound)
		root := get(router, composerPath(hostedSlug, "packages.json"), "kurra_test")
		if !strings.Contains(root.Body.String(), `"`+widgets+`"`) {
			t.Fatalf("packages.json dropped the name: %s", root.Body.String())
		}
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"package": widgets})

		e.mustUpload(t, router, "1.3.0", buildZip(t, zipSpec{name: widgets, payload: "new"}))
		if versions, _ := p2Versions(t, router, widgets); len(versions) != 1 || versions[0] != "1.3.0" {
			t.Fatalf("p2 versions = %v, want only the new version", versions)
		}
	})
}

// A dev version is a branch: removing it takes the uploads it superseded out
// of service too, it is not tombstoned, and the branch can be uploaded again.
func TestAdmin_RemoveDevVersionTakesSupersededUploadsAndIsNotTombstoned(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "dev-main", buildZip(t, zipSpec{name: widgets, payload: "one"}))
		oldPath := e.zipPath(t, router, widgets, "dev-main")
		e.mustUpload(t, router, "dev-main", buildZip(t, zipSpec{name: widgets, payload: "two"}))
		newPath := e.zipPath(t, router, widgets, "dev-main")
		requireStatus(t, get(router, oldPath, "kurra_test"), http.StatusOK) // superseded, inside its window

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets, "version": "dev-main"}))
		if len(res.Versions) != 1 || res.Versions[0] != "dev-main" {
			t.Fatalf("remove result = %+v", res)
		}
		requireStatus(t, get(router, newPath, "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, oldPath, "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/"+widgets+"~dev.json"), "kurra_test"), http.StatusNotFound)

		// No tombstone: the branch uploads again and serves.
		e.mustUpload(t, router, "dev-main", buildZip(t, zipSpec{name: widgets, payload: "three"}))
		requireStatus(t, get(router, e.zipPath(t, router, widgets, "dev-main"), "kurra_test"), http.StatusOK)
		requireStatus(t, get(router, oldPath, "kurra_test"), http.StatusNotFound)
	})
}

// A restore brings a dev version back with the uploads removed together with
// it superseded again; it is refused when the branch was uploaded again.
func TestAdmin_RestoreDevVersion(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "dev-main", buildZip(t, zipSpec{name: widgets, payload: "one"}))
		oldPath := e.zipPath(t, router, widgets, "dev-main")
		e.mustUpload(t, router, "dev-main", buildZip(t, zipSpec{name: widgets, payload: "two"}))
		newPath := e.zipPath(t, router, widgets, "dev-main")
		body := adminBody{"package": widgets, "version": "dev-main"}

		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, body)
		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, body)
		requireStatus(t, get(router, newPath, "kurra_test"), http.StatusOK)
		requireStatus(t, get(router, oldPath, "kurra_test"), http.StatusOK)
		entries := decodeP2(t, get(router, composerPath(hostedSlug, "p2/"+widgets+"~dev.json"), "kurra_test").Body.Bytes(), widgets)
		if len(entries) != 1 || !strings.HasSuffix(strings.TrimPrefix(newPath, "/"), entries[0]["dist"].(map[string]any)["reference"].(string)+".zip") {
			t.Fatalf("~dev document after the restore = %v, want the newest upload only", entries)
		}

		// Removed, uploaded again: the earlier removal can no longer be restored.
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, body)
		e.mustUpload(t, router, "dev-main", buildZip(t, zipSpec{name: widgets, payload: "three"}))
		rec := e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, body)
		if !strings.Contains(rec.Body.String(), "uploaded again") {
			t.Fatalf("restore over a new upload: body = %s", rec.Body.String())
		}
		requireStatus(t, get(router, newPath, "kurra_test"), http.StatusNotFound)
	})
}

// Removal needs composer:delete, which composer:publish does not imply;
// restore stays registries:admin.
func TestAdmin_RemovalNeedsComposerDelete(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	e.mustUpload(t, router, "1.0.0", pkgZip(t, widgets))
	body := adminBody{"package": widgets, "version": "1.0.0"}

	e.mustAdmin(t, http.StatusForbidden, "remove", "kurra_test", body)
	e.mustAdmin(t, http.StatusOK, "remove", tokenDeleter, body)
	e.mustAdmin(t, http.StatusForbidden, "restore", tokenDeleter, body)
	e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, body)
}

// Restore brings a version back inside the retention window, clears the
// tombstone and moves the document's ETag; outside the window, after a purge,
// or for a version never removed it is a 409; and it needs registries:admin.
func TestAdmin_Restore(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, widgets))
		zip := e.zipPath(t, router, widgets, "1.0.0")
		restore := adminBody{"package": widgets, "version": "1.0.0"}

		e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, restore) // not removed
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, restore)

		e.mustAdmin(t, http.StatusForbidden, "restore", "kurra_test", restore) // composer:publish is not registries:admin
		e.mustAdmin(t, http.StatusForbidden, "restore", tokenReader, restore)
		e.mustAdmin(t, http.StatusNotFound, "restore", tokenAdmin, adminBody{"package": widgets, "version": "9.9.9"})
		e.mustAdmin(t, http.StatusUnprocessableEntity, "restore", tokenAdmin, adminBody{"package": widgets})
		requireStatus(t, get(router, zip, "kurra_test"), http.StatusNotFound)

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, adminBody{"package": widgets, "version": "v1.0.0.0"}))
		if res.Package != widgets || res.State != "ready" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("restore result = %+v", res)
		}
		requireStatus(t, get(router, zip, "kurra_test"), http.StatusOK)
		if versions, _ := p2Versions(t, router, widgets); len(versions) != 1 || versions[0] != "1.0.0" {
			t.Fatalf("p2 versions after the restore = %v", versions)
		}
		// It exists again, so an upload is a duplicate, not a removal.
		rec := e.upload(t, router, e.hosted, "1.0.0", pkgZip(t, widgets))
		requireStatus(t, rec, http.StatusConflict)
		if strings.Contains(rec.Body.String(), "removed") {
			t.Fatalf("upload over a restored version: body = %s", rec.Body.String())
		}
		e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, restore) // ready again

		// Past the retention period (30 days).
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, restore)
		e.ageRemovals(widgets, 31*24*time.Hour)
		rec = e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, restore)
		if !strings.Contains(rec.Body.String(), "retention") {
			t.Fatalf("restore after retention: body = %s", rec.Body.String())
		}
		requireStatus(t, get(router, zip, "kurra_test"), http.StatusNotFound)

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
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/other"))
		e.mustUpload(t, router, "1.0.0", pkgZip(t, widgets))
		base := e.blobs.Len()
		if base != 2 {
			t.Fatalf("objects = %d, want 2", base)
		}

		purge := adminBody{"package": widgets, "version": "1.0.0"}
		e.mustAdmin(t, http.StatusConflict, "purge", tokenAdmin, purge) // not removed
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, purge)
		e.mustAdmin(t, http.StatusForbidden, "purge", "kurra_test", purge)
		e.mustAdmin(t, http.StatusForbidden, "purge", tokenReader, purge)
		if e.blobs.Len() != base {
			t.Fatalf("a refused purge deleted objects: %d, want %d", e.blobs.Len(), base)
		}
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, purge))
		if res.State != "purged" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("purge result = %+v", res)
		}
		if e.blobs.Len() != base-1 {
			t.Fatalf("objects = %d, want %d: the version's own object is gone", e.blobs.Len(), base-1)
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, purge) // repeatable
		e.mustAdmin(t, http.StatusNotFound, "purge", tokenAdmin, adminBody{"package": widgets, "version": "9.9.9"})

		requireStatus(t, e.upload(t, router, e.hosted, "1.0.0", pkgZip(t, widgets)), http.StatusConflict)
		requireStatus(t, e.upload(t, router, e.hosted, "v1.0", pkgZip(t, widgets)), http.StatusConflict)
		if e.blobs.Len() != base-1 {
			t.Fatalf("a refused re-upload wrote an object: %d", e.blobs.Len())
		}
		requireStatus(t, get(router, e.zipPath(t, router, "acme/other", "1.0.0"), "kurra_test"), http.StatusOK)
	})
}

// Two versions with identical bytes share one object: purging one keeps it
// for the other, and purging both deletes it.
func TestAdmin_PurgeKeepsContentAnotherVersionReferences(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		same := pkgZip(t, widgets)
		e.mustUpload(t, router, "1.0.0", same)
		e.mustUpload(t, router, "1.1.0", same)
		if e.blobs.Len() != 1 {
			t.Fatalf("objects = %d, want one shared object", e.blobs.Len())
		}
		zip := e.zipPath(t, router, widgets, "1.1.0")

		first := adminBody{"package": widgets, "version": "1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, first)
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, first)
		if e.blobs.Len() != 1 {
			t.Fatalf("objects = %d, want the shared object kept", e.blobs.Len())
		}
		rec := get(router, zip, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != string(same) {
			t.Fatal("the other version no longer serves its bytes")
		}

		second := adminBody{"package": widgets, "version": "1.1.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, second)
		// Removed content still counts as a reference until it is purged.
		if e.blobs.Len() != 1 {
			t.Fatalf("objects = %d, removal must keep the content", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, second)
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want the object deleted with its last reference", e.blobs.Len())
		}
	})
}

// Content lives under its registry's own prefix: purging a version in one
// registry never deletes another registry's copy of the same archive.
func TestAdmin_PurgeLeavesAnotherRegistrysCopy(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := pkgZip(t, widgets)
		e.mustUpload(t, router, "1.0.0", zipBytes)
		requireStatus(t, e.upload(t, router, e.second, "1.0.0", zipBytes), http.StatusCreated)
		if e.blobs.Len() != 2 {
			t.Fatalf("objects = %d, want one per registry", e.blobs.Len())
		}

		body := adminBody{"package": widgets, "version": "1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, body)
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, body)
		if e.blobs.Len() != 1 {
			t.Fatalf("objects = %d, want the other registry's copy kept", e.blobs.Len())
		}
		rec := get(router, composerPath(otherSlug, "p2/"+widgets+".json"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if versions := decodeP2(t, rec.Body.Bytes(), widgets); len(versions) != 1 {
			t.Fatalf("the other registry's document = %v", versions)
		}
	})
}

// Purging a package with a published version is a 409 and changes nothing;
// purging after removing every version deletes every object, and a purged
// dev version can be uploaded again as it has no tombstone.
func TestAdmin_PurgePackageNeedsEveryVersionRemoved(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", buildZip(t, zipSpec{name: widgets, payload: "a"}))
		e.mustUpload(t, router, "1.1.0", buildZip(t, zipSpec{name: widgets, payload: "b"}))
		e.mustUpload(t, router, "dev-main", buildZip(t, zipSpec{name: widgets, payload: "c"}))
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})

		e.mustAdmin(t, http.StatusConflict, "purge", tokenAdmin, adminBody{"package": widgets})
		if e.blobs.Len() != 3 {
			t.Fatalf("a refused purge deleted objects: %d", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets})
		e.mustAdmin(t, http.StatusForbidden, "purge", "kurra_test", adminBody{"package": widgets})
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": widgets}))
		if res.State != "purged" || len(res.Versions) != 3 {
			t.Fatalf("purge result = %+v", res)
		}
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want 0", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusNotFound, "purge", tokenAdmin, adminBody{"package": "acme/nothing"})
		versions, _ := p2Versions(t, router, widgets)
		if len(versions) != 0 {
			t.Fatalf("p2 versions after the purge = %v", versions)
		}
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.0", pkgZip(t, widgets)), http.StatusConflict)
		e.mustUpload(t, router, "dev-main", buildZip(t, zipSpec{name: widgets, payload: "d"}))
	})
}

// Removal, restore and purge work alongside the reads.
func TestAdmin_RemoveRestorePurge(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"1.0.0", "1.2.0"} {
			e.mustUpload(t, router, v, buildZip(t, zipSpec{name: widgets, payload: v}))
		}
		zip := e.zipPath(t, router, widgets, "1.0.0")

		one := adminBody{"package": widgets, "version": "1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/"+widgets+".json"), "kurra_test"), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, one)
		requireStatus(t, get(router, zip, "kurra_test"), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets})
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": widgets})
		requireStatus(t, get(router, zip, "kurra_test"), http.StatusNotFound)
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want 0 after the purge", e.blobs.Len())
		}
	})
}

// A removed registry's content can still be purged, but not removed or
// restored.
func TestAdmin_PurgeAllowedOnARemovedRegistry(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", buildZip(t, zipSpec{name: widgets, payload: "a"}))
		e.mustUpload(t, router, "1.2.0", buildZip(t, zipSpec{name: widgets, payload: "b"}))
		one := adminBody{"package": widgets, "version": "1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		e.removeRegistry()

		e.mustAdmin(t, http.StatusNotFound, "restore", tokenAdmin, one)
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"package": widgets, "version": "1.2.0"})
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, one)
		if e.blobs.Len() != 1 {
			t.Fatalf("objects = %d, want only the purged version's object gone", e.blobs.Len())
		}
	})
}

// The admin routes act only on a hosted Composer registry of the caller's own
// tenant: another tenant's administrator, a mirror and an unknown registry are
// refused, and an administrator of this tenant cannot reach another tenant's
// path.
func TestAdmin_RegistryAndTenantScope(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, widgets))
		body := adminBody{"package": widgets, "version": "1.0.0"}

		other := "/api/v1/tenants/other-tenant/registries/" + e.hosted + "/composer-packages/remove"
		requireStatus(t, e.adminCallAt(other, tokenAdmin, body), http.StatusForbidden)
		e.mustAdmin(t, http.StatusForbidden, "remove", "kurra_test", body)
		e.mustAdmin(t, http.StatusForbidden, "remove", tokenReader, body)
		e.mustAdmin(t, http.StatusUnauthorized, "remove", "not-a-token", body)
		e.mustAdmin(t, http.StatusForbidden, "remove", tokenOther, body)

		requireStatus(t, e.adminCallAt(e.adminPath(e.mirror, "remove"), tokenAdmin, body), http.StatusConflict)
		requireStatus(t, e.adminCallAt(e.adminPath("00000000-0000-4000-8000-000000000000", "remove"), tokenAdmin, body), http.StatusNotFound)
		requireStatus(t, e.adminCallAt(e.adminPath("not-a-uuid", "remove"), tokenAdmin, body), http.StatusNotFound)

		// Another registry of the same tenant holds a package of its own.
		requireStatus(t, e.adminCallAt(e.adminPath(e.second, "remove"), tokenAdmin, body), http.StatusNotFound)
		requireStatus(t, get(router, e.zipPath(t, router, widgets, "1.0.0"), "kurra_test"), http.StatusOK)
	})
}

// Bodies that are not a valid request are refused before anything changes.
func TestAdmin_ValidatesTheBody(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, widgets))

		req := httptest.NewRequest(http.MethodPost, e.adminPath(e.hosted, "remove"), strings.NewReader("{not json"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tokenAdmin)
		requireStatus(t, serve(router, req), http.StatusBadRequest)

		for _, body := range []adminBody{
			{},
			{"package": ""},
			{"package": "Acme/Widgets"},
			{"package": "widgets"},
			{"package": widgets, "version": "master"},
			{"package": widgets, "version": "../1.0.0"},
		} {
			for _, action := range []string{"remove", "purge"} {
				e.mustAdmin(t, http.StatusUnprocessableEntity, action, tokenAdmin, body)
			}
		}
		requireStatus(t, get(router, e.zipPath(t, router, widgets, "1.0.0"), "kurra_test"), http.StatusOK)
	})
}

// Removal, restore and purge are audited with who did what, and a refused
// call is not.
func TestAdmin_AuditsEveryChange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", buildZip(t, zipSpec{name: widgets, payload: "a"}))
		e.mustUpload(t, router, "1.2.0", buildZip(t, zipSpec{name: widgets, payload: "b"}))
		rec := e.gov

		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})
		if ev := rec.last(t); ev.Kind != hosted.EventDelete || ev.Name != widgets || ev.Outcome != hosted.OutcomeSuccess ||
			ev.Metadata["via"] != "admin" || ev.Metadata["scope"] != "version" || !slices.Equal(metaList(ev, "versions"), []string{"1.0.0"}) ||
			ev.Actor == "" || ev.Registry.ID != e.hosted {
			t.Fatalf("remove event = %+v", ev)
		}
		before := len(rec.all())
		e.mustAdmin(t, http.StatusForbidden, "remove", "kurra_test", adminBody{"package": widgets, "version": "1.2.0"})
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"package": widgets, "version": "9.9.9"})
		if len(rec.all()) != before {
			t.Fatalf("refused calls reported %d events", len(rec.all())-before)
		}

		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})
		if ev := rec.last(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedRestore || ev.Version != "1.0.0" || ev.Outcome != hosted.OutcomeSuccess {
			t.Fatalf("restore event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets})
		if ev := rec.last(t); ev.Kind != hosted.EventDelete || ev.Metadata["scope"] != "package" || !slices.Contains(metaList(ev, "versions"), "1.0.0") || !slices.Contains(metaList(ev, "versions"), "1.2.0") {
			t.Fatalf("remove package event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})
		if ev := rec.last(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedPurge || ev.Metadata["scope"] != "version" || !slices.Contains(metaList(ev, "versions"), "1.0.0") {
			t.Fatalf("purge event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": widgets})
		if ev := rec.last(t); ev.Action != audit.ActionHostedPurge || ev.Metadata["scope"] != "package" {
			t.Fatalf("purge package event = %+v", ev)
		}
	})
}

// Removals racing uploads of the same package: whatever the interleaving, a
// version is either served and listed live, or gone from every route, and a
// removed version is never uploaded again.
func TestAdmin_RemovalRacingUpload(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", buildZip(t, zipSpec{name: widgets, payload: "seed"}))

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
		run(func() { e.adminCall("remove", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"}) })
		run(func() { e.adminCall("remove", tokenAdmin, adminBody{"package": widgets}) })
		versions := []string{"1.0.0", "1.2.0", "1.3.0"}
		for _, v := range versions {
			zipBytes := buildZip(t, zipSpec{name: widgets, payload: v})
			run(func() { e.upload(t, router, e.hosted, v, zipBytes) })
		}
		close(start)
		wg.Wait()

		listed, _ := p2Versions(t, router, widgets)
		for _, v := range versions {
			isListed := false
			for _, l := range listed {
				isListed = isListed || l == v
			}
			status := 0
			if isListed {
				status = get(router, e.zipPath(t, router, widgets, v), "kurra_test").Code
				if status != http.StatusOK {
					t.Fatalf("version %s is listed but its zip answers %d", v, status)
				}
				continue
			}
			// Never uploaded, or removed: a removed one is refused for good.
			code := e.upload(t, router, e.hosted, v, buildZip(t, zipSpec{name: widgets, payload: v + "-again"})).Code
			if code != http.StatusConflict && code != http.StatusCreated {
				t.Fatalf("re-upload of %s: status = %d", v, code)
			}
		}
		for _, l := range listed {
			if l == "1.0.0" {
				t.Fatal("1.0.0 was removed by two calls but is listed")
			}
		}
	})
}

// The ever-hosted release guard asks the handler whether every version of a
// package is purged, across the tenant's registries.
func TestAdmin_AllVersionsPurged(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		ctx := t.Context()
		purged := func(name string) bool {
			ok, err := e.handler.AllVersionsPurged(ctx, e.tenant, "composer", name)
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}
		if ok, _ := e.handler.AllVersionsPurged(ctx, e.tenant, "npm", widgets); ok {
			t.Fatal("another ecosystem's name reported purged")
		}
		e.mustUpload(t, router, "1.0.0", buildZip(t, zipSpec{name: widgets, payload: "a"}))
		e.mustUpload(t, router, "dev-main", buildZip(t, zipSpec{name: widgets, payload: "b"}))
		if purged(widgets) || purged("Acme/Widgets") {
			t.Fatal("an uploaded package reported purged")
		}
		if !purged("acme/never") {
			t.Fatal("a name with no rows must count as purged")
		}
		body := adminBody{"package": widgets}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, body)
		if purged(widgets) {
			t.Fatal("a removed package reported purged")
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})
		if purged(widgets) {
			t.Fatal("a package with a removed dev version reported purged")
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, body)
		if !purged(widgets) {
			t.Fatal("a fully purged package was not reported purged")
		}
	})
}

// ParseVersion decides which spellings reach the same removal: the release
// spellings share one key and a dev branch has its own.
func TestAdmin_SpellingsShareOneKey(t *testing.T) {
	want, _, err := composerpackage.ParseVersion("1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"v1.2.0", "1.2.0.0", "1.2", "V1.2"} {
		got, dev, err := composerpackage.ParseVersion(s)
		if err != nil || dev || got != want {
			t.Fatalf("ParseVersion(%q) = %q, %v, %v; want %q", s, got, dev, err, want)
		}
	}
}
