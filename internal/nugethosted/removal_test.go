package nugethosted_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
)

const widgets = "Acme.Widgets"

// adminPath is the admin route of a registry's removal, restore or purge.
func (e *env) adminPath(registryID, action string) string {
	return "/api/v1/tenants/" + e.tenant + "/registries/" + registryID + "/nuget-packages/" + action
}

// adminBody is the JSON body of an admin call.
type adminBody map[string]string

func (e *env) adminCallAt(path, token string, body adminBody) *httptest.ResponseRecorder {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return e.adminDo(e.router(), http.MethodPost, path, token, string(raw))
}

// adminCall calls an admin route of the hosted registry with a bearer token.
func (e *env) adminCall(action, token string, body adminBody) *httptest.ResponseRecorder {
	return e.adminCallAt(e.adminPath(e.hosted, action), token, body)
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

// nupkgPath is the flat-container URL of a package file of the main hosted
// registry.
func nupkgPath(id, version string) string {
	lower := strings.ToLower(id)
	return hostedURL + "/v3-flatcontainer/" + lower + "/" + version + "/" + lower + "." + version + ".nupkg"
}

func nuspecPath(id, version string) string {
	lower := strings.ToLower(id)
	return hostedURL + "/v3-flatcontainer/" + lower + "/" + version + "/" + lower + ".nuspec"
}

// listedVersions is the flat-container version list of id, and the response.
func listedVersions(t *testing.T, router http.Handler, id string) ([]string, *httptest.ResponseRecorder) {
	t.Helper()
	rec := get(router, hostedURL+"/v3-flatcontainer/"+strings.ToLower(id)+"/index.json")
	if rec.Code == http.StatusNotFound {
		return nil, rec
	}
	requireStatus(t, rec, http.StatusOK)
	var doc struct {
		Versions []string `json:"versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode version list %s: %v", rec.Body.String(), err)
	}
	return doc.Versions, rec
}

// requireGone requires every route that serves a version of widgets to answer
// 404 for it: the package files (GET and HEAD) and its registration leaf, and
// that it is out of the version list.
func requireGone(t *testing.T, router http.Handler, version string) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, path := range []string{
			nupkgPath(widgets, version),
			nuspecPath(widgets, version),
			hostedURL + "/v3/registration/acme.widgets/" + version + ".json",
		} {
			if rec := request(router, method, path, "kurra_test", nil, nil); rec.Code != http.StatusNotFound {
				t.Fatalf("%s %s = %d, want 404", method, path, rec.Code)
			}
		}
	}
	versions, _ := listedVersions(t, router, widgets)
	for _, v := range versions {
		if v == version {
			t.Fatalf("version list %v still has %s", versions, version)
		}
	}
}

// A removed version answers 404 on every route at once, listed or unlisted,
// leaves the version list, registration and search, cannot be pushed again in
// any spelling, and never reaches a mirror. Other versions are untouched and the
// content stays.
func TestRemoval_VersionIsGoneEverywhere(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			mustPush(t, router, buildNupkg(t, pkgOpts{id: widgets, version: v, description: v}))
		}
		unlist(t, router, widgets, "1.2.0") // removal reaches unlisted versions too
		blobs := e.blobs.Len()
		_, before := listedVersions(t, router, widgets)

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": "acme.widgets", "version": "1.2.0.0"}))
		if res.Package != "acme.widgets" || res.State != "removed" || len(res.Versions) != 1 || res.Versions[0] != "1.2.0" {
			t.Fatalf("remove result = %+v", res)
		}

		requireGone(t, router, "1.2.0")
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			requireStatus(t, request(router, method, nupkgPath(widgets, "1.1.0"), "kurra_test", nil, nil), http.StatusOK)
		}
		versions, after := listedVersions(t, router, widgets)
		if len(versions) != 2 || versions[0] != "1.0.0" || versions[1] != "1.1.0" {
			t.Fatalf("version list = %v, want the removed one gone", versions)
		}
		if after.Header().Get("ETag") == before.Header().Get("ETag") {
			t.Fatal("a removal left the version list ETag unchanged")
		}
		stale := conditional(router, http.MethodGet, hostedURL+"/v3-flatcontainer/acme.widgets/index.json", map[string]string{"If-None-Match": before.Header().Get("ETag")})
		requireStatus(t, stale, http.StatusOK)

		reg := get(router, hostedURL+"/v3/registration/acme.widgets/index.json")
		requireStatus(t, reg, http.StatusOK)
		if strings.Contains(reg.Body.String(), "1.2.0") {
			t.Fatalf("registration still names the removed version: %s", reg.Body.String())
		}
		search := get(router, hostedURL+"/v3/search?q=acme")
		requireStatus(t, search, http.StatusOK)
		if strings.Contains(search.Body.String(), "1.2.0") {
			t.Fatalf("search still names the removed version: %s", search.Body.String())
		}

		// The version is never pushed again, in any spelling, and a refused
		// push writes nothing.
		for _, spelling := range []string{"1.2.0", "1.2", "1.2.0.0", "1.2.0+build"} {
			rec := push(router, hostedURL, buildNupkg(t, pkgOpts{id: "ACME.WIDGETS", version: spelling, description: "again"}), t)
			requireStatus(t, rec, http.StatusForbidden)
			if !strings.Contains(rec.Body.String(), "removed") {
				t.Fatalf("push over a removed version (%s): body = %s", spelling, rec.Body.String())
			}
		}
		// A removed version cannot be unlisted, relisted or deprecated back to life.
		requireStatus(t, request(router, http.MethodPost, hostedURL+"/v3/push/acme.widgets/1.2.0", tokenAdmin, nil, nil), http.StatusNotFound)
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/acme.widgets/1.2.0", tokenAdmin, nil, nil), http.StatusNotFound)
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("the mirror's upstream got %d requests, want 0", e.upstreamHits.Load())
		}
		if e.blobs.Len() != blobs {
			t.Fatalf("objects = %d, want %d: removal keeps the content and a refused push writes none", e.blobs.Len(), blobs)
		}

		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"package": widgets, "version": "1.2.0"})
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"package": widgets, "version": "9.9.9"})
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"package": "Acme.Nothing", "version": "1.0.0"})
		requireStatus(t, get(router, nupkgPath(widgets, "1.1.0")), http.StatusOK)
	})
}

// Removing a package removes every published version; the id stays the
// registry's, its version list is a 404 and a new version pushes.
func TestRemoval_PackageKeepsTheIDWithNoVersions(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			mustPush(t, router, simple(t, widgets, v))
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets, "reason": "bad release train"}))
		if res.State != "removed" || len(res.Versions) != 2 {
			t.Fatalf("remove result = %+v, want the two versions still published", res)
		}
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			requireStatus(t, push(router, hostedURL, simple(t, widgets, v), t), http.StatusForbidden)
			requireGone(t, router, v)
		}
		if versions, rec := listedVersions(t, router, widgets); versions != nil || rec.Code != http.StatusNotFound {
			t.Fatalf("version list of a package with nothing published = %d %v", rec.Code, versions)
		}
		requireStatus(t, get(router, hostedURL+"/v3/registration/acme.widgets/index.json"), http.StatusNotFound)
		search := get(router, hostedURL+"/v3/search?q=acme.widgets")
		requireStatus(t, search, http.StatusOK)
		if strings.Contains(search.Body.String(), "Acme.Widgets") {
			t.Fatalf("search lists a removed package: %s", search.Body.String())
		}
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"package": widgets})

		mustPush(t, router, simple(t, widgets, "1.3.0"))
		if versions, _ := listedVersions(t, router, widgets); len(versions) != 1 || versions[0] != "1.3.0" {
			t.Fatalf("version list = %v, want only the new version", versions)
		}
	})
}

// The protocol's delete stays an unlist: it is not a removal, so it leaves no
// tombstone and the version stays downloadable and can be relisted.
func TestRemoval_ProtocolDeleteIsStillAnUnlist(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, widgets, "1.0.0"))
		unlist(t, router, widgets, "1.0.0")
		requireStatus(t, get(router, nupkgPath(widgets, "1.0.0")), http.StatusOK)
		requireStatus(t, request(router, http.MethodPost, hostedURL+"/v3/push/"+widgets+"/1.0.0", tokenAdmin, nil, nil), http.StatusOK)
		requireStatus(t, push(router, hostedURL, simple(t, widgets, "1.0.0"), t), http.StatusConflict)
	})
}

// Restore brings a version back inside the retention window, clears the
// tombstone and moves the document's ETag; outside the window, after a purge,
// or for a version never removed it is a 409; and it needs registries:admin.
func TestRemoval_Restore(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, widgets, "1.0.0"))
		restore := adminBody{"package": widgets, "version": "1.0.0"}

		e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, restore) // not removed
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, restore)

		e.mustAdmin(t, http.StatusForbidden, "restore", "kurra_test", restore) // nuget:publish is not registries:admin
		e.mustAdmin(t, http.StatusForbidden, "restore", tokenReader, restore)
		e.mustAdmin(t, http.StatusNotFound, "restore", tokenAdmin, adminBody{"package": widgets, "version": "9.9.9"})
		e.mustAdmin(t, http.StatusUnprocessableEntity, "restore", tokenAdmin, adminBody{"package": widgets})
		requireGone(t, router, "1.0.0")

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, adminBody{"package": "acme.widgets", "version": "1.0"}))
		if res.Package != "acme.widgets" || res.State != "ready" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("restore result = %+v", res)
		}
		requireStatus(t, get(router, nupkgPath(widgets, "1.0.0")), http.StatusOK)
		if versions, _ := listedVersions(t, router, widgets); len(versions) != 1 || versions[0] != "1.0.0" {
			t.Fatalf("version list after the restore = %v", versions)
		}
		// It exists again, so a push is a duplicate, not a removal.
		rec := push(router, hostedURL, simple(t, widgets, "1.0.0"), t)
		requireStatus(t, rec, http.StatusConflict)
		e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, restore) // ready again

		// Past the retention period (30 days).
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, restore)
		e.ageRemovals(widgets, 31*24*time.Hour)
		rec = e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, restore)
		if !strings.Contains(rec.Body.String(), "retention") {
			t.Fatalf("restore after retention: body = %s", rec.Body.String())
		}
		requireGone(t, router, "1.0.0")

		// After a purge.
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, restore)
		rec = e.mustAdmin(t, http.StatusConflict, "restore", tokenAdmin, restore)
		if !strings.Contains(rec.Body.String(), "purged") {
			t.Fatalf("restore after purge: body = %s", rec.Body.String())
		}
	})
}

// Purge deletes the .nupkg no other version references, keeps the permanent
// tombstone, is repeatable and needs registries:hard_delete.
func TestRemoval_PurgeDeletesContentAndKeepsTheTombstone(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Other", "1.0.0"))
		mustPush(t, router, simple(t, widgets, "1.0.0"))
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

		requireStatus(t, push(router, hostedURL, simple(t, widgets, "1.0.0"), t), http.StatusForbidden)
		requireStatus(t, push(router, hostedURL, simple(t, widgets, "1.0"), t), http.StatusForbidden)
		if e.blobs.Len() != base-1 {
			t.Fatalf("a refused re-push wrote an object: %d", e.blobs.Len())
		}
		requireStatus(t, get(router, nupkgPath("Acme.Other", "1.0.0")), http.StatusOK)
	})
}

// Two versions with identical bytes cannot exist (the .nuspec differs), but a
// package pushed to two registries shares nothing: content lives under its
// registry's own prefix, so a purge in one never deletes the other's copy.
func TestRemoval_PurgeLeavesAnotherRegistrysCopy(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		same := simple(t, widgets, "1.0.0")
		mustPush(t, router, same)
		requireStatus(t, push(router, "/nuget/"+otherSlug, same, t), http.StatusCreated)
		if e.blobs.Len() != 2 {
			t.Fatalf("objects = %d, want one per registry", e.blobs.Len())
		}

		body := adminBody{"package": widgets, "version": "1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, body)
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, body)
		if e.blobs.Len() != 1 {
			t.Fatalf("objects = %d, want the other registry's copy kept", e.blobs.Len())
		}
		requireStatus(t, get(router, "/nuget/"+otherSlug+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg"), http.StatusOK)
	})
}

// Purging a package with a published version is a 409 and changes nothing;
// purging after removing every version deletes every object.
func TestRemoval_PurgePackageNeedsEveryVersionRemoved(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, widgets, "1.0.0"))
		mustPush(t, router, simple(t, widgets, "1.1.0"))
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})

		e.mustAdmin(t, http.StatusConflict, "purge", tokenAdmin, adminBody{"package": widgets})
		if e.blobs.Len() != 2 {
			t.Fatalf("a refused purge deleted objects: %d", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets})
		e.mustAdmin(t, http.StatusForbidden, "purge", "kurra_test", adminBody{"package": widgets})
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": widgets}))
		if res.State != "purged" || len(res.Versions) != 2 {
			t.Fatalf("purge result = %+v", res)
		}
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want 0", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusNotFound, "purge", tokenAdmin, adminBody{"package": "Acme.Nothing"})
		requireStatus(t, push(router, hostedURL, simple(t, widgets, "1.0.0"), t), http.StatusForbidden)
	})
}

// A lapsed license refuses pushes but never removal, restore, purge or the
// reads.
func TestRemoval_NotGatedByTheLicense(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, v := range []string{"1.0.0", "1.2.0"} {
			mustPush(t, router, buildNupkg(t, pkgOpts{id: widgets, version: v, description: v}))
		}
		e.ent.licensed.Store(false)

		requireStatus(t, push(router, hostedURL, simple(t, widgets, "1.3.0"), t), http.StatusForbidden)
		one := adminBody{"package": widgets, "version": "1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json"), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, one)
		requireStatus(t, get(router, nupkgPath(widgets, "1.0.0")), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets})
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": widgets})
		requireStatus(t, get(router, nupkgPath(widgets, "1.0.0")), http.StatusNotFound)
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want 0 after the purge", e.blobs.Len())
		}
	})
}

// A removed registry's content can still be purged, but not removed or
// restored.
func TestRemoval_PurgeAllowedOnARemovedRegistry(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, buildNupkg(t, pkgOpts{id: widgets, version: "1.0.0", description: "a"}))
		mustPush(t, router, buildNupkg(t, pkgOpts{id: widgets, version: "1.2.0", description: "b"}))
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

// The admin routes act only on a hosted NuGet registry of the caller's own
// tenant: another tenant's administrator, a mirror and an unknown registry are
// refused.
func TestRemoval_RegistryAndTenantScope(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, widgets, "1.0.0"))
		body := adminBody{"package": widgets, "version": "1.0.0"}

		other := "/api/v1/tenants/other-tenant/registries/" + e.hosted + "/nuget-packages/remove"
		requireStatus(t, e.adminCallAt(other, tokenAdmin, body), http.StatusForbidden)
		e.mustAdmin(t, http.StatusForbidden, "remove", "kurra_test", body)
		e.mustAdmin(t, http.StatusForbidden, "remove", tokenReader, body)
		e.mustAdmin(t, http.StatusUnauthorized, "remove", "not-a-token", body)
		e.mustAdmin(t, http.StatusForbidden, "remove", tokenOther, body)

		requireStatus(t, e.adminCallAt(e.adminPath(e.mirror, "remove"), tokenAdmin, body), http.StatusConflict)
		requireStatus(t, e.adminCallAt(e.adminPath("00000000-0000-4000-8000-000000000000", "remove"), tokenAdmin, body), http.StatusNotFound)
		requireStatus(t, e.adminCallAt(e.adminPath("not-a-uuid", "remove"), tokenAdmin, body), http.StatusNotFound)

		// Another registry of the same tenant holds no package of this id.
		requireStatus(t, e.adminCallAt(e.adminPath(e.second, "remove"), tokenAdmin, body), http.StatusNotFound)
		requireStatus(t, get(router, nupkgPath(widgets, "1.0.0")), http.StatusOK)
	})
}

// Bodies that are not a valid request are refused before anything changes.
func TestRemoval_ValidatesTheBody(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, widgets, "1.0.0"))

		rec := e.adminDo(router, http.MethodPost, e.adminPath(e.hosted, "remove"), tokenAdmin, "{not json")
		requireStatus(t, rec, http.StatusBadRequest)

		for _, body := range []adminBody{
			{},
			{"package": ""},
			{"package": "not valid!"},
			{"package": "Ünicode.Pkg"},
			{"package": widgets, "version": "master"},
			{"package": widgets, "version": "../1.0.0"},
		} {
			for _, action := range []string{"remove", "purge"} {
				e.mustAdmin(t, http.StatusUnprocessableEntity, action, tokenAdmin, body)
			}
		}
		requireStatus(t, get(router, nupkgPath(widgets, "1.0.0")), http.StatusOK)
	})
}

// Removal, restore and purge are audited with who did what, and a refused call
// is not.
func TestRemoval_AuditsEveryChange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, buildNupkg(t, pkgOpts{id: widgets, version: "1.0.0", description: "a"}))
		mustPush(t, router, buildNupkg(t, pkgOpts{id: widgets, version: "1.2.0", description: "b"}))
		rec := e.gov
		rec.reset()

		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})
		ev := rec.only(t)
		if ev.Kind != hosted.EventDelete || ev.Name != widgets || ev.Outcome != hosted.OutcomeSuccess ||
			!strings.Contains(ev.Detail, "via=admin") || !strings.Contains(ev.Detail, "scope=version") || !strings.Contains(ev.Detail, "1.0.0") ||
			ev.Actor == "" || ev.Registry.ID != e.hosted {
			t.Fatalf("remove event = %+v", ev)
		}
		rec.reset()
		e.mustAdmin(t, http.StatusForbidden, "remove", "kurra_test", adminBody{"package": widgets, "version": "1.2.0"})
		e.mustAdmin(t, http.StatusNotFound, "remove", tokenAdmin, adminBody{"package": widgets, "version": "9.9.9"})
		if n := len(rec.all()); n != 0 {
			t.Fatalf("refused calls reported %d events", n)
		}

		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})
		if ev := rec.only(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedRestore || ev.Version != "1.0.0" || ev.Outcome != hosted.OutcomeSuccess {
			t.Fatalf("restore event = %+v", ev)
		}
		rec.reset()
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": widgets})
		if ev := rec.only(t); ev.Kind != hosted.EventDelete || !strings.Contains(ev.Detail, "scope=package") || !strings.Contains(ev.Detail, "1.0.0") || !strings.Contains(ev.Detail, "1.2.0") {
			t.Fatalf("remove package event = %+v", ev)
		}
		rec.reset()
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})
		if ev := rec.only(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedPurge || !strings.Contains(ev.Detail, "scope=version") || !strings.Contains(ev.Detail, "1.0.0") {
			t.Fatalf("purge event = %+v", ev)
		}
		rec.reset()
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": widgets})
		if ev := rec.only(t); ev.Action != audit.ActionHostedPurge || !strings.Contains(ev.Detail, "scope=package") {
			t.Fatalf("purge package event = %+v", ev)
		}
	})
}

// Removals racing pushes of the same package: whatever the interleaving, a
// version is either served and listed live, or gone from every route, and a
// removed version is never pushed again.
func TestRemoval_RacingPush(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, buildNupkg(t, pkgOpts{id: widgets, version: "1.0.0", description: "seed"}))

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
			nupkg := buildNupkg(t, pkgOpts{id: widgets, version: v, description: v})
			run(func() { push(router, hostedURL, nupkg, t) })
		}
		close(start)
		wg.Wait()

		listed, _ := listedVersions(t, router, widgets)
		for _, v := range versions {
			isListed := false
			for _, l := range listed {
				isListed = isListed || l == v
			}
			if isListed {
				if code := get(router, nupkgPath(widgets, v)).Code; code != http.StatusOK {
					t.Fatalf("version %s is listed but its package answers %d", v, code)
				}
				continue
			}
			// Never pushed, or removed: a removed one is refused for good.
			code := push(router, hostedURL, buildNupkg(t, pkgOpts{id: widgets, version: v, description: v + " again"}), t).Code
			if code != http.StatusForbidden && code != http.StatusCreated {
				t.Fatalf("re-push of %s: status = %d", v, code)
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
func TestRemoval_AllVersionsPurged(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		ctx := t.Context()
		purged := func(name string) bool {
			ok, err := e.handler.AllVersionsPurged(ctx, e.tenant, "nuget", name)
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}
		if ok, _ := e.handler.AllVersionsPurged(ctx, e.tenant, "npm", widgets); ok {
			t.Fatal("another ecosystem's name reported purged")
		}
		mustPush(t, router, simple(t, widgets, "1.0.0"))
		mustPush(t, router, simple(t, widgets, "1.1.0"))
		if purged(widgets) || purged("ACME.widgets") {
			t.Fatal("a pushed package reported purged")
		}
		if !purged("Acme.Never") {
			t.Fatal("a name with no rows must count as purged")
		}
		body := adminBody{"package": widgets}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, body)
		if purged(widgets) {
			t.Fatal("a removed package reported purged")
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": widgets, "version": "1.0.0"})
		if purged(widgets) {
			t.Fatal("a package with a removed version reported purged")
		}
		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, body)
		if !purged(widgets) {
			t.Fatal("a fully purged package was not reported purged")
		}
	})
}

// ParseVersion decides which spellings reach the same removal.
func TestRemoval_SpellingsShareOneKey(t *testing.T) {
	want, err := nugetpackage.ParseVersion("1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"1.2", "1.2.0.0", "1.02.0", "1.2.0+build"} {
		if got, err := nugetpackage.ParseVersion(s); err != nil || got != want {
			t.Fatalf("ParseVersion(%q) = %q, %v; want %q", s, got, err, want)
		}
	}
}
