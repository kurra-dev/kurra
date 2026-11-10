package nugethosted_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/nugethosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// namespaceCases runs a test against the in-memory stores and, when a
// database is available, the Postgres ones, with the namespace and trust
// wiring on.
func namespaceCases(t *testing.T, fn func(t *testing.T, e *env, router http.Handler)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) {
		e := newEnv(t)
		e.enableNamespace(t)
		fn(t, e, e.router())
	})
	t.Run("postgres", func(t *testing.T) {
		e := newPostgresEnv(t)
		e.enableNamespace(t)
		fn(t, e, e.router())
	})
}

func mustReserve(t *testing.T, e *env, router http.Handler, regID, pattern string) {
	t.Helper()
	if rec := e.reserveOn(router, regID, pattern, nil); rec.Code != http.StatusCreated {
		t.Fatalf("reserve %q: status = %d, body = %s", pattern, rec.Code, rec.Body.String())
	}
}

func everHostedHas(t *testing.T, e *env, id string) bool {
	t.Helper()
	ok, err := e.namespace.everHosted.Has(t.Context(), e.tenant, ecosystem.NuGet, strings.ToLower(id))
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func hasPackage(t *testing.T, e *env, regID, id string) bool {
	t.Helper()
	_, _, err := e.handler.Store.ListVersions(t.Context(), e.tenant, regID, id)
	return err == nil
}

// requireText requires the status and returns the plain-text body, which is
// what the client prints.
func requireText(t *testing.T, rec *httptest.ResponseRecorder, want int) string {
	t.Helper()
	requireStatus(t, rec, want)
	return rec.Body.String()
}

// pushTo pushes id at version to a hosted registry.
func pushTo(t *testing.T, router http.Handler, slug, id, version string) *httptest.ResponseRecorder {
	t.Helper()
	return push(router, "/nuget/"+slug, simple(t, id, version), t)
}

func mustPushID(t *testing.T, router http.Handler, slug, id, version string) {
	t.Helper()
	if rec := pushTo(t, router, slug, id, version); rec.Code != http.StatusCreated {
		t.Fatalf("push %s %s to %s: status = %d, body = %s", id, version, slug, rec.Code, rec.Body.String())
	}
}

// mirrorGet reads a path of the tenant's mirror.
func (e *env) mirrorGet(router http.Handler, path string) *httptest.ResponseRecorder {
	return get(router, "/nuget/"+e.namespace.mirror.Slug+path)
}

// mirrorVersions reads id's flat-container version list from the tenant's
// mirror.
func (e *env) mirrorVersions(router http.Handler, id string) *httptest.ResponseRecorder {
	return e.mirrorGet(router, "/v3-flatcontainer/"+strings.ToLower(id)+"/index.json")
}

// mirrorDownload downloads a .nupkg through the tenant's mirror.
func (e *env) mirrorDownload(router http.Handler, id, version string) *httptest.ResponseRecorder {
	lower := strings.ToLower(id)
	return e.mirrorGet(router, "/v3-flatcontainer/"+lower+"/"+version+"/"+lower+"."+version+".nupkg")
}

// With strict mode on (the default of a hosted registry) a push whose id no
// reservation of the registry covers is refused with 403 and a plain-text
// message; a reservation is an id prefix of whole dot-separated segments,
// compared case-insensitively; with strict mode off everything is admitted.
func TestStrictMode_PushNeedsACoveringReservation(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regID := e.hosted
		e.setStrict(t, regID, true)

		body := requireText(t, pushTo(t, router, hostedSlug, "Padlib", "1.0.0"), http.StatusForbidden)
		for _, want := range []string{`"Padlib"`, "no reservation", "strict mode", string(rbac.PermissionRegistriesAdmin), "Nothing was pushed"} {
			if !strings.Contains(body, want) {
				t.Errorf("body %q does not mention %q", body, want)
			}
		}
		if hasPackage(t, e, regID, "padlib") || everHostedHas(t, e, "padlib") {
			t.Fatal("a refused push left a package or an ever-hosted record")
		}
		if ev := e.gov.last(t); ev.Kind != hosted.EventRefused || !metaIs(ev.Metadata, "status", http.StatusForbidden) || ev.Name != "Padlib" {
			t.Fatalf("refusal event = %+v", ev)
		}
		if e.upstream.probesFor("padlib") != 0 {
			t.Fatal("a push refused by strict mode probed the upstream")
		}

		// A prefix admits the id itself and the ids below it.
		mustReserve(t, e, router, regID, "Padlib")
		mustPushID(t, router, hostedSlug, "Padlib", "1.0.0")
		mustPushID(t, router, hostedSlug, "padlib.extra.deep", "1.0.0")
		// Whole segments only: a longer first segment is a different prefix.
		for _, id := range []string{"PadlibExtra", "Padlibs.Core", "Pad", "Other.Padlib"} {
			if rec := pushTo(t, router, hostedSlug, id, "1.0.0"); rec.Code != http.StatusForbidden {
				t.Fatalf("%q is not covered by Padlib: status = %d", id, rec.Code)
			}
		}

		// The notation nuget.org uses, a trailing ".*", and mixed case.
		mustReserve(t, e, router, regID, "Contoso.*")
		mustPushID(t, router, hostedSlug, "CONTOSO.Sdk", "1.0.0")
		mustReserve(t, e, router, regID, "Foo_Bar")
		mustPushID(t, router, hostedSlug, "foo_bar.Baz", "1.0.0")
		if !everHostedHas(t, e, "foo_bar.baz") || !hasPackage(t, e, regID, "FOO_BAR.BAZ") {
			t.Fatal("the id was not stored and recorded under its lowercase form")
		}
		if rec := pushTo(t, router, hostedSlug, "foo-bar", "1.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("foo-bar is not covered by Foo_Bar: %d", rec.Code)
		}

		// Another registry's reservations admit nothing here.
		other := e.newHosted(t, uniqueSlug("strict"))
		e.setStrict(t, other.ID, true)
		if rec := pushTo(t, router, other.Slug, "Contoso.Gadget", "1.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("another registry's reservation admitted a push: %d", rec.Code)
		}

		// Strict mode off: unreserved ids push.
		e.setStrict(t, regID, false)
		mustPushID(t, router, hostedSlug, "Free.For.All", "1.0.0")
	})
}

// The ids a push records are the mirrors' deny list: after pushing Foo.Bar
// the tenant's mirror answers 404 for its version list and its downloads (also
// when cached before), in any letter case, without asking the upstream.
func TestEverHosted_PushFeedsTheMirrorDenyList(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("foo.bar")

		// Before: the mirror serves the public id and caches the package.
		if rec := e.mirrorVersions(router, "foo.bar"); rec.Code != http.StatusOK {
			t.Fatalf("mirror versions before the push: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.mirrorDownload(router, "foo.bar", "1.0.0"); rec.Code != http.StatusOK || rec.Body.String() != publicNupkgBytes {
			t.Fatalf("mirror download before the push: %d %s", rec.Code, rec.Body.String())
		}

		// The id is public, so pushing it needs the administrator's override.
		if rec := pushTo(t, router, hostedSlug, "Foo.Bar", "1.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("pushing a public id: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "nuget", "name": "Foo.Bar"}); rec.Code != http.StatusOK {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		mustPushID(t, router, hostedSlug, "Foo.Bar", "1.0.0")
		mustPushID(t, router, hostedSlug, "Zed.Thing", "1.0.0")
		if rec := get(router, hostedURL+"/v3-flatcontainer/foo.bar/index.json"); rec.Code != http.StatusOK {
			t.Fatalf("the hosted registry itself must still serve it: %d", rec.Code)
		}

		if !everHostedHas(t, e, "foo.bar") || !everHostedHas(t, e, "zed.thing") {
			t.Fatal("the pushed ids are not in the ever-hosted record")
		}
		if everHostedHas(t, e, "bar") {
			t.Fatal("an id that was not pushed is in the record")
		}

		before := len(e.upstream.requests())
		for name, rec := range map[string]*httptest.ResponseRecorder{
			"versions foo.bar":    e.mirrorVersions(router, "foo.bar"),
			"cached nupkg":        e.mirrorDownload(router, "foo.bar", "1.0.0"),
			"nuspec":              e.mirrorGet(router, "/v3-flatcontainer/foo.bar/1.0.0/foo.bar.nuspec"),
			"versions zed.thing":  e.mirrorVersions(router, "zed.thing"),
			"versions Zed.Thing":  e.mirrorGet(router, "/v3-flatcontainer/Zed.Thing/index.json"),
			"download Zed.Thing":  e.mirrorDownload(router, "Zed.Thing", "1.0.0"),
			"registration of Foo": e.mirrorGet(router, "/v3/registration-semver2/foo.bar/index.json"),
		} {
			// A NuGet client treats only a 404 as "not in this source", so
			// the mirror's refusal is a 404 that says why.
			if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "reserved by a hosted registry") {
				t.Errorf("%s: status = %d, body = %q, want 404 saying why (cached content must not be served either)", name, rec.Code, rec.Body.String())
			}
		}
		if after := len(e.upstream.requests()); after != before {
			t.Fatalf("denied requests reached the upstream %d time(s)", after-before)
		}
		if rec := e.mirrorVersions(router, "bar.baz"); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "reserved") {
			t.Errorf("an unrelated id is relayed from the upstream: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.mirrorVersions(router, "newtonsoft.json"); rec.Code != http.StatusOK {
			t.Errorf("an unrelated public id: %d", rec.Code)
		}
	})
}

// A push that fails leaves no recorded id: the record is written only once
// the version is ready.
func TestEverHosted_FailedPushRecordsNothing(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		// A package without an author, and a version removed earlier.
		bad := buildNupkg(t, pkgOpts{id: "Fresh.Pkg", omitAuthors: true})
		requireText(t, push(router, hostedURL, bad, t), http.StatusBadRequest)
		e.tombstone("Fresh.Pkg", "9.9.9")
		requireText(t, pushTo(t, router, hostedSlug, "Fresh.Pkg", "9.9.9"), http.StatusForbidden)
		if everHostedHas(t, e, "fresh.pkg") || hasPackage(t, e, e.hosted, "fresh.pkg") {
			t.Fatal("a failed push left a record or a package")
		}

		mustPushID(t, router, hostedSlug, "Fresh.Pkg", "1.0.0")
		if !everHostedHas(t, e, "fresh.pkg") {
			t.Fatal("the successful push did not record the id")
		}
		// A duplicate changes nothing and is still the usual 409.
		requireText(t, pushTo(t, router, hostedSlug, "Fresh.Pkg", "1.0.0"), http.StatusConflict)
	})
}

// Recording is retried; if it keeps failing the push stands, the failure is
// audited, and the next push of the id, a duplicate included, records it.
func TestEverHosted_RecordingIsRetriedAndRepeatedByLaterPushes(t *testing.T) {
	defer nugethosted.SetEverHostedRetry(3, time.Millisecond)()
	e := newEnv(t)
	n := e.enableNamespace(t)
	router := e.router()
	eh := n.fakeEverHosted

	eh.Fail = 2
	mustPushID(t, router, hostedSlug, "Flaky.One", "1.0.0")
	if !everHostedHas(t, e, "flaky.one") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want recorded after 3", everHostedHas(t, e, "flaky.one"), eh.Calls)
	}

	eh.Fail, eh.Calls = 10, 0
	mustPushID(t, router, hostedSlug, "Flaky.Two", "1.0.0")
	if everHostedHas(t, e, "flaky.two") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want 3 failed attempts", everHostedHas(t, e, "flaky.two"), eh.Calls)
	}
	if rec := get(router, nupkgPath("Flaky.Two", "1.0.0")); rec.Code != http.StatusOK {
		t.Fatal("the push must stand when recording fails")
	}
	failed := e.govEvents(audit.ActionEverHostedRecordFailed)
	if len(failed) != 1 || !strings.Contains(failed[0], "unrecorded") {
		t.Fatalf("the failed recording was not audited: %v", failed)
	}

	// The record heals with a re-run of the same push, as a CI retry sends;
	// the re-run itself is still the usual 409.
	eh.Fail = 0
	requireText(t, pushTo(t, router, hostedSlug, "Flaky.Two", "1.0.0"), http.StatusConflict)
	if !everHostedHas(t, e, "flaky.two") {
		t.Fatal("the re-run did not record the id")
	}
}

// Concurrent first pushes of one id record it once.
func TestEverHosted_ConcurrentFirstPushesRecordOnce(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		const n = 8
		codes := make([]int, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i] = pushTo(t, router, hostedSlug, "Racer.Pkg", fmt.Sprintf("1.0.%d", i)).Code
			}()
		}
		close(start)
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusCreated {
				t.Fatalf("pusher %d: status = %d", i, code)
			}
		}
		page, err := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{Ecosystem: ecosystem.NuGet})
		if err != nil || len(page.Records) != 1 || page.Records[0].Name != "racer.pkg" || page.Records[0].FirstRegistryID != e.hosted {
			t.Fatalf("ever-hosted records = %+v, %v; want exactly racer.pkg", page.Records, err)
		}
		if fake := e.namespace.fakeEverHosted; fake != nil && fake.Created != 1 {
			t.Fatalf("the fake created the record %d times", fake.Created)
		}
	})
}

// removeAndPurge removes and purges a package of another hosted registry.
func (e *env) removeAndPurge(t *testing.T, regID, id string) {
	t.Helper()
	for _, action := range []string{"remove", "purge"} {
		rec := e.adminCallAt(e.adminPath(regID, action), tokenAdmin, adminBody{"package": id})
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", action, id, rec.Code, rec.Body.String())
		}
	}
}

// The same id in two hosted registries of one tenant: the record does not
// block the second registry and holds the id once, against the registry that
// pushed it first. A reservation that would cover an id another hosted
// registry holds is refused until that package is purged.
func TestCrossRegistry_SameIDAndReservations(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regA := e.hosted
		b := e.newHosted(t, uniqueSlug("second"))

		mustPushID(t, router, hostedSlug, "Shared.Pkg", "1.0.0")
		mustPushID(t, router, b.Slug, "SHARED.PKG", "2.0.0")
		mustPushID(t, router, b.Slug, "Acme.Gadget", "1.0.0")
		page, _ := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{})
		recorded := map[string]string{}
		for _, r := range page.Records {
			recorded[r.Name] = r.FirstRegistryID
		}
		if len(recorded) != 2 || recorded["shared.pkg"] != regA || recorded["acme.gadget"] != b.ID {
			t.Fatalf("ever-hosted record = %v, want shared.pkg (first registry A) and acme.gadget (B)", recorded)
		}

		// Registry A cannot reserve what B holds: the id itself, a prefix
		// above it, in any letter case.
		for _, pattern := range []string{"Acme.Gadget", "acme.gadget", "ACME", "Acme.*"} {
			rec := e.reserveOn(router, regA, pattern, nil)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "acme.gadget") || !strings.Contains(rec.Body.String(), b.ID) {
				t.Fatalf("reserve %q on A: status = %d, body = %s", pattern, rec.Code, rec.Body.String())
			}
		}
		if rec := e.reserveOn(router, regA, "Shared", nil); rec.Code != http.StatusConflict {
			t.Fatalf("reserve Shared on A: %d", rec.Code)
		}
		// A prefix that merely starts with the same letters covers nothing of B's.
		mustPushID(t, router, hostedSlug, "Only.A", "1.0.0")
		mustReserve(t, e, router, regA, "Only")
		mustReserve(t, e, router, regA, "Acm")

		// Once B's package is removed and purged it no longer holds its id.
		e.removeAndPurge(t, b.ID, "Acme.Gadget")
		mustReserve(t, e, router, regA, "Acme")
	})
}

// Pushing an id a mirror's upstream serves is refused with a 403 that names
// the mirror and the override needed, never a 409 (--skip-duplicate would read
// that as success); an id the upstream does not have goes through; an id
// already in the ever-hosted record is not probed again.
func TestGuardrail_PushOfAPublicIDIsRefused(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("Serilog.Sinks.File")
		regID := e.hosted

		body := requireText(t, pushTo(t, router, hostedSlug, "Serilog.Sinks.File", "1.0.0"), http.StatusForbidden)
		for _, want := range []string{`"serilog.sinks.file"`, e.namespace.mirror.Slug, string(rbac.PermissionRegistriesAdmin), "shadow_public_override", "Nothing was pushed"} {
			if !strings.Contains(body, want) {
				t.Errorf("body %q does not mention %q", body, want)
			}
		}
		if hasPackage(t, e, regID, "serilog.sinks.file") || everHostedHas(t, e, "serilog.sinks.file") {
			t.Fatal("a refused push left a package or a record")
		}
		// The service index, then the lowercased id's version list.
		hits := e.upstream.requests()
		if len(hits) != 2 || hits[0].Path != "/v3/index.json" || hits[1].Path != "/flat/serilog.sinks.file/index.json" {
			t.Fatalf("probe requests = %+v, want the service index and one version list GET", hits)
		}
		if ev := e.gov.last(t); ev.Kind != hosted.EventRefused || !metaIs(ev.Metadata, "status", http.StatusForbidden) {
			t.Fatalf("refusal event = %+v", ev)
		}

		// An id the upstream does not have is pushed, then recorded and never
		// probed again, even once the upstream starts serving it.
		mustPushID(t, router, hostedSlug, "Private.Thing", "1.0.0")
		before := e.upstream.probesFor("private.thing")
		if before != 1 {
			t.Fatalf("private.thing was probed %d times, want once", before)
		}
		e.upstream.setPublic("private.thing")
		mustPushID(t, router, hostedSlug, "Private.Thing", "1.1.0")
		if after := e.upstream.probesFor("private.thing"); after != before {
			t.Fatalf("private.thing was probed %d more time(s) after it was recorded", after-before)
		}
	})
}

// When the upstream cannot be asked, kurra's own cache records for the mirror
// decide: a record refuses like a found id, no record fails open with an
// audited warning.
func TestGuardrail_UnreachableUpstreamFallsBackToCacheRecords(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.namespace.prober.Timeout = 150 * time.Millisecond
		mirrorID := e.namespace.mirror.ID

		// A version list the mirror fetched earlier.
		e.upstream.setPublic("lodash.net")
		if rec := e.mirrorVersions(router, "lodash.net"); rec.Code != http.StatusOK {
			t.Fatalf("mirror versions: %d", rec.Code)
		}
		e.upstream.setStatus("lodash.net", http.StatusInternalServerError)
		if body := requireText(t, pushTo(t, router, hostedSlug, "Lodash.Net", "1.0.0"), http.StatusForbidden); !strings.Contains(body, "cache holds a record") {
			t.Fatalf("id with a cached version list: %s", body)
		}

		// A package the mirror cached earlier.
		e.recordCachedPackage(t, "chalk")
		e.upstream.setStatus("chalk", http.StatusServiceUnavailable)
		if body := requireText(t, pushTo(t, router, hostedSlug, "Chalk", "1.0.0"), http.StatusForbidden); !strings.Contains(body, "cache holds a record") {
			t.Fatalf("id with a cached package: %s", body)
		}
		if everHostedHas(t, e, "lodash.net") || everHostedHas(t, e, "chalk") {
			t.Fatal("a refused push was recorded")
		}

		// A cached package of a different id that only shares the prefix is
		// no record.
		e.recordCachedPackage(t, "ink.extra")
		e.upstream.setStatus("ink", http.StatusServiceUnavailable)
		mustPushID(t, router, hostedSlug, "Ink", "1.0.0")

		// No record, any failure: fail open with an audited warning. 500, 403
		// and a timeout are all "unreachable".
		for id, setup := range map[string]func(){
			"mystery.five": func() { e.upstream.setStatus("mystery.five", http.StatusInternalServerError) },
			"mystery.four": func() { e.upstream.setStatus("mystery.four", http.StatusForbidden) },
			"mystery.slow": func() { e.upstream.setDelay("mystery.slow", 5*time.Second) },
		} {
			setup()
			started := time.Now()
			if rec := pushTo(t, router, hostedSlug, id, "1.0.0"); rec.Code != http.StatusCreated {
				t.Fatalf("%s: status = %d, body = %s", id, rec.Code, rec.Body.String())
			}
			if elapsed := time.Since(started); elapsed > 3*time.Second {
				t.Fatalf("%s: the push waited %v for the upstream", id, elapsed)
			}
			if !everHostedHas(t, e, id) {
				t.Fatalf("%s: a push that failed open must still be recorded", id)
			}
			var found bool
			for _, detail := range e.govEvents(audit.ActionGuardrailProbeUnavailable) {
				found = found || (strings.Contains(detail, id) && strings.Contains(detail, mirrorID))
			}
			if !found {
				t.Fatalf("%s: no audit warning naming the id and the failed upstream: %v", id, e.govEvents(audit.ActionGuardrailProbeUnavailable))
			}
		}
	})
}

// A throttling upstream opens the backoff window: the next probe does not go
// out at all, and fails open.
func TestGuardrail_ThrottledUpstreamIsNotProbedAgain(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	router := e.router()
	e.upstream.setStatus("first.pkg", http.StatusTooManyRequests)

	mustPushID(t, router, hostedSlug, "First.Pkg", "1.0.0")
	before := len(e.upstream.requests())
	mustPushID(t, router, hostedSlug, "Second.Pkg", "1.0.0")
	if after := len(e.upstream.requests()); after != before {
		t.Fatalf("the upstream was contacted %d more time(s) inside its backoff window", after-before)
	}
	if n := len(e.govEvents(audit.ActionGuardrailProbeUnavailable)); n != 2 {
		t.Fatalf("probe_unavailable warnings = %d, want 2", n)
	}
}

// A service index that cannot be read is an upstream that cannot be asked.
func TestGuardrail_BrokenServiceIndexFailsOpen(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	router := e.router()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not a service index"))
	}))
	t.Cleanup(broken.Close)
	e.regs.mu.Lock()
	for i := range e.regs.rows {
		if e.regs.rows[i].ID == mirrorID {
			e.regs.rows[i].UpstreamURL = broken.URL + "/v3/index.json"
		}
	}
	e.regs.mu.Unlock()

	mustPushID(t, router, hostedSlug, "Blind.Pkg", "1.0.0")
	if got := e.govEvents(audit.ActionGuardrailProbeUnavailable); len(got) != 1 || !strings.Contains(got[0], "blind.pkg") {
		t.Fatalf("probe_unavailable audit = %v", got)
	}
}

// The probe uses each mirror's own upstream and credential; mirrors sharing an
// upstream are asked once, and every mirror of the tenant is asked, no other
// tenant's.
func TestGuardrail_AsksEveryMirrorWithItsOwnUpstream(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	router := e.router()
	second := newFakeUpstream(t, &e.upstreamHits)
	second.setPublic("only.second")
	e.addMirror(t, "internal", second.indexURL(), "")
	e.addMirror(t, "alias", e.upstream.indexURL(), "")
	// Another tenant's mirror is never asked.
	third := newFakeUpstream(t, &e.upstreamHits)
	third.setPublic("only.third")
	e.regs.add(registries.Registry{TenantID: "t2", Kind: registries.KindMirror, Slug: "elsewhere", DisplayName: "elsewhere", UpstreamURL: third.indexURL()})

	if body := requireText(t, pushTo(t, router, hostedSlug, "Only.Second", "1.0.0"), http.StatusForbidden); !strings.Contains(body, "internal") {
		t.Fatalf("id public on the second mirror: %s", body)
	}
	if rec := pushTo(t, router, hostedSlug, "Only.Third", "1.0.0"); rec.Code != http.StatusCreated {
		t.Fatalf("id public on another tenant's mirror: %d %s", rec.Code, rec.Body.String())
	}
	if len(third.requests()) != 0 {
		t.Fatal("another tenant's mirror was asked")
	}
	// Three mirrors share the default upstream: it was asked once.
	if got := e.upstream.probesFor("only.second"); got != 1 {
		t.Fatalf("shared upstream asked %d times for one id, want 1", got)
	}
}

// credByID resolves upstream credentials by id to bearer tokens.
type credByID map[string]string

func (c credByID) Resolve(_ context.Context, _, id string) (upstreamcred.Resolved, error) {
	secret, ok := c[id]
	if !ok {
		return upstreamcred.Resolved{}, errors.New("credential not found")
	}
	return upstreamcred.Resolved{Credential: upstreamcred.Credential{ID: id, Scheme: "bearer"}, Secret: secret}, nil
}

// Each mirror is asked with its own credential, and two mirrors of one
// upstream with different credentials are both asked.
func TestGuardrail_ProbeCarriesTheMirrorsCredential(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	e.gateway.UpstreamCredentials = credByID{"cred-1": "mirror-secret", "cred-2": "other-secret"}
	router := e.router()
	e.regs.mu.Lock()
	for i := range e.regs.rows {
		if e.regs.rows[i].ID == mirrorID {
			e.regs.rows[i].UpstreamCredentialID = "cred-1"
		}
	}
	e.regs.mu.Unlock()
	e.addMirror(t, "alias", e.upstream.indexURL(), "cred-2")

	mustPushID(t, router, hostedSlug, "Needs.Auth", "1.0.0")
	var versionLists, indexes []string
	for _, h := range e.upstream.requests() {
		switch h.Path {
		case "/flat/needs.auth/index.json":
			versionLists = append(versionLists, h.Authorization)
		case "/v3/index.json":
			indexes = append(indexes, h.Authorization)
		}
	}
	slices.Sort(versionLists)
	slices.Sort(indexes)
	want := []string{"Bearer mirror-secret", "Bearer other-secret"}
	if !slices.Equal(versionLists, want) || !slices.Equal(indexes, want) {
		t.Fatalf("probe requests carried %v (version lists) and %v (service indexes), want %v for each", versionLists, indexes, want)
	}
}

// An administrator's override lets a public id through; the override says
// who set it and when, is audited, is per tenant and id, and can be removed.
func TestGuardrail_OverrideLetsAPublicIDThrough(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("requests.net", "numpy.net")
		override := func(token string) *httptest.ResponseRecorder {
			return e.apiCall(router, http.MethodPut, "/shadow-overrides", token, map[string]string{"ecosystem": "nuget", "name": "Requests.Net"})
		}

		if rec := pushTo(t, router, hostedSlug, "Requests.Net", "1.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("before the override: %d", rec.Code)
		}
		// Only registries:admin may set it.
		if rec := override("kurra_test"); rec.Code != http.StatusForbidden {
			t.Fatalf("override as a publisher: %d, want 403", rec.Code)
		}
		rec := override(tokenAdmin)
		var o reservations.Override
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &o) != nil || o.Name != "requests.net" || o.OverrideBy == "" || o.OverrideAt.IsZero() {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		events := e.auditEvents(audit.ActionShadowOverrideSet)
		if len(events) != 1 || events[0].Metadata["name"] != "requests.net" || events[0].Actor == "" {
			t.Fatalf("override audit = %+v", events)
		}

		probes := e.upstream.probesFor("requests.net")
		mustPushID(t, router, hostedSlug, "Requests.Net", "1.0.0")
		if e.upstream.probesFor("requests.net") != probes {
			t.Fatal("an id with an override was probed")
		}
		// The override is per id, and the id is recorded once it is pushed:
		// the mirrors refuse it from then on.
		if rec := pushTo(t, router, hostedSlug, "Numpy.Net", "1.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("another public id: %d", rec.Code)
		}
		if rec := e.mirrorVersions(router, "requests.net"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "reserved") {
			t.Fatalf("mirror after an overridden push: %d %s", rec.Code, rec.Body.String())
		}

		// Listing and removing it; the removal is audited.
		list := e.apiCall(router, http.MethodGet, "/shadow-overrides?ecosystem=nuget", tokenAdmin, nil)
		if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"requests.net"`) {
			t.Fatalf("list: %d %s", list.Code, list.Body.String())
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=nuget&name=requests.net", tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("remove: %d", rec.Code)
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=nuget&name=requests.net", tokenAdmin, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("second remove: %d", rec.Code)
		}
		if len(e.auditEvents(audit.ActionShadowOverrideRemove)) != 1 {
			t.Fatal("the removal was not audited")
		}
	})
}

// Reservations are id prefixes, which have no exact-name endpoint to ask: they
// only warn that the mirrors will refuse everything they cover, public ids
// included, and the exact-name override flag is refused on them. A reserved
// public id is still checked when it is pushed, and an override covers it.
func TestGuardrail_PrefixReservationsOnlyWarn(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regID := e.hosted
		e.upstream.setPublic("left.pad", "express.net")

		type result struct {
			Pattern  string                 `json:"pattern"`
			Warnings []reservations.Warning `json:"warnings"`
		}
		reserve := func(pattern string, extra map[string]any) (int, result) {
			rec := e.reserveOn(router, regID, pattern, extra)
			var res result
			_ = json.Unmarshal(rec.Body.Bytes(), &res)
			return rec.Code, res
		}

		// A prefix: a warning, no refusal, and no probe, even when it covers
		// a public id.
		code, res := reserve("Acme.Tools", nil)
		if code != http.StatusCreated || len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnPublicPrefix || !strings.Contains(res.Warnings[0].Name, "acme.tools") {
			t.Fatalf("reserve Acme.Tools: %d %+v", code, res)
		}
		if n := len(e.auditEvents(audit.ActionGuardrailPublicPrefix)); n != 1 {
			t.Fatalf("prefix warnings audited = %d, want 1", n)
		}
		if code, res := reserve("Left.Pad", nil); code != http.StatusCreated || len(res.Warnings) != 1 {
			t.Fatalf("reserve Left.Pad (a public id): %d %+v", code, res)
		}
		if len(e.upstream.requests()) != 0 {
			t.Fatalf("a prefix reservation probed the upstream: %+v", e.upstream.requests())
		}

		// The override flag needs an exact name.
		if code, _ := reserve("Other.Pad", map[string]any{"shadow_public_override": true}); code != http.StatusUnprocessableEntity {
			t.Fatalf("override flag on a prefix: %d, want 422", code)
		}
		// A malformed prefix is refused.
		if code, _ := reserve("Acme..Tools", nil); code != http.StatusUnprocessableEntity {
			t.Fatalf("empty segment: %d, want 422", code)
		}

		// Under strict mode the reservation admits the id, the guardrail
		// still refuses a public one, and an override lets it through.
		e.setStrict(t, regID, true)
		if rec := pushTo(t, router, hostedSlug, "Left.Pad", "1.0.0"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "already public") {
			t.Fatalf("push of a reserved public id: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "nuget", "name": "Left.Pad"}); rec.Code != http.StatusOK {
			t.Fatalf("override: %d", rec.Code)
		}
		mustPushID(t, router, hostedSlug, "Left.Pad", "1.0.0")
		mustPushID(t, router, hostedSlug, "Acme.Tools.Core", "1.0.0")
	})
}

// A mirror serves a name that no hosted registry holds and no reservation
// covers; a reservation denies every id it covers on the mirrors of the whole
// organisation, whether or not anything was pushed.
func TestReservation_DeniesCoveredIDsOnMirrors(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("contoso.sdk", "contosoextra")
		if rec := e.mirrorVersions(router, "contoso.sdk"); rec.Code != http.StatusOK {
			t.Fatalf("before the reservation: %d", rec.Code)
		}
		mustReserve(t, e, router, e.hosted, "Contoso")
		for _, id := range []string{"contoso", "Contoso.Sdk", "contoso.sdk.deep"} {
			if rec := e.mirrorVersions(router, id); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "reserved") {
				t.Errorf("%s through the mirror: %d %s, want the reservation's 404", id, rec.Code, rec.Body.String())
			}
		}
		// Whole segments only.
		if rec := e.mirrorVersions(router, "contosoextra"); rec.Code != http.StatusOK {
			t.Errorf("contosoextra is not covered by Contoso: %d", rec.Code)
		}
	})
}

// A mirror with no upstream URL leaves nothing to ask.
func TestProber_MirrorWithoutAnUpstreamIsNotAsked(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t)
	e.regs.mu.Lock()
	for i := range e.regs.rows {
		if e.regs.rows[i].ID == mirrorID {
			e.regs.rows[i].UpstreamURL = ""
		}
	}
	e.regs.mu.Unlock()
	res, err := n.prober.Probe(t.Context(), "org1", e.tenant, ecosystem.NuGet, "acme.core")
	if err != nil || res.Outcome != reservations.ProbeNotPublic || len(e.upstream.requests()) != 0 {
		t.Fatalf("probe = %+v, %v, requests %v", res, err, e.upstream.requests())
	}
}
