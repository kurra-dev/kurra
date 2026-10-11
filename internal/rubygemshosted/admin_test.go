package rubygemshosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
)

// govRecorder is a hosted.Governance that keeps the events it is given.
type govRecorder struct {
	mu     sync.Mutex
	events []hosted.Event
}

func (r *govRecorder) Decide(context.Context, hosted.Request) (hosted.Decision, error) {
	return hosted.Decision{Allowed: true}, nil
}

func (r *govRecorder) Report(_ context.Context, ev hosted.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
	return nil
}

func (r *govRecorder) last(t *testing.T) hosted.Event {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.events) == 0 {
		t.Fatal("no event was reported")
	}
	return r.events[len(r.events)-1]
}

func (r *govRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

// gemURL is the admin route of a gem of the hosted registry.
func (e *env) gemURL(name string, parts ...string) string {
	path := "/api/v1/tenants/" + e.tenant + "/registries/" + e.hosted + "/rubygems-gems/" + name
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

func gemFile(name, version string) string {
	return hostedURL + "/gems/" + name + "-" + version + ".gem"
}

// mustPushGem pushes a gem built from o to the main hosted registry.
func mustPushGem(t *testing.T, router http.Handler, o gemOpts) {
	t.Helper()
	mustPush(t, router, buildGem(t, o))
}

func yankForm(name, version string) url.Values {
	return url.Values{"gem_name": {name}, "version": {version}}
}

// Removing a version takes it out of every route at once: the .gem answers
// 404, the info document drops the line, versions marks it "-", yank refuses
// it, and it never reaches the public mirror, even for a name the mirror has.
// The version cannot be pushed again in any spelling, the other versions and
// platforms are untouched, and the content stays.
func TestAdmin_RemoveVersionIsGoneEverywhere(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		// "rake" is a name the fake public mirror serves.
		mustPushGem(t, router, gemOpts{name: "rake", version: "1.0", payload: "one"})
		mustPushGem(t, router, gemOpts{name: "rake", version: "1.0", platform: "java", payload: "one-java"})
		mustPushGem(t, router, gemOpts{name: "rake", version: "2.0.0", payload: "two"})
		blobs := e.blobs.Len()
		etag := get(router, hostedURL+"/info/rake").Header().Get("ETag")

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("RAKE", "1.0.0"), tokenAdmin))
		if res.Name != "rake" || res.State != "removed" || len(res.Versions) != 1 || res.Versions[0] != "1.0" {
			t.Fatalf("remove result = %+v", res)
		}

		for _, method := range []string{http.MethodGet, http.MethodHead} {
			requireStatus(t, request(router, method, gemFile("rake", "1.0"), "kurra_test", nil, nil), http.StatusNotFound)
		}
		if rec := get(router, gemFile("rake", "2.0.0")); rec.Code != http.StatusOK {
			t.Fatalf("the other version: status = %d", rec.Code)
		}
		if rec := get(router, gemFile("rake", "1.0-java")); rec.Code != http.StatusOK {
			t.Fatalf("the java platform: status = %d", rec.Code)
		}

		info := get(router, hostedURL+"/info/rake")
		requireStatus(t, info, http.StatusOK)
		if info.Header().Get("ETag") == etag {
			t.Fatal("the info ETag did not change with the removal")
		}
		if body := info.Body.String(); strings.Contains(body, "\n1.0 ") || !strings.Contains(body, "\n1.0-java ") || !strings.Contains(body, "\n2.0.0 ") {
			t.Fatalf("info = %q, want the removed version dropped and the rest kept", body)
		}
		if body := get(router, hostedURL+"/versions").Body.String(); !strings.Contains(body, "rake -1.0,1.0-java,2.0.0 ") {
			t.Fatalf("versions = %q, want the removed version marked with a dash", body)
		}

		rec := request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, yankForm("rake", "1.0"))
		requireStatus(t, rec, http.StatusUnprocessableEntity)

		for _, name := range []string{"rake", "RAKE"} {
			for _, version := range []string{"1.0", "1.0.0", "1.0.0.0"} {
				rec := push(router, hostedURL, buildGem(t, gemOpts{name: name, version: version, payload: "evil"}))
				requireStatus(t, rec, http.StatusConflict)
			}
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("the public mirror got %d requests, want 0", e.upstreamHits.Load())
		}
		if e.blobs.Len() != blobs {
			t.Fatalf("objects = %d, want %d: removal keeps the content and a refused push writes none", e.blobs.Len(), blobs)
		}

		// A version removed once is not removed again; unknown names,
		// versions and platforms are 404.
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.gemURL("rake", "1.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.gemURL("rake", "9.9.9"), tokenAdmin)
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.gemURL("nothing", "1.0.0"), tokenAdmin)
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.gemURL("rake", "2.0.0")+"?platform=x86_64-linux", tokenAdmin)
	})
}

// A platform-specific gem is removed on its own: the pure-ruby gem of the same
// version stays served, and only the removed platform is refused for a push.
func TestAdmin_PlatformsAreRemovedSeparately(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPushGem(t, router, gemOpts{name: "native", payload: "ruby"})
		mustPushGem(t, router, gemOpts{name: "native", platform: "x86_64-linux", payload: "linux"})

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("native", "1.0.0")+"?platform=x86_64-linux", tokenAdmin))
		if len(res.Versions) != 1 || res.Versions[0] != "1.0.0-x86_64-linux" {
			t.Fatalf("remove result = %+v", res)
		}
		requireStatus(t, get(router, gemFile("native", "1.0.0-x86_64-linux")), http.StatusNotFound)
		requireStatus(t, get(router, gemFile("native", "1.0.0")), http.StatusOK)
		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{name: "native", platform: "x86_64-linux", payload: "again"})), http.StatusConflict)
		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{name: "native", platform: "x86_64-darwin", payload: "mac"})), http.StatusOK)

		// Restoring and purging name the platform too.
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, e.gemURL("native", "1.0.0", "restore"), tokenAdmin) // the ruby one is not removed
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("native", "1.0.0", "restore")+"?platform=x86_64-linux", tokenAdmin)
		requireStatus(t, get(router, gemFile("native", "1.0.0-x86_64-linux")), http.StatusOK)
	})
}

// Removing a whole gem removes every published version on every platform; the
// name stays the registry's and a new version pushes.
func TestAdmin_RemoveGem(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPushGem(t, router, gemOpts{name: "my-gem", version: "1.0.0"})
		mustPushGem(t, router, gemOpts{name: "my-gem", version: "2.0.0"})
		mustPushGem(t, router, gemOpts{name: "my-gem", version: "2.0.0", platform: "java"})
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("my-gem", "1.0.0"), tokenAdmin)

		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("My-Gem"), tokenAdmin))
		if res.State != "removed" || len(res.Versions) != 2 || res.Versions[0] != "2.0.0" || res.Versions[1] != "2.0.0-java" {
			t.Fatalf("remove result = %+v, want only the versions still published", res)
		}
		for _, f := range []string{"1.0.0", "2.0.0", "2.0.0-java"} {
			requireStatus(t, get(router, gemFile("my-gem", f)), http.StatusNotFound)
		}
		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{name: "my-gem", version: "1.0.0"})), http.StatusConflict)
		if body := get(router, hostedURL+"/info/my-gem").Body.String(); body != "---\n" {
			t.Fatalf("info = %q, want an empty document for a gem with no live version", body)
		}
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.gemURL("my-gem"), tokenAdmin)
		mustPushGem(t, router, gemOpts{name: "my-gem", version: "3.0.0", payload: "three"})
		requireStatus(t, get(router, gemFile("my-gem", "3.0.0")), http.StatusOK)
	})
}

// Restore brings a version back inside the retention window, whether gem yank
// or an administrator removed it, clears the tombstone and moves the info
// ETag; outside the window, after a purge, or for a version never removed it
// is a 409; and it needs registries:admin.
func TestAdmin_Restore(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPushGem(t, router, gemOpts{name: "my-gem", payload: "one"})
		restore := e.gemURL("my-gem", "1.0.0", "restore")

		e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin) // not removed
		// gem yank is a removal, and an administrator can undo it.
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, yankForm("my-gem", "1.0.0")), http.StatusOK)
		removedETag := get(router, hostedURL+"/info/my-gem").Header().Get("ETag")

		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, restore, "kurra_test") // rubygems:publish is not registries:admin
		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, restore, tokenReader)
		e.mustAdmin(t, http.StatusNotFound, http.MethodPost, e.gemURL("my-gem", "9.9.9", "restore"), tokenAdmin)
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodPost, restore, tokenAdmin))
		if res.Name != "my-gem" || res.State != "ready" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("restore result = %+v", res)
		}
		if rec := get(router, gemFile("my-gem", "1.0.0")); rec.Code != http.StatusOK {
			t.Fatalf("restored download: status = %d", rec.Code)
		}
		info := get(router, hostedURL+"/info/my-gem")
		if info.Header().Get("ETag") == removedETag || !strings.Contains(info.Body.String(), "1.0.0 ") {
			t.Fatalf("info after the restore = %q (ETag %s, removed %s)", info.Body.String(), info.Header().Get("ETag"), removedETag)
		}
		if body := get(router, hostedURL+"/versions").Body.String(); strings.Contains(body, "-1.0.0") {
			t.Fatalf("versions still marks the restored version: %q", body)
		}
		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{name: "my-gem", payload: "again"})), http.StatusConflict) // exists again
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin)                                              // ready again

		// Past the retention period (30 days).
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("my-gem", "1.0.0"), tokenAdmin)
		e.ageRemovals("my-gem", 31*24*time.Hour)
		rec := e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin)
		if !strings.Contains(rec.Body.String(), "retention") {
			t.Fatalf("restore after retention: body = %s", rec.Body.String())
		}
		requireStatus(t, get(router, gemFile("my-gem", "1.0.0")), http.StatusNotFound)

		// After a purge.
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("my-gem", "1.0.0", "purge"), tokenAdmin)
		rec = e.mustAdmin(t, http.StatusConflict, http.MethodPost, restore, tokenAdmin)
		if !strings.Contains(rec.Body.String(), "purged") {
			t.Fatalf("restore after purge: body = %s", rec.Body.String())
		}
	})
}

// Purge deletes the content no other version references, keeps the permanent
// tombstone and the dash in versions, is repeatable and needs
// registries:hard_delete.
func TestAdmin_PurgeDeletesContentAndKeepsTheTombstone(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPushGem(t, router, gemOpts{name: "other-gem", payload: "other"})
		mustPushGem(t, router, gemOpts{name: "my-gem", payload: "mine"})
		base := e.blobs.Len()
		if base != 2 {
			t.Fatalf("objects = %d, want 2", base)
		}

		purge := e.gemURL("my-gem", "1.0.0", "purge")
		e.mustAdmin(t, http.StatusConflict, http.MethodPost, purge, tokenAdmin) // not removed
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("my-gem", "1.0.0"), tokenAdmin)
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
		e.mustAdmin(t, http.StatusNotFound, http.MethodPost, e.gemURL("my-gem", "9.9.9", "purge"), tokenAdmin)

		requireStatus(t, get(router, gemFile("my-gem", "1.0.0")), http.StatusNotFound)
		if body := get(router, hostedURL+"/versions").Body.String(); !strings.Contains(body, "my-gem -1.0.0 ") {
			t.Fatalf("versions after the purge = %q, want the version kept and marked", body)
		}
		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{name: "my-gem", payload: "mine"})), http.StatusConflict)
		if e.blobs.Len() != base-1 {
			t.Fatalf("a refused republish wrote an object: %d", e.blobs.Len())
		}
	})
}

// Purging a gem with a published version is a 409 and changes nothing;
// purging after removing every version deletes every object.
func TestAdmin_PurgeGemNeedsEveryVersionRemoved(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPushGem(t, router, gemOpts{name: "my-gem", version: "1.0.0", payload: "one"})
		mustPushGem(t, router, gemOpts{name: "my-gem", version: "2.0.0", payload: "two"})
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("my-gem", "1.0.0"), tokenAdmin)

		e.mustAdmin(t, http.StatusConflict, http.MethodPost, e.gemURL("my-gem", "purge"), tokenAdmin)
		if e.blobs.Len() != 2 {
			t.Fatalf("a refused purge deleted objects: %d", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("my-gem"), tokenAdmin)
		e.mustAdmin(t, http.StatusForbidden, http.MethodPost, e.gemURL("my-gem", "purge"), "kurra_test")
		res := decodeResult(t, e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("my-gem", "purge"), tokenAdmin))
		if res.State != "purged" || len(res.Versions) != 2 {
			t.Fatalf("purge result = %+v", res)
		}
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want 0", e.blobs.Len())
		}
		e.mustAdmin(t, http.StatusNotFound, http.MethodPost, e.gemURL("nothing", "purge"), tokenAdmin)
	})
}

// A lapsed license refuses pushing but never removal, restore, purge or the
// reads, and yank still works on what is published.
func TestAdmin_NotGatedByTheLicense(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPushGem(t, router, gemOpts{name: "my-gem", version: "1.0.0", payload: "one"})
		mustPushGem(t, router, gemOpts{name: "my-gem", version: "2.0.0", payload: "two"})
		mustPushGem(t, router, gemOpts{name: "my-gem", version: "3.0.0", payload: "three"})
		e.ent.licensed.Store(false)

		requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{name: "my-gem", version: "4.0.0"})), http.StatusForbidden)
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("my-gem", "1.0.0"), tokenAdmin)
		requireStatus(t, get(router, hostedURL+"/info/my-gem"), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("my-gem", "1.0.0", "restore"), tokenAdmin)
		requireStatus(t, get(router, gemFile("my-gem", "1.0.0")), http.StatusOK)
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/api/v1/gems/yank", tokenAdmin, nil, yankForm("my-gem", "3.0.0")), http.StatusOK)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("my-gem", "3.0.0", "restore"), tokenAdmin)
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("my-gem"), tokenAdmin)
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("my-gem", "purge"), tokenAdmin)
		requireStatus(t, get(router, gemFile("my-gem", "2.0.0")), http.StatusNotFound)
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d, want 0 after the purge", e.blobs.Len())
		}
	})
}

// The admin routes act only on a hosted RubyGems registry of the caller's own
// tenant: another tenant's administrator, a mirror and an unknown registry are
// refused, and an administrator of this tenant cannot reach another tenant's
// path.
func TestAdmin_RegistryAndTenantScope(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPushGem(t, router, gemOpts{name: "my-gem"})

		other := "/api/v1/tenants/other-tenant/registries/" + e.hosted + "/rubygems-gems/my-gem/1.0.0"
		e.mustAdmin(t, http.StatusForbidden, http.MethodDelete, other, tokenAdmin)
		e.mustAdmin(t, http.StatusForbidden, http.MethodDelete, e.gemURL("my-gem", "1.0.0"), "kurra_test")
		e.mustAdmin(t, http.StatusForbidden, http.MethodDelete, e.gemURL("my-gem", "1.0.0"), tokenReader)
		e.mustAdmin(t, http.StatusUnauthorized, http.MethodDelete, e.gemURL("my-gem", "1.0.0"), "not-a-token")

		mirror := "/api/v1/tenants/" + e.tenant + "/registries/" + mirrorIDOf(t, e) + "/rubygems-gems/my-gem/1.0.0"
		e.mustAdmin(t, http.StatusConflict, http.MethodDelete, mirror, tokenAdmin)
		unknown := "/api/v1/tenants/" + e.tenant + "/registries/00000000-0000-4000-8000-000000000000/rubygems-gems/my-gem/1.0.0"
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, unknown, tokenAdmin)

		// Another registry of the same tenant holds a gem of its own.
		second := "/api/v1/tenants/" + e.tenant + "/registries/" + e.second + "/rubygems-gems/my-gem/1.0.0"
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, second, tokenAdmin)

		requireStatus(t, get(router, gemFile("my-gem", "1.0.0")), http.StatusOK)
	})
}

// mirrorIDOf is the id of the tenant's RubyGems mirror registry.
func mirrorIDOf(t *testing.T, e *env) string {
	t.Helper()
	if e.fake != nil {
		return mirrorID
	}
	var id string
	if err := e.database.NewRaw("SELECT id FROM registries WHERE tenant_id = ? AND ecosystem = 'rubygems' AND kind = 'mirror' AND slug = ?", e.tenant, mirrorSlug).Scan(t.Context(), &id); err != nil {
		t.Fatalf("find the mirror registry: %v", err)
	}
	return id
}

// Removal, restore and purge are audited with who did what, and a refused
// call is not.
func TestAdmin_AuditsEveryChange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		rec := &govRecorder{}
		e.handler.Governance = rec
		router := e.router()
		mustPushGem(t, router, gemOpts{name: "my-gem", version: "1.0.0"})
		mustPushGem(t, router, gemOpts{name: "my-gem", version: "2.0.0", payload: "two"})

		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("My-Gem", "1.0.0"), tokenAdmin)
		if ev := rec.last(t); ev.Kind != hosted.EventDelete || ev.Name != "my-gem" || ev.Version != "1.0.0" ||
			ev.Outcome != hosted.OutcomeSuccess || !strings.Contains(ev.Detail, "via=admin") || ev.Actor == "" {
			t.Fatalf("remove event = %+v", ev)
		}
		before := rec.count()
		e.mustAdmin(t, http.StatusForbidden, http.MethodDelete, e.gemURL("my-gem", "2.0.0"), "kurra_test")
		e.mustAdmin(t, http.StatusNotFound, http.MethodDelete, e.gemURL("my-gem", "9.9.9"), tokenAdmin)
		if rec.count() != before {
			t.Fatalf("refused calls reported %d events", rec.count()-before)
		}

		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("my-gem", "1.0.0", "restore"), tokenAdmin)
		if ev := rec.last(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedRestore || ev.Version != "1.0.0" || ev.Outcome != hosted.OutcomeSuccess {
			t.Fatalf("restore event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("my-gem"), tokenAdmin)
		if ev := rec.last(t); ev.Kind != hosted.EventDelete || !strings.Contains(ev.Detail, "scope=package") || !strings.Contains(ev.Detail, "1.0.0") {
			t.Fatalf("remove gem event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("my-gem", "1.0.0", "purge"), tokenAdmin)
		if ev := rec.last(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedPurge || ev.Version != "1.0.0" {
			t.Fatalf("purge event = %+v", ev)
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("my-gem", "purge"), tokenAdmin)
		if ev := rec.last(t); ev.Action != audit.ActionHostedPurge || !strings.Contains(ev.Detail, "scope=package") {
			t.Fatalf("purge gem event = %+v", ev)
		}
	})
}

// Removals racing pushes of the same gem: whatever the interleaving, a
// version is either served and listed live, or gone from the download and
// marked in versions, and a removed version is never pushed again.
func TestAdmin_RemovalRacingPush(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPushGem(t, router, gemOpts{name: "race-gem", payload: "one"})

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
		run(func() { e.adminDo(http.MethodDelete, e.gemURL("race-gem", "1.0.0"), tokenAdmin) })
		run(func() { e.adminDo(http.MethodDelete, e.gemURL("race-gem"), tokenAdmin) })
		for _, v := range []string{"1.0.0", "1.0", "2.0.0", "3.0.0"} {
			run(func() {
				push(router, hostedURL, buildGem(t, gemOpts{name: "race-gem", version: v, payload: "bytes " + v}))
			})
		}
		close(start)
		wg.Wait()

		versions := get(router, hostedURL+"/versions").Body.String()
		for _, version := range []string{"1.0.0", "2.0.0", "3.0.0"} {
			status := get(router, gemFile("race-gem", version)).Code
			marked := strings.Contains(versions, "-"+version)
			if marked && status != http.StatusNotFound || !marked && status != http.StatusOK && status != http.StatusNotFound {
				t.Fatalf("version %s: marked = %v but the download answers %d", version, marked, status)
			}
			if marked {
				requireStatus(t, push(router, hostedURL, buildGem(t, gemOpts{name: "race-gem", version: version})), http.StatusConflict)
			}
		}
		if !strings.Contains(versions, "-1.0.0") {
			t.Fatalf("1.0.0 was removed by two calls but is live: %q", versions)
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
			ok, err := e.handler.AllVersionsPurged(ctx, e.tenant, "rubygems", name)
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}
		if ok, _ := e.handler.AllVersionsPurged(ctx, e.tenant, "npm", "my-gem"); ok {
			t.Fatal("another ecosystem's name reported purged")
		}
		mustPushGem(t, router, gemOpts{name: "My-Gem"})
		if purged("my-gem") {
			t.Fatal("a pushed name reported purged")
		}
		e.mustAdmin(t, http.StatusOK, http.MethodDelete, e.gemURL("my-gem"), tokenAdmin)
		if purged("MY-GEM") {
			t.Fatal("a removed name reported purged")
		}
		e.mustAdmin(t, http.StatusOK, http.MethodPost, e.gemURL("my-gem", "purge"), tokenAdmin)
		if !purged("my-gem") {
			t.Fatal("a fully purged name was not reported purged")
		}
	})
}
