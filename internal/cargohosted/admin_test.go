package cargohosted_test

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
	"github.com/kurra-dev/kurra/internal/registry/cargo"
)

// crateURL is the admin route of a crate of the hosted registry.
func (e *env) crateURL(name string, parts ...string) string {
	path := "/api/v1/tenants/" + e.tenant + "/registries/" + e.hosted + "/cargo-crates/" + name
	for _, p := range parts {
		path += "/" + p
	}
	return path
}

// adminDo calls an admin route with a bearer token.
func (e *env) adminDo(method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.router().ServeHTTP(rec, req)
	return rec
}

func (e *env) mustAdmin(t *testing.T, want int, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	rec := e.adminDo(method, path, token)
	if rec.Code != want {
		t.Fatalf("%s %s: status = %d, want %d, body = %s", method, path, rec.Code, want, rec.Body.String())
	}
	return rec
}

type adminResult struct {
	Name     string   `json:"name"`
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

func downloadPath(name, version string) string {
	return hostedURL + "/api/v1/crates/" + name + "/" + version + "/download"
}

func indexPath(name string) string { return hostedURL + "/" + cargo.IndexPath(strings.ToLower(name)) }

// yankedByVersion maps the versions of an index file to their yanked flag.
func yankedByVersion(t *testing.T, rec *httptest.ResponseRecorder) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, line := range indexLines(t, rec) {
		out[line["vers"].(string)] = line["yanked"].(bool)
	}
	return out
}

// Removing a version takes it out of every route at once: the download answers
// 404 with a message cargo prints, the index keeps the line but marks it yanked,
// yank and unyank refuse it, and it never reaches the public mirror, even for
// a name the mirror has. The version cannot be published again in any
// spelling, the other versions are untouched, and the content stays.
func TestAdmin_RemoveVersionIsGoneEverywhere(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		// "foo" is a name the fake public mirror serves.
		mustPublish(t, router, publishSpec{meta: meta("foo", "1.0.0+build"), crate: []byte("one")})
		mustPublish(t, router, publishSpec{meta: meta("foo", "2.0.0"), crate: []byte("two")})
		blobs := e.blobs.Len()
		etag := get(router, indexPath("foo"), "kurra_test").Header().Get("ETag")

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("FOO", "1.0.0+other"), tokenAdmin))
		if res.Name != "foo" || res.State != "removed" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0+build" {
			t.Fatalf("remove result = %+v", res)
		}

		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := request(router, method, downloadPath("foo", "1.0.0+build"), "kurra_test", nil)
			requireStatus(t, rec, http.StatusNotFound)
			if method == http.MethodGet {
				if detail := errorDetail(t, rec); !strings.Contains(detail, "removed by an administrator") || !strings.Contains(detail, "1.0.0+build") {
					t.Fatalf("download detail = %q", detail)
				}
			}
		}
		if rec := get(router, downloadPath("foo", "2.0.0"), "kurra_test"); rec.Code != http.StatusOK || rec.Body.String() != "two" {
			t.Fatalf("the other version: status = %d, body = %q", rec.Code, rec.Body.String())
		}

		rec := get(router, indexPath("foo"), "kurra_test")
		if rec.Header().Get("ETag") == etag {
			t.Fatal("the index ETag did not change with the removal")
		}
		if got := yankedByVersion(t, rec); len(got) != 2 || !got["1.0.0+build"] || got["2.0.0"] {
			t.Fatalf("index yanked flags = %v, want the removed version yanked and the other not", got)
		}

		yank := hostedURL + "/api/v1/crates/foo/1.0.0+build/"
		for _, c := range []struct{ method, path string }{{http.MethodDelete, yank + "yank"}, {http.MethodPut, yank + "unyank"}} {
			rec := doCargoRequest(router, c.method, c.path, tokenAdmin, nil)
			if detail := requireCargoError(t, rec, http.StatusNotFound); !strings.Contains(detail, "removed by an administrator") {
				t.Fatalf("%s detail = %q", c.path, detail)
			}
		}

		for _, name := range []string{"foo", "FOO"} {
			for _, version := range []string{"1.0.0+build", "1.0.0", "1.0.0+other"} {
				rec := publish(t, router, publishSpec{meta: meta(name, version), crate: []byte("evil")})
				if detail := requireCargoError(t, rec, http.StatusConflict); !strings.Contains(detail, "removed") {
					t.Fatalf("republish %s %s: detail = %q", name, version, detail)
				}
			}
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("the public mirror got %d requests, want 0", e.upstreamHits.Load())
		}
		if e.blobs.Len() != blobs {
			t.Fatalf("objects = %d, want %d: removal keeps the content and a refused publish writes none", e.blobs.Len(), blobs)
		}

		// A version removed once is not removed again; unknown names and
		// versions are 404.
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.crateURL("foo", "1.0.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.crateURL("foo", "9.9.9"), tokenAdmin)
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.crateURL("nothing", "1.0.0"), tokenAdmin)
	})
}

// Removing a whole crate removes every published version; the index still
// answers with every line marked yanked, the name stays the registry's, and a
// new version publishes.
func TestAdmin_RemoveCrate(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "1.0.0")})
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "2.0.0")})
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("my-crate", "1.0.0"), tokenAdmin)

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("My_Crate"), tokenAdmin))
		if res.State != "removed" || len(res.Versions) != 1 || res.Versions[0] != "2.0.0" {
			t.Fatalf("remove result = %+v, want only the version still published", res)
		}
		if got := yankedByVersion(t, get(router, indexPath("my-crate"), "kurra_test")); len(got) != 2 || !got["1.0.0"] || !got["2.0.0"] {
			t.Fatalf("index yanked flags = %v, want both yanked", got)
		}
		for _, v := range []string{"1.0.0", "2.0.0"} {
			requireStatus(t, get(router, downloadPath("my-crate", v), "kurra_test"), http.StatusNotFound)
			requireStatus(t, publish(t, router, publishSpec{meta: meta("my-crate", v)}), http.StatusConflict)
		}
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.crateURL("my-crate"), tokenAdmin)
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "3.0.0"), crate: []byte("three")})
		if got := yankedByVersion(t, get(router, indexPath("my-crate"), "kurra_test")); len(got) != 3 || got["3.0.0"] {
			t.Fatalf("index yanked flags = %v, want 3.0.0 live", got)
		}
	})
}

// Restore brings a version back inside the retention window with the author's
// own yank flag, clears the tombstone and moves the index ETag; outside the
// window, after a purge, or for a version never removed it is a 409; and it
// needs registries:admin.
func TestAdmin_Restore(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "1.0.0"), crate: []byte("one")})
		restore := e.crateURL("my-crate", "1.0.0", "restore")

		e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin) // not removed
		requireStatus(t, doCargoRequest(router, http.MethodDelete, hostedURL+"/api/v1/crates/my-crate/1.0.0/yank", tokenAdmin, nil), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("my-crate", "1.0.0"), tokenAdmin)
		removedETag := get(router, indexPath("my-crate"), "kurra_test").Header().Get("ETag")

		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, restore, "kurra_test") // cargo:publish is not registries:admin
		if e.database == nil {
			e.mustAdmin(t, http.StatusForbidden, http.MethodPost, restore, tokenDeleter) // nor is cargo:delete
		}
		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, restore, tokenReader)
		e.mustAdmin(t, http.StatusNotFound, http.MethodPost, e.crateURL("my-crate", "9.9.9", "restore"), tokenAdmin)
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodPost, restore, tokenAdmin))
		if res.Name != "my-crate" || res.State != "ready" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("restore result = %+v", res)
		}
		if rec := get(router, downloadPath("my-crate", "1.0.0"), "kurra_test"); rec.Code != http.StatusOK || rec.Body.String() != "one" {
			t.Fatalf("restored download: status = %d, body = %q", rec.Code, rec.Body.String())
		}
		rec := get(router, indexPath("my-crate"), "kurra_test")
		if rec.Header().Get("ETag") == removedETag {
			t.Fatal("the index ETag did not change with the restore")
		}
		if got := yankedByVersion(t, rec); !got["1.0.0"] {
			t.Fatalf("index after the restore = %v: the author's own yank flag must come back", got)
		}
		requireStatus(t, doCargoRequest(router, http.MethodPut, hostedURL+"/api/v1/crates/my-crate/1.0.0/unyank", tokenAdmin, nil), http.StatusOK)
		requireStatus(t, publish(t, router, publishSpec{meta: meta("my-crate", "1.0.0")}), http.StatusConflict) // exists again
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin)                               // ready again

		// Past the retention period (30 days).
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("my-crate", "1.0.0"), tokenAdmin)
		e.ageRemovals("my-crate", 31*24*time.Hour)
		rec = e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin)
		if !strings.Contains(rec.Body.String(), "retention") {
			t.Fatalf("restore after retention: body = %s", rec.Body.String())
		}
		requireStatus(t, get(router, downloadPath("my-crate", "1.0.0"), "kurra_test"), http.StatusNotFound)

		// After a purge.
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("my-crate", "1.0.0", "purge"), tokenAdmin)
		rec = e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin)
		if !strings.Contains(rec.Body.String(), "purged") {
			t.Fatalf("restore after purge: body = %s", rec.Body.String())
		}
	})
}

// Purge deletes the content no other version references, keeps the permanent
// tombstone and the yanked index line, is repeatable and needs
// registries:hard_delete.
func TestAdmin_PurgeDeletesContentAndKeepsTheTombstone(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		shared := []byte("identical bytes")
		mustPublish(t, router, publishSpec{meta: meta("one-crate", "1.0.0"), crate: shared})
		mustPublish(t, router, publishSpec{meta: meta("two-crate", "1.0.0"), crate: shared})
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "1.0.0"), crate: []byte("mine")})
		base := e.blobs.Len()
		if base != 2 {
			t.Fatalf("objects = %d, want 2 (one shared, one own)", base)
		}

		purge := e.crateURL("my-crate", "1.0.0", "purge")
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, purge, tokenAdmin) // not removed
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("my-crate", "1.0.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, purge, "kurra_test")
		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, purge, tokenReader)
		if e.blobs.Len() != base {
			t.Fatalf("a refused purge deleted objects: %d, want %d", e.blobs.Len(), base)
		}
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodPost, purge, tokenAdmin))
		if res.State != "purged" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("purge result = %+v", res)
		}
		if e.blobs.Len() != base-1 {
			t.Fatalf("objects = %d, want %d: the version's own object is gone", e.blobs.Len(), base-1)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, purge, tokenAdmin) // repeatable
		e.mustAdmin(t, http.StatusNotFound, http.MethodPost, e.crateURL("my-crate", "9.9.9", "purge"), tokenAdmin)

		requireStatus(t, get(router, downloadPath("my-crate", "1.0.0"), "kurra_test"), http.StatusNotFound)
		if got := yankedByVersion(t, get(router, indexPath("my-crate"), "kurra_test")); !got["1.0.0"] {
			t.Fatalf("index after the purge = %v, want the line kept and yanked", got)
		}
		requireStatus(t, publish(t, router, publishSpec{meta: meta("my-crate", "1.0.0"), crate: []byte("mine")}), http.StatusConflict)
		if e.blobs.Len() != base-1 {
			t.Fatalf("a refused republish wrote an object: %d", e.blobs.Len())
		}

		// Shared content goes with its last reference only.
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("one-crate"), tokenAdmin)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("one-crate", "purge"), tokenAdmin)
		if e.blobs.Len() != base-1 {
			t.Fatalf("objects = %d: the shared object was deleted while two-crate still has it", e.blobs.Len())
		}
		if rec := get(router, downloadPath("two-crate", "1.0.0"), "kurra_test"); rec.Code != http.StatusOK || rec.Body.String() != string(shared) {
			t.Fatalf("two-crate download: status = %d", rec.Code)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("two-crate", "1.0.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("two-crate", "purge"), tokenAdmin)
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want 0 once the last reference is purged", e.blobs.Len())
		}
	})
}

// Purging a crate with a published version is a 409 and changes nothing.
func TestAdmin_PurgeCrateNeedsEveryVersionRemoved(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "1.0.0"), crate: []byte("one")})
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "2.0.0"), crate: []byte("two")})
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("my-crate", "1.0.0"), tokenAdmin)

		e.mustAdmin(t, http.StatusConflict, http.MethodPost, e.crateURL("my-crate", "purge"), tokenAdmin)
		if e.blobs.Len() != 2 {
			t.Fatalf("a refused purge deleted objects: %d", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("my-crate"), tokenAdmin)
		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, e.crateURL("my-crate", "purge"), "kurra_test")
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("my-crate", "purge"), tokenAdmin))
		if res.State != "purged" || len(res.Versions) != 2 {
			t.Fatalf("purge result = %+v", res)
		}
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want 0", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusNotFound, http.MethodPost, e.crateURL("nothing", "purge"), tokenAdmin)
	})
}

// A lapsed license refuses publishing but never removal, restore, purge or the
// reads, and yank still works on what is published.
func TestAdmin_NotGatedByTheLicense(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "1.0.0"), crate: []byte("one")})
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "2.0.0"), crate: []byte("two")})
		e.ent.licensed.Store(false)

		requireStatus(t, publish(t, router, publishSpec{meta: meta("my-crate", "3.0.0")}), http.StatusForbidden)
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("my-crate", "1.0.0"), tokenAdmin)
		requireStatus(t, get(router, indexPath("my-crate"), "kurra_test"), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("my-crate", "1.0.0", "restore"), tokenAdmin)
		requireStatus(t, get(router, downloadPath("my-crate", "1.0.0"), "kurra_test"), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("my-crate"), tokenAdmin)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("my-crate", "purge"), tokenAdmin)
		requireStatus(t, get(router, downloadPath("my-crate", "2.0.0"), "kurra_test"), http.StatusNotFound)
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want 0 after the purge", e.blobs.Len())
		}
	})
}

// The admin routes act only on a hosted Cargo registry of the caller's own
// tenant: another tenant's administrator, a mirror, another ecosystem's id and
// an unknown registry are refused, and an administrator of this tenant cannot
// reach another tenant's path.
func TestAdmin_RegistryAndTenantScope(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "1.0.0")})

		other := "/api/v1/tenants/other-tenant/registries/" + e.hosted + "/cargo-crates/my-crate/1.0.0"
		e.mustAdmin(t, http.StatusForbidden, http.MethodDelete, other, tokenAdmin)
		e.mustAdmin(t, http.StatusForbidden, http.MethodDelete, e.crateURL("my-crate", "1.0.0"), "kurra_test")
		e.mustAdmin(t, http.StatusForbidden, http.MethodDelete, e.crateURL("my-crate", "1.0.0"), tokenReader)
		e.mustAdmin(t, http.StatusUnauthorized, http.MethodDelete, e.crateURL("my-crate", "1.0.0"), "not-a-token")

		mirror := "/api/v1/tenants/" + e.tenant + "/registries/" + mirrorIDOf(t, e) + "/cargo-crates/my-crate/1.0.0"
		e.mustAdmin(t, http.StatusConflict, http.MethodDelete, mirror, tokenAdmin)
		unknown := "/api/v1/tenants/" + e.tenant + "/registries/00000000-0000-4000-8000-000000000000/cargo-crates/my-crate/1.0.0"
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, unknown, tokenAdmin)

		requireStatus(t, get(router, downloadPath("my-crate", "1.0.0"), "kurra_test"), http.StatusOK)
	})
}

// mirrorIDOf is the id of the tenant's Cargo mirror registry.
func mirrorIDOf(t *testing.T, e *env) string {
	t.Helper()
	if e.fake != nil {
		return mirrorID
	}
	var id string
	if err := e.database.NewRaw("SELECT id FROM registries WHERE tenant_id = ? AND ecosystem = 'cargo' AND kind = 'mirror' AND slug = ?", e.tenant, mirrorSlug).Scan(t.Context(), &id); err != nil {
		t.Fatalf("find the mirror registry: %v", err)
	}
	return id
}

// Removal, restore and purge are audited with who did what, and a refused
// call is not.
func TestAdmin_AuditsEveryChange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		rec := &recorder{}
		e.handler.Governance = rec
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "1.0.0")})
		mustPublish(t, router, publishSpec{meta: meta("my-crate", "2.0.0")})

		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("My_Crate", "1.0.0"), tokenAdmin)
		if ev := rec.last(t); ev.Kind != hosted.EventDelete || ev.Name != "my-crate" || ev.Version != "1.0.0" ||
			ev.Outcome != hosted.OutcomeSuccess || !strings.Contains(ev.Detail, "via=admin") || ev.Actor == "" {
			t.Fatalf("remove event = %+v", ev)
		}
		before := rec.count()
		e.mustAdmin(t, http.StatusForbidden, http.MethodDelete, e.crateURL("my-crate", "2.0.0"), "kurra_test")
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.crateURL("my-crate", "9.9.9"), tokenAdmin)
		if rec.count() != before {
			t.Fatalf("refused calls reported %d events", rec.count()-before)
		}

		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("my-crate", "1.0.0", "restore"), tokenAdmin)
		if ev := rec.last(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedRestore || ev.Version != "1.0.0" || ev.Outcome != hosted.OutcomeSuccess {
			t.Fatalf("restore event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("my-crate"), tokenAdmin)
		if ev := rec.last(t); ev.Kind != hosted.EventDelete || !strings.Contains(ev.Detail, "scope=package") || !strings.Contains(ev.Detail, "1.0.0") {
			t.Fatalf("remove crate event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("my-crate", "1.0.0", "purge"), tokenAdmin)
		if ev := rec.last(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedPurge || ev.Version != "1.0.0" {
			t.Fatalf("purge event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("my-crate", "purge"), tokenAdmin)
		if ev := rec.last(t); ev.Action != audit.ActionHostedPurge || !strings.Contains(ev.Detail, "scope=package") {
			t.Fatalf("purge crate event = %+v", ev)
		}
	})
}

// Removals racing publishes of the same crate: whatever the interleaving, a
// version is either served and listed live, or gone from the download and
// listed yanked, and a removed version is never published again.
func TestAdmin_RemovalRacingPublish(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("race-crate", "1.0.0"), crate: []byte("one")})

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
		run(func() { e.adminDo(http.MethodDelete, e.crateURL("race-crate", "1.0.0"), tokenAdmin) })
		run(func() { e.adminDo(http.MethodDelete, e.crateURL("race-crate"), tokenAdmin) })
		for _, v := range []string{"1.0.0", "1.0.0+b", "2.0.0", "3.0.0"} {
			run(func() { publish(t, router, publishSpec{meta: meta("race-crate", v), crate: []byte("bytes " + v)}) })
		}
		close(start)
		wg.Wait()

		flags := yankedByVersion(t, get(router, indexPath("race-crate"), "kurra_test"))
		for version, yanked := range flags {
			status := get(router, downloadPath("race-crate", version), "kurra_test").Code
			if yanked && status != http.StatusNotFound || !yanked && status != http.StatusOK {
				t.Fatalf("version %s: yanked = %v but the download answers %d", version, yanked, status)
			}
			if yanked {
				requireStatus(t, publish(t, router, publishSpec{meta: meta("race-crate", version)}), http.StatusConflict)
			}
		}
		if !flags["1.0.0"] {
			t.Fatalf("1.0.0 was removed by two calls but is live: %v", flags)
		}
	})
}

// The ever-hosted release guard asks the handler whether every version of a
// name is purged, across the tenant's registries and name spellings.
func TestAdmin_AllVersionsPurged(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		ctx := t.Context()
		purged := func(name string) bool {
			ok, err := e.handler.AllVersionsPurged(ctx, e.tenant, "cargo", name)
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}
		if ok, _ := e.handler.AllVersionsPurged(ctx, e.tenant, "npm", "my-crate"); ok {
			t.Fatal("another ecosystem's name reported purged")
		}
		mustPublish(t, router, publishSpec{meta: meta("My_Crate", "1.0.0")})
		if purged("my-crate") {
			t.Fatal("a published name reported purged")
		}
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.crateURL("my-crate"), tokenAdmin)
		if purged("MY_CRATE") {
			t.Fatal("a removed name reported purged")
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.crateURL("my-crate", "purge"), tokenAdmin)
		if !purged("my-crate") {
			t.Fatal("a fully purged name was not reported purged")
		}
	})
}
