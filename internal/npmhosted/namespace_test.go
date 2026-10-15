package npmhosted_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

func mustReserve(t *testing.T, env *npmEnv, router http.Handler, regID, pattern string) {
	t.Helper()
	if rec := env.reserveOn(router, regID, pattern, nil); rec.Code != http.StatusCreated {
		t.Fatalf("reserve %q: status = %d, body = %s", pattern, rec.Code, rec.Body.String())
	}
}

func mustPublish(t *testing.T, router http.Handler, slug, name, version string) {
	t.Helper()
	if rec := publishTo(router, slug, name, version, "kurra_test"); rec.Code != http.StatusCreated {
		t.Fatalf("publish %s@%s to %s: status = %d, body = %s", name, version, slug, rec.Code, rec.Body.String())
	}
}

func hasPackage(t *testing.T, env *npmEnv, regID, name string) bool {
	t.Helper()
	store, tenantID, _ := env.store()
	_, err := store.GetPackage(t.Context(), tenantID, regID, name)
	return err == nil
}

func everHostedHas(t *testing.T, env *npmEnv, name string) bool {
	t.Helper()
	ok, err := env.everHosted.Has(t.Context(), env.tenant(), registries.NPM, name)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// With strict mode on (the default of a hosted registry) a publish whose name
// no reservation of the registry covers is refused with 403 and the JSON
// error npm prints; scope, exact and glob reservations each admit what they
// cover; with strict mode off everything is admitted.
func TestStrictMode_PublishNeedsACoveringReservation(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		regID := env.hostedRegID()
		env.setStrict(t, regID, true)

		rec := publishTo(router, hostedSlug, "left-pad", "1.0.0", "kurra_test")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("unreserved name: status = %d, body = %s", rec.Code, rec.Body.String())
		}
		msg := errorBody(t, rec)
		for _, want := range []string{`"left-pad"`, "no reservation", "strict mode", string(rbac.PermissionRegistriesAdmin)} {
			if !strings.Contains(msg, want) {
				t.Errorf("error %q does not mention %q", msg, want)
			}
		}
		if errorCode(t, rec) != api.CodeForbidden {
			t.Errorf("code = %q, want forbidden", errorCode(t, rec))
		}
		if hasPackage(t, env, regID, "left-pad") || everHostedHas(t, env, "left-pad") {
			t.Fatal("a refused publish left a package or an ever-hosted record")
		}
		refused := env.auditEvents(audit.ActionHostedRefused)
		if len(refused) == 0 || !strings.Contains(refused[len(refused)-1].Detail, "strict mode") && !strings.Contains(refused[len(refused)-1].Detail, "no reservation") {
			t.Fatalf("the refusal was not audited: %+v", refused)
		}

		// A scope covers every name under it and nothing else.
		mustReserve(t, env, router, regID, "@acme")
		mustPublish(t, router, hostedSlug, "@acme/widget", "1.0.0")
		if rec := publishTo(router, hostedSlug, "@other/widget", "1.0.0", "kurra_test"); rec.Code != http.StatusForbidden {
			t.Fatalf("name under another scope: status = %d", rec.Code)
		}

		// An unscoped glob admits what it matches.
		mustReserve(t, env, router, regID, "acme-*")
		mustPublish(t, router, hostedSlug, "acme-tools", "1.0.0")
		for _, name := range []string{"acme", "acmetools", "tools-acme"} {
			if rec := publishTo(router, hostedSlug, name, "1.0.0", "kurra_test"); rec.Code != http.StatusForbidden {
				t.Fatalf("%q is not covered by acme-*: status = %d", name, rec.Code)
			}
		}

		// An exact unscoped name.
		mustReserve(t, env, router, regID, "left-pad")
		mustPublish(t, router, hostedSlug, "left-pad", "1.0.0")

		// A reservation of another registry admits nothing here.
		other := env.newHosted(t, uniqueSlug("strict"))
		env.setStrict(t, other.ID, true)
		if rec := publishTo(router, other.Slug, "@acme/gadget", "1.0.0", "kurra_test"); rec.Code != http.StatusForbidden {
			t.Fatalf("another registry's reservation admitted a publish: status = %d", rec.Code)
		}

		// Strict mode off: unreserved names publish.
		env.setStrict(t, regID, false)
		mustPublish(t, router, hostedSlug, "free-for-all", "1.0.0")
	})
}

// The names a publish records are the mirrors' deny list: after publishing
// foo, the tenant's npm mirror answers 403 for its packument, its tarball
// (also when cached before), its version document, and leaves it out of audit
// requests sent upstream.
func TestEverHosted_PublishFeedsTheMirrorDenyList(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		env.upstream.setPublic("foo")
		get := func(path string) *httptest.ResponseRecorder {
			return doNpmRequest(router, http.MethodGet, path, "kurra_test", nil)
		}

		// Before: the mirror serves the public foo, and caches it.
		if rec := get("/npm/" + mirrorSlug + "/foo"); rec.Code != http.StatusOK {
			t.Fatalf("mirror packument before publish: %d %s", rec.Code, rec.Body.String())
		}
		if rec := get("/npm/" + mirrorSlug + "/foo/-/foo-1.0.0.tgz"); rec.Code != http.StatusOK || rec.Body.String() != "public-tarball-bytes" {
			t.Fatalf("mirror tarball before publish: %d %s", rec.Code, rec.Body.String())
		}

		// The name is public, so publishing it needs the administrator's
		// override.
		if rec := publishTo(router, hostedSlug, "foo", "1.0.0", "kurra_test"); rec.Code != http.StatusConflict {
			t.Fatalf("publishing a public name: %d %s", rec.Code, rec.Body.String())
		}
		if rec := env.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "npm", "name": "foo"}); rec.Code != http.StatusOK {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		mustPublish(t, router, hostedSlug, "foo", "1.0.0")
		mustPublish(t, router, hostedSlug, "@acme/pad", "1.0.0")

		if !everHostedHas(t, env, "foo") || !everHostedHas(t, env, "@acme/pad") {
			t.Fatal("the published names are not in the ever-hosted record")
		}
		if everHostedHas(t, env, "bar") {
			t.Fatal("a name that was not published is in the record")
		}

		for _, path := range []string{
			"/npm/" + mirrorSlug + "/foo",
			"/npm/" + mirrorSlug + "/foo/1.0.0",
			"/npm/" + mirrorSlug + "/foo/-/foo-1.0.0.tgz",
			"/npm/" + mirrorSlug + "/@acme/pad",
		} {
			rec := get(path)
			if rec.Code != http.StatusForbidden {
				t.Errorf("GET %s: status = %d, want 403 (cached content must not be served either)", path, rec.Code)
				continue
			}
			if msg := errorBody(t, rec); !strings.Contains(msg, "reserved") {
				t.Errorf("GET %s: error %q does not say why", path, msg)
			}
		}
		if rec := get("/npm/" + mirrorSlug + "/bar"); rec.Code != http.StatusNotFound {
			t.Errorf("an unrelated name is relayed from the upstream: %d", rec.Code)
		}

		// npm audit sends every name in the tree: the published one never
		// leaves kurra.
		rec := doNpmRequest(router, http.MethodPost, "/npm/"+mirrorSlug+"/-/npm/v1/security/advisories/bulk", "kurra_test",
			[]byte(`{"foo":["1.0.0"],"bar":["1.0.0"]}`))
		if rec.Code != http.StatusOK {
			t.Fatalf("audit through the mirror: %d %s", rec.Code, rec.Body.String())
		}
		posts := env.upstream.auditBodies()
		if len(posts) == 0 || strings.Contains(posts[len(posts)-1], "foo") || !strings.Contains(posts[len(posts)-1], "bar") {
			t.Fatalf("audit body sent upstream = %v, want bar without foo", posts)
		}
	})
}

// A publish that fails leaves no recorded name: the record is written only
// once the version is ready.
func TestEverHosted_FailedPublishRecordsNothing(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		regID := env.hostedRegID()

		// A dist-tag naming a version that is not published fails the
		// publish after the claim is taken.
		body := []byte(`{"name":"fresh","dist-tags":{"latest":"9.9.9"},"versions":{"1.0.0":{"name":"fresh","version":"1.0.0"}},` +
			`"_attachments":{"fresh-1.0.0.tgz":{"content_type":"application/octet-stream","data":"AAAA"}}}`)
		if rec := doNpmRequest(router, http.MethodPut, "/npm/"+hostedSlug+"/fresh", "kurra_test", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("publish with a bad dist-tag: %d %s", rec.Code, rec.Body.String())
		}
		// A mismatching integrity is refused before the claim.
		bad := []byte(`{"name":"fresh2","dist-tags":{"latest":"1.0.0"},"versions":{"1.0.0":{"name":"fresh2","version":"1.0.0","dist":{"integrity":"sha512-AAAA"}}},` +
			`"_attachments":{"fresh2-1.0.0.tgz":{"content_type":"application/octet-stream","data":"AAAA"}}}`)
		if rec := doNpmRequest(router, http.MethodPut, "/npm/"+hostedSlug+"/fresh2", "kurra_test", bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("publish with a bad integrity: %d %s", rec.Code, rec.Body.String())
		}
		for _, name := range []string{"fresh", "fresh2"} {
			if everHostedHas(t, env, name) || hasPackage(t, env, regID, name) {
				t.Fatalf("a failed publish of %s left a record or a package", name)
			}
		}

		// A later successful publish records it.
		mustPublish(t, router, hostedSlug, "fresh", "1.0.0")
		if !everHostedHas(t, env, "fresh") {
			t.Fatal("the successful publish did not record the name")
		}
		// A duplicate is a 409 and changes nothing.
		if rec := publishTo(router, hostedSlug, "fresh", "1.0.0", "kurra_test"); rec.Code != http.StatusConflict {
			t.Fatalf("duplicate: %d", rec.Code)
		}
	})
}

// Recording is retried; if it keeps failing the publish stands, the failure
// is audited, and the next publish of the name records it.
func TestEverHosted_RecordingIsRetriedAndRepeatedByLaterPublishes(t *testing.T) {
	defer npmhosted.SetEverHostedRetry(3, time.Millisecond)()
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	eh := env.everHosted.(*fakeEverHosted)

	eh.fail = 2
	mustPublish(t, router, hostedSlug, "flaky", "1.0.0")
	if !everHostedHas(t, env, "flaky") || eh.calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want recorded after 3", everHostedHas(t, env, "flaky"), eh.calls)
	}

	eh.fail, eh.calls = 10, 0
	mustPublish(t, router, hostedSlug, "flaky-two", "1.0.0")
	if everHostedHas(t, env, "flaky-two") || eh.calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want 3 failed attempts", everHostedHas(t, env, "flaky-two"), eh.calls)
	}
	if rec := doNpmRequest(router, http.MethodGet, "/npm/"+hostedSlug+"/flaky-two/-/flaky-two-1.0.0.tgz", "kurra_test", nil); rec.Code != http.StatusOK {
		t.Fatal("the publish must stand when recording fails")
	}
	failed := env.auditEvents(audit.ActionEverHostedRecordFailed)
	if len(failed) != 1 || !strings.Contains(failed[0].Detail, "flaky-two") {
		t.Fatalf("the failed recording was not audited: %+v", failed)
	}

	// The record heals with the next publish of the name.
	eh.fail = 0
	mustPublish(t, router, hostedSlug, "flaky-two", "1.1.0")
	if !everHostedHas(t, env, "flaky-two") {
		t.Fatal("the next publish did not record the name")
	}
}

// Concurrent first publishes of one name record it once.
func TestEverHosted_ConcurrentFirstPublishesRecordOnce(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		const n = 8
		codes := make([]int, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i] = publishTo(router, hostedSlug, "racer", fmt.Sprintf("1.0.%d", i), "kurra_test").Code
			}()
		}
		close(start)
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusCreated {
				t.Fatalf("publisher %d: status = %d", i, code)
			}
		}
		page, err := env.everHosted.List(t.Context(), env.tenant(), reservations.EverHostedFilter{Ecosystem: registries.NPM})
		if err != nil || len(page.Records) != 1 || page.Records[0].Name != "racer" || page.Records[0].FirstRegistryID != env.hostedRegID() {
			t.Fatalf("ever-hosted records = %+v, %v; want exactly racer", page.Records, err)
		}
		if fake, ok := env.everHosted.(*fakeEverHosted); ok && fake.created != 1 {
			t.Fatalf("the fake created the record %d times", fake.created)
		}
	})
}

// The same name in two hosted registries of one tenant: the ever-hosted record
// does not block the second registry, and the name is recorded once, against
// the registry that published it first. A reservation that would cover a
// name another hosted registry holds is refused until that name is purged.
func TestCrossRegistry_SameNameAndReservations(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		regA := env.hostedRegID()
		b := env.newHosted(t, uniqueSlug("second"))

		mustPublish(t, router, hostedSlug, "shared", "1.0.0")
		mustPublish(t, router, b.Slug, "shared", "2.0.0")
		mustPublish(t, router, b.Slug, "@acme/gadget", "1.0.0")
		page, _ := env.everHosted.List(t.Context(), env.tenant(), reservations.EverHostedFilter{})
		recorded := map[string]string{}
		for _, r := range page.Records {
			recorded[r.Name] = r.FirstRegistryID
		}
		if len(recorded) != 2 || recorded["shared"] != regA || recorded["@acme/gadget"] != b.ID {
			t.Fatalf("ever-hosted record = %v, want shared (first registry A) and @acme/gadget (B)", recorded)
		}

		// Registry A cannot reserve what B holds: an exact name, or a
		// scope with a package of B under it.
		for _, pattern := range []string{"@acme/gadget", "@acme"} {
			rec := env.reserveOn(router, regA, pattern, nil)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "@acme/gadget") || !strings.Contains(rec.Body.String(), b.ID) {
				t.Fatalf("reserve %q on A: status = %d, body = %s", pattern, rec.Code, rec.Body.String())
			}
		}
		// "shared" is held by B too, so A cannot reserve it either; a name
		// only A holds can be reserved on A.
		if rec := env.reserveOn(router, regA, "shared", nil); rec.Code != http.StatusConflict {
			t.Fatalf("reserve shared on A: %d", rec.Code)
		}
		mustPublish(t, router, hostedSlug, "only-a", "1.0.0")
		mustReserve(t, env, router, regA, "only-a")

		// Once B's package is removed and purged, it no longer holds its name.
		mustAdmin(t, env.adminAt(router, tokenAdmin, env.tenant(), b.ID, "remove", map[string]string{"name": "@acme/gadget"}), "removed")
		if rec := env.reserveOn(router, regA, "@acme", nil); rec.Code != http.StatusConflict {
			t.Fatalf("a removed but retained package still holds its name: %d", rec.Code)
		}
		mustAdmin(t, env.adminAt(router, tokenAdmin, env.tenant(), b.ID, "purge", map[string]string{"name": "@acme/gadget"}), "purged")
		mustReserve(t, env, router, regA, "@acme")
	})
}

// Releasing an ever-hosted name: refused while a version is still hosted,
// allowed without confirmation once every version is purged (the npm purge
// checker), and allowed during a license lapse. The mirror serves the name
// again afterwards, unless a reservation still covers it.
func TestEverHosted_ReleaseUsesTheNpmPurgeChecker(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		mustPublish(t, router, hostedSlug, "foo", "1.0.0")
		mustPublish(t, router, hostedSlug, "foo", "1.1.0")
		release := func(extra string) int {
			return env.apiCall(router, http.MethodDelete, "/ever-hosted?ecosystem=npm&name=foo"+extra, tokenAdmin, nil).Code
		}
		if code := doNpmRequest(router, http.MethodGet, "/npm/"+mirrorSlug+"/foo", "kurra_test", nil).Code; code != http.StatusForbidden {
			t.Fatalf("mirror before release: %d", code)
		}

		if code := release(""); code != http.StatusConflict {
			t.Fatalf("release with versions hosted: %d, want 409", code)
		}
		// A removed version still blocks it: removal keeps the content.
		mustAdmin(t, env.admin(router, tokenAdmin, "remove", map[string]string{"name": "foo"}), "removed")
		if code := release(""); code != http.StatusConflict {
			t.Fatalf("release with versions removed but retained: %d, want 409", code)
		}
		mustAdmin(t, env.admin(router, tokenAdmin, "purge", map[string]string{"name": "foo", "version": "1.0.0"}), "purged")
		if code := release(""); code != http.StatusConflict {
			t.Fatalf("release with one version still removed: %d, want 409", code)
		}
		mustAdmin(t, env.admin(router, tokenAdmin, "purge", map[string]string{"name": "foo"}), "purged")

		// Every version is purged: no confirmation needed, even in a lapse.
		env.ent.licensed = false
		if code := release(""); code != http.StatusNoContent {
			t.Fatalf("release with everything purged during a lapse: %d, want 204", code)
		}
		env.ent.licensed = true
		if everHostedHas(t, env, "foo") {
			t.Fatal("the name is still recorded")
		}
		if code := doNpmRequest(router, http.MethodGet, "/npm/"+mirrorSlug+"/foo", "kurra_test", nil).Code; code == http.StatusForbidden {
			t.Fatal("the mirror still refuses a released name")
		}
		events := env.auditEvents(audit.ActionEverHostedRelease)
		if len(events) != 1 || !strings.Contains(events[0].Detail, "all_versions_purged=true") {
			t.Fatalf("release audit = %+v", events)
		}
	})
}

// A released name that a reservation covers stays denied, and a name with
// versions left needs the explicit confirmation.
func TestEverHosted_ReleaseKeepsReservedNamesDenied(t *testing.T) {
	env := newNpmEnv(t)
	router := api.NewRouter(env.deps)
	mustReserve(t, env, router, hostedID, "@acme")
	mustPublish(t, router, hostedSlug, "@acme/foo", "1.0.0")

	rec := env.apiCall(router, http.MethodDelete, "/ever-hosted?ecosystem=npm&name=@acme/foo&confirm=true", tokenAdmin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("confirmed release: %d %s", rec.Code, rec.Body.String())
	}
	if code := doNpmRequest(router, http.MethodGet, "/npm/"+mirrorSlug+"/@acme/foo", "kurra_test", nil).Code; code != http.StatusForbidden {
		t.Fatalf("a reserved name must stay denied after release: %d", code)
	}
}

// A lapsed license blocks publishing and reservation edits; removal, restore,
// purge and release keep working.
func TestLicenseLapse_NamespaceRules(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		regID := env.hostedRegID()
		mustReserve(t, env, router, regID, "@acme")
		mustPublish(t, router, hostedSlug, "@acme/widget", "1.0.0")

		env.ent.licensed = false
		if rec := publishTo(router, hostedSlug, "@acme/widget", "1.1.0", "kurra_test"); rec.Code != http.StatusForbidden || errorCode(t, rec) != api.CodeQuotaExceeded {
			t.Fatalf("publish in a lapse: %d %s", rec.Code, rec.Body.String())
		}
		if rec := env.reserveOn(router, regID, "other-*", nil); rec.Code != http.StatusForbidden {
			t.Fatalf("reservation add in a lapse: %d", rec.Code)
		}
		if rec := env.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "npm", "name": "left-pad"}); rec.Code != http.StatusForbidden {
			t.Fatalf("override in a lapse: %d", rec.Code)
		}
		mustAdmin(t, env.admin(router, tokenAdmin, "remove", map[string]string{"name": "@acme/widget"}), "removed")
		mustAdmin(t, env.admin(router, tokenAdmin, "restore", map[string]string{"name": "@acme/widget", "version": "1.0.0"}), "ready")
		mustAdmin(t, env.admin(router, tokenAdmin, "remove", map[string]string{"name": "@acme/widget"}), "removed")
		mustAdmin(t, env.admin(router, tokenAdmin, "purge", map[string]string{"name": "@acme/widget"}), "purged")
		if code := env.apiCall(router, http.MethodDelete, "/ever-hosted?ecosystem=npm&name=@acme/widget", tokenAdmin, nil).Code; code != http.StatusNoContent {
			t.Fatalf("release in a lapse: %d", code)
		}
	})
}

// Another tenant's publishes, record and overrides do not touch this
// tenant's mirrors, guardrail or reservations rules.
func TestNamespace_TenantIsolation(t *testing.T) {
	env := newNpmEnv(t)
	env.addHosted("t2", hostedSlug)
	t1 := api.NewRouter(env.deps)
	t2 := env.routerAs("tok2", member("t2"))

	if rec := doNpmRequest(t2, http.MethodPut, "/npm/"+hostedSlug+"/only-t2", "tok2", buildNpmPublishBody("only-t2", "1.0.0", "x")); rec.Code != http.StatusCreated {
		t.Fatalf("t2 publish: %d %s", rec.Code, rec.Body.String())
	}
	if ok, _ := env.everHosted.Has(t.Context(), "t2", registries.NPM, "only-t2"); !ok {
		t.Fatal("t2's name was not recorded for t2")
	}
	if ok, _ := env.everHosted.Has(t.Context(), "t1", registries.NPM, "only-t2"); ok {
		t.Fatal("t2's name leaked into t1's record")
	}
	// t1's mirror still serves the name: it is only denied to t2's mirrors.
	env.upstream.setPublic("only-t2")
	if code := doNpmRequest(t1, http.MethodGet, "/npm/"+mirrorSlug+"/only-t2", "kurra_test", nil).Code; code != http.StatusOK {
		t.Fatalf("t1's mirror for t2's name: %d", code)
	}

	// t1's override is invisible to t2.
	if rec := env.apiCall(t1, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "npm", "name": "left-pad"}); rec.Code != http.StatusOK {
		t.Fatalf("t1 override: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok, _ := env.overrides.Get(t.Context(), "t2", registries.NPM, "left-pad"); ok {
		t.Fatal("t1's override applies to t2")
	}
}
