package cargohosted_test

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
	"github.com/kurra-dev/kurra/internal/cargohosted"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry/cargo"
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

func everHostedHas(t *testing.T, e *env, name string) bool {
	t.Helper()
	ok, err := e.namespace.everHosted.Has(t.Context(), e.tenant, ecosystem.Cargo, name)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func hasCrate(t *testing.T, e *env, regID, name string) bool {
	t.Helper()
	_, err := e.handler.Store.GetPackage(t.Context(), e.tenant, regID, name)
	return err == nil
}

// publishTo publishes name at version to a hosted registry.
func publishTo(t *testing.T, router http.Handler, slug, name, version string) *httptest.ResponseRecorder {
	t.Helper()
	return publish(t, router, publishSpec{slug: slug, meta: meta(name, version)})
}

func mustPublishTo(t *testing.T, router http.Handler, slug, name, version string) {
	t.Helper()
	if rec := publishTo(t, router, slug, name, version); rec.Code != http.StatusOK {
		t.Fatalf("publish %s %s to %s: status = %d, body = %s", name, version, slug, rec.Code, rec.Body.String())
	}
}

// mirrorGet reads a path of the tenant's mirror.
func (e *env) mirrorGet(router http.Handler, path string) *httptest.ResponseRecorder {
	return get(router, "/cargo/"+e.namespace.mirror.Slug+path, "kurra_test")
}

// mirrorIndex reads name's index file from the tenant's mirror.
func (e *env) mirrorIndex(router http.Handler, name string) *httptest.ResponseRecorder {
	return e.mirrorGet(router, "/"+cargo.IndexPath(name))
}

// mirrorDownload downloads a .crate through the tenant's mirror.
func (e *env) mirrorDownload(router http.Handler, name, version string) *httptest.ResponseRecorder {
	return e.mirrorGet(router, "/api/v1/crates/"+name+"/"+version+"/download")
}

// With strict mode on (the default of a hosted registry) a publish whose name
// no reservation of the registry covers is refused with 403 and the message
// cargo prints; exact and glob reservations admit what they cover, names
// compare with '-' and '_' as one character and case folded; with strict mode
// off everything is admitted.
func TestStrictMode_PublishNeedsACoveringReservation(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regID := e.hosted
		e.setStrict(t, regID, true)

		rec := publishTo(t, router, hostedSlug, "padlib", "1.0.0")
		detail := requireCargoError(t, rec, http.StatusForbidden)
		for _, want := range []string{`"padlib"`, "no reservation", "strict mode", string(rbac.PermissionRegistriesAdmin), "Nothing was published"} {
			if !strings.Contains(detail, want) {
				t.Errorf("detail %q does not mention %q", detail, want)
			}
		}
		if hasCrate(t, e, regID, "padlib") || everHostedHas(t, e, "padlib") {
			t.Fatal("a refused publish left a crate or an ever-hosted record")
		}
		if ev := e.namespace.gov.last(t); ev.Kind != hosted.EventRefused || !strings.Contains(ev.Detail, "status=403") || ev.Name != "padlib" {
			t.Fatalf("refusal event = %+v", ev)
		}

		// An exact name admits it, and only it.
		mustReserve(t, e, router, regID, "padlib")
		mustPublishTo(t, router, hostedSlug, "padlib", "1.0.0")
		if rec := publishTo(t, router, hostedSlug, "padlib-extra", "1.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("name next to an exact reservation: %d", rec.Code)
		}

		// A glob admits what it matches.
		mustReserve(t, e, router, regID, "acme-*")
		mustPublishTo(t, router, hostedSlug, "acme-tools", "1.0.0")
		for _, name := range []string{"acme", "acmetools", "tools-acme"} {
			if rec := publishTo(t, router, hostedSlug, name, "1.0.0"); rec.Code != http.StatusForbidden {
				t.Fatalf("%q is not covered by acme-*: status = %d", name, rec.Code)
			}
		}

		// '-' and '_' are one character and case is folded: a reservation
		// spelled one way covers every spelling.
		mustReserve(t, e, router, regID, "Foo_Bar")
		mustPublishTo(t, router, hostedSlug, "foo-bar", "1.0.0")
		if !everHostedHas(t, e, "foo_bar") || !hasCrate(t, e, regID, "FOO_BAR") {
			t.Fatal("the name was not stored and recorded under its normal form")
		}
		mustPublishTo(t, router, hostedSlug, "FOO_BAR", "2.0.0")

		// Another registry's reservations admit nothing here.
		other := e.newHosted(t, uniqueSlug("strict"))
		e.setStrict(t, other.ID, true)
		if rec := publishTo(t, router, other.Slug, "acme-gadget", "1.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("another registry's reservation admitted a publish: %d", rec.Code)
		}

		// Strict mode off: unreserved names publish.
		e.setStrict(t, regID, false)
		mustPublishTo(t, router, hostedSlug, "free-for-all", "1.0.0")
	})
}

// The names a publish records are the mirrors' deny list: after publishing foo
// the tenant's mirror answers 403 for its index file and its downloads (also
// when cached before), spelled however the client likes.
func TestEverHosted_PublishFeedsTheMirrorDenyList(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("foo", "foo_wheel")

		// Before: the mirror serves the public foo and caches the crate.
		if rec := e.mirrorIndex(router, "foo"); rec.Code != http.StatusOK {
			t.Fatalf("mirror index before the publish: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.mirrorDownload(router, "foo", "1.0.0"); rec.Code != http.StatusOK || rec.Body.String() != publicCrateBytes {
			t.Fatalf("mirror download before the publish: %d %s", rec.Code, rec.Body.String())
		}

		// The name is public, so publishing it needs the administrator's
		// override.
		if rec := publishTo(t, router, hostedSlug, "foo", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("publishing a public name: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "cargo", "name": "foo"}); rec.Code != http.StatusOK {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		mustPublishTo(t, router, hostedSlug, "foo", "1.0.0")
		mustPublishTo(t, router, hostedSlug, "Foo-Wheel_Thing", "1.0.0")

		if !everHostedHas(t, e, "foo") || !everHostedHas(t, e, "foo-wheel-thing") {
			t.Fatal("the published names are not in the ever-hosted record")
		}
		if everHostedHas(t, e, "bar") {
			t.Fatal("a name that was not published is in the record")
		}

		for name, rec := range map[string]*httptest.ResponseRecorder{
			"index foo":                e.mirrorIndex(router, "foo"),
			"cached download foo":      e.mirrorDownload(router, "foo", "1.0.0"),
			"index foo-wheel_thing":    e.mirrorIndex(router, "foo-wheel_thing"),
			"download Foo_Wheel-Thing": e.mirrorDownload(router, "Foo_Wheel-Thing", "1.0.0"),
		} {
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved by a hosted registry") {
				t.Errorf("%s: status = %d, body = %q, want 403 saying why (cached content must not be served either)", name, rec.Code, rec.Body.String())
			}
		}
		if rec := e.mirrorIndex(router, "bar"); rec.Code != http.StatusNotFound {
			t.Errorf("an unrelated name is relayed from the upstream: %d", rec.Code)
		}
		// The hosted registry itself still serves it.
		requireStatus(t, get(router, hostedURL+"/"+cargo.IndexPath("foo"), "kurra_test"), http.StatusOK)
	})
}

// A publish that fails leaves no recorded name: the record is written only
// once the version is ready.
func TestEverHosted_FailedPublishRecordsNothing(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		// A bad version, and a version removed earlier.
		requireCargoError(t, publishTo(t, router, hostedSlug, "fresh", "not-a-version"), http.StatusBadRequest)
		e.tombstone("fresh", "9.9.9")
		requireCargoError(t, publishTo(t, router, hostedSlug, "fresh", "9.9.9"), http.StatusConflict)
		if everHostedHas(t, e, "fresh") || hasCrate(t, e, e.hosted, "fresh") {
			t.Fatal("a failed publish left a record or a crate")
		}

		mustPublishTo(t, router, hostedSlug, "fresh", "1.0.0")
		if !everHostedHas(t, e, "fresh") {
			t.Fatal("the successful publish did not record the name")
		}
		// A duplicate changes nothing and is still refused.
		requireCargoError(t, publishTo(t, router, hostedSlug, "fresh", "1.0.0"), http.StatusConflict)
	})
}

// Recording is retried; if it keeps failing the publish stands, the failure is
// audited, and the next publish of the name, a duplicate included, records it.
func TestEverHosted_RecordingIsRetriedAndRepeatedByLaterPublishes(t *testing.T) {
	defer cargohosted.SetEverHostedRetry(3, time.Millisecond)()
	e := newEnv(t)
	n := e.enableNamespace(t)
	router := e.router()
	eh := n.fakeEverHosted

	eh.Fail = 2
	mustPublishTo(t, router, hostedSlug, "flaky", "1.0.0")
	if !everHostedHas(t, e, "flaky") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want recorded after 3", everHostedHas(t, e, "flaky"), eh.Calls)
	}

	eh.Fail, eh.Calls = 10, 0
	mustPublishTo(t, router, hostedSlug, "flaky-two", "1.0.0")
	if everHostedHas(t, e, "flaky-two") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want 3 failed attempts", everHostedHas(t, e, "flaky-two"), eh.Calls)
	}
	if rec := get(router, downloadPath("flaky-two", "1.0.0"), "kurra_test"); rec.Code != http.StatusOK {
		t.Fatal("the publish must stand when recording fails")
	}
	failed := e.govEvents(audit.ActionEverHostedRecordFailed)
	if len(failed) != 1 || !strings.Contains(failed[0], "unrecorded") {
		t.Fatalf("the failed recording was not audited: %v", failed)
	}

	// The record heals with a re-run of the same publish, as a CI retry
	// sends; the re-run itself is still the usual 409.
	eh.Fail = 0
	requireCargoError(t, publishTo(t, router, hostedSlug, "flaky-two", "1.0.0"), http.StatusConflict)
	if !everHostedHas(t, e, "flaky-two") {
		t.Fatal("the re-run did not record the name")
	}
}

// Concurrent first publishes of one name record it once.
func TestEverHosted_ConcurrentFirstPublishesRecordOnce(t *testing.T) {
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
				codes[i] = publishTo(t, router, hostedSlug, "racer", fmt.Sprintf("1.0.%d", i)).Code
			}()
		}
		close(start)
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusOK {
				t.Fatalf("publisher %d: status = %d", i, code)
			}
		}
		page, err := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{Ecosystem: ecosystem.Cargo})
		if err != nil || len(page.Records) != 1 || page.Records[0].Name != "racer" || page.Records[0].FirstRegistryID != e.hosted {
			t.Fatalf("ever-hosted records = %+v, %v; want exactly racer", page.Records, err)
		}
		if fake := e.namespace.fakeEverHosted; fake != nil && fake.Created != 1 {
			t.Fatalf("the fake created the record %d times", fake.Created)
		}
	})
}

// removeAndPurge removes and purges a crate of another hosted registry.
func (e *env) removeAndPurge(t *testing.T, router http.Handler, regID, name string) {
	t.Helper()
	base := "/api/v1/tenants/" + e.tenant + "/registries/" + regID + "/cargo-crates/" + name
	for _, step := range []struct{ method, path string }{{http.MethodDelete, base}, {http.MethodPost, base + "/purge"}} {
		req := httptest.NewRequest(step.method, step.path, nil)
		req.Header.Set("Authorization", "Bearer "+tokenAdmin)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code >= 300 {
			t.Fatalf("%s %s: %d %s", step.method, step.path, rec.Code, rec.Body.String())
		}
	}
}

// The same name in two hosted registries of one tenant: the record does not
// block the second registry and holds the name once, against the registry
// that published it first. A reservation that would cover a name another
// hosted registry holds is refused until that name is purged.
func TestCrossRegistry_SameNameAndReservations(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regA := e.hosted
		b := e.newHosted(t, uniqueSlug("second"))

		mustPublishTo(t, router, hostedSlug, "shared", "1.0.0")
		mustPublishTo(t, router, b.Slug, "Shared", "2.0.0")
		mustPublishTo(t, router, b.Slug, "acme-gadget", "1.0.0")
		page, _ := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{})
		recorded := map[string]string{}
		for _, r := range page.Records {
			recorded[r.Name] = r.FirstRegistryID
		}
		if len(recorded) != 2 || recorded["shared"] != regA || recorded["acme-gadget"] != b.ID {
			t.Fatalf("ever-hosted record = %v, want shared (first registry A) and acme-gadget (B)", recorded)
		}

		// Registry A cannot reserve what B holds: an exact name in any
		// spelling, or a glob with a crate of B under it.
		for _, pattern := range []string{"acme-gadget", "Acme_Gadget", "acme-*"} {
			rec := e.reserveOn(router, regA, pattern, nil)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "acme-gadget") || !strings.Contains(rec.Body.String(), b.ID) {
				t.Fatalf("reserve %q on A: status = %d, body = %s", pattern, rec.Code, rec.Body.String())
			}
		}
		if rec := e.reserveOn(router, regA, "shared", nil); rec.Code != http.StatusConflict {
			t.Fatalf("reserve shared on A: %d", rec.Code)
		}
		mustPublishTo(t, router, hostedSlug, "only-a", "1.0.0")
		mustReserve(t, e, router, regA, "only-a")

		// Once B's crate is removed and purged it no longer holds its name.
		e.removeAndPurge(t, router, b.ID, "acme-gadget")
		mustReserve(t, e, router, regA, "acme-*")
	})
}

// Publishing a name a mirror's upstream serves is refused with a 409 that
// names the mirror and the override needed; a name the upstream does not have
// goes through; a name already in the ever-hosted record is not probed again.
func TestGuardrail_PublishOfAPublicNameIsRefused(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("requests", "snake_case")
		regID := e.hosted

		rec := publishTo(t, router, hostedSlug, "requests", "1.0.0")
		detail := requireCargoError(t, rec, http.StatusConflict)
		for _, want := range []string{`"requests"`, e.namespace.mirror.Slug, string(rbac.PermissionRegistriesAdmin), "shadow_public_override", "Nothing was published"} {
			if !strings.Contains(detail, want) {
				t.Errorf("detail %q does not mention %q", detail, want)
			}
		}
		if hasCrate(t, e, regID, "requests") || everHostedHas(t, e, "requests") {
			t.Fatal("a refused publish left a crate or a record")
		}
		hits := e.upstream.requests()
		if len(hits) != 1 || hits[0].Path != "/"+cargo.IndexPath("requests") {
			t.Fatalf("probe requests = %+v, want one index-file GET", hits)
		}
		if ev := e.namespace.gov.last(t); ev.Kind != hosted.EventRefused || !strings.Contains(ev.Detail, "status=409") {
			t.Fatalf("refusal event = %+v", ev)
		}

		// The index lists a crate in the spelling it was published with, so
		// the probe asks for the underscore spelling too.
		requireCargoError(t, publishTo(t, router, hostedSlug, "Snake-Case", "1.0.0"), http.StatusConflict)
		if e.upstream.hitsFor("/"+cargo.IndexPath("snake-case")) != 1 || e.upstream.hitsFor("/"+cargo.IndexPath("snake_case")) != 1 {
			t.Fatalf("probe paths: %+v", e.upstream.requests())
		}

		// A name the upstream does not have is published, then recorded and
		// never probed again, even once the upstream starts serving it.
		mustPublishTo(t, router, hostedSlug, "private-thing", "1.0.0")
		before := len(e.upstream.requests())
		e.upstream.setPublic("private-thing", "private_thing")
		mustPublishTo(t, router, hostedSlug, "private-thing", "1.1.0")
		if after := len(e.upstream.requests()); after != before {
			t.Fatalf("private-thing was probed %d more time(s) after it was recorded", after-before)
		}
	})
}

// When the upstream cannot be asked, kurra's own cache records for the mirror
// decide: a record refuses like a found name, no record fails open with an
// audited warning.
func TestGuardrail_UnreachableUpstreamFallsBackToCacheRecords(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.namespace.prober.Timeout = 150 * time.Millisecond
		mirrorID := e.namespace.mirror.ID

		// An index file the mirror fetched earlier.
		e.upstream.setPublic("lodash")
		if rec := e.mirrorIndex(router, "lodash"); rec.Code != http.StatusOK {
			t.Fatalf("mirror index: %d", rec.Code)
		}
		e.upstream.setStatus("lodash", http.StatusInternalServerError)
		rec := publishTo(t, router, hostedSlug, "lodash", "1.0.0")
		if detail := requireCargoError(t, rec, http.StatusConflict); !strings.Contains(detail, "cache holds a record") {
			t.Fatalf("name with a cached index: %s", detail)
		}

		// A crate the mirror cached earlier.
		e.recordCachedCrate(t, "chalk")
		e.upstream.setStatus("chalk", http.StatusServiceUnavailable)
		if detail := requireCargoError(t, publishTo(t, router, hostedSlug, "chalk", "1.0.0"), http.StatusConflict); !strings.Contains(detail, "cache holds a record") {
			t.Fatalf("name with a cached crate: %s", detail)
		}
		if everHostedHas(t, e, "lodash") || everHostedHas(t, e, "chalk") {
			t.Fatal("a refused publish was recorded")
		}

		// No record, any failure: fail open with an audited warning. 500,
		// 403 and a timeout are all "unreachable".
		for name, setup := range map[string]func(){
			"mystery-500":  func() { e.upstream.setStatus("mystery-500", http.StatusInternalServerError) },
			"mystery-403":  func() { e.upstream.setStatus("mystery-403", http.StatusForbidden) },
			"mystery-slow": func() { e.upstream.setDelay("mystery-slow", 5*time.Second) },
		} {
			setup()
			started := time.Now()
			if rec := publishTo(t, router, hostedSlug, name, "1.0.0"); rec.Code != http.StatusOK {
				t.Fatalf("%s: status = %d, body = %s", name, rec.Code, rec.Body.String())
			}
			if elapsed := time.Since(started); elapsed > 3*time.Second {
				t.Fatalf("%s: the publish waited %v for the upstream", name, elapsed)
			}
			if !everHostedHas(t, e, name) {
				t.Fatalf("%s: a publish that failed open must still be recorded", name)
			}
			var found bool
			for _, detail := range e.govEvents(audit.ActionGuardrailProbeUnavailable) {
				found = found || (strings.Contains(detail, name) && strings.Contains(detail, mirrorID))
			}
			if !found {
				t.Fatalf("%s: no audit warning naming the name and the failed upstream: %v", name, e.govEvents(audit.ActionGuardrailProbeUnavailable))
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
	e.upstream.setStatus("first", http.StatusTooManyRequests)

	mustPublishTo(t, router, hostedSlug, "first", "1.0.0")
	before := len(e.upstream.requests())
	mustPublishTo(t, router, hostedSlug, "second", "1.0.0")
	if after := len(e.upstream.requests()); after != before {
		t.Fatalf("the upstream was contacted %d more time(s) inside its backoff window", after-before)
	}
	if n := len(e.govEvents(audit.ActionGuardrailProbeUnavailable)); n != 2 {
		t.Fatalf("probe_unavailable warnings = %d, want 2", n)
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
	second.setPublic("only-second")
	e.addMirror("internal", second.URL)
	e.addMirror("alias", e.upstream.URL)
	// Another tenant's mirror is never asked.
	third := newFakeUpstream(t, &e.upstreamHits)
	third.setPublic("only-third")
	e.regs.add(registries.Registry{TenantID: "t2", Kind: registries.KindMirror, Slug: "elsewhere", DisplayName: "elsewhere", UpstreamURL: third.URL})

	rec := publishTo(t, router, hostedSlug, "only-second", "1.0.0")
	if detail := requireCargoError(t, rec, http.StatusConflict); !strings.Contains(detail, "internal") {
		t.Fatalf("name public on the second mirror: %s", detail)
	}
	if rec := publishTo(t, router, hostedSlug, "only-third", "1.0.0"); rec.Code != http.StatusOK {
		t.Fatalf("name public on another tenant's mirror: %d %s", rec.Code, rec.Body.String())
	}
	if len(third.requests()) != 0 {
		t.Fatal("another tenant's mirror was asked")
	}
	// Three mirrors share the default upstream: it was asked once.
	if got := e.upstream.hitsFor("/" + cargo.IndexPath("only-second")); got != 1 {
		t.Fatalf("shared upstream asked %d times for one name, want 1", got)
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
	alias := e.addMirror("alias", e.upstream.URL)
	e.regs.mu.Lock()
	e.regs.rows[len(e.regs.rows)-1].UpstreamCredentialID = "cred-2"
	e.regs.mu.Unlock()
	_ = alias

	mustPublishTo(t, router, hostedSlug, "needs-auth", "1.0.0")
	var seen []string
	for _, h := range e.upstream.requests() {
		seen = append(seen, h.Authorization)
	}
	slices.Sort(seen)
	// Two credentials, and two spellings of the name asked with each.
	if want := []string{"Bearer mirror-secret", "Bearer mirror-secret", "Bearer other-secret", "Bearer other-secret"}; !slices.Equal(seen, want) {
		t.Fatalf("probe requests carried %v, want %v", seen, want)
	}
}

// An administrator's override lets a public name through; the override says
// who set it and when, is audited, is per tenant and name, and can be
// removed.
func TestGuardrail_OverrideLetsAPublicNameThrough(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("requests", "numpy")
		override := func(token string) *httptest.ResponseRecorder {
			return e.apiCall(router, http.MethodPut, "/shadow-overrides", token, map[string]string{"ecosystem": "cargo", "name": "Requests"})
		}

		if rec := publishTo(t, router, hostedSlug, "requests", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("before the override: %d", rec.Code)
		}
		// Only registries:admin may set it.
		if rec := override("kurra_test"); rec.Code != http.StatusForbidden {
			t.Fatalf("override as a publisher: %d, want 403", rec.Code)
		}
		rec := override(tokenAdmin)
		var o reservations.Override
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &o) != nil || o.Name != "requests" || o.OverrideBy == "" || o.OverrideAt.IsZero() {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		events := e.auditEvents(audit.ActionShadowOverrideSet)
		if len(events) != 1 || !strings.Contains(events[0].Detail, `name="requests"`) || events[0].Actor == "" {
			t.Fatalf("override audit = %+v", events)
		}

		probes := e.upstream.hitsFor("/" + cargo.IndexPath("requests"))
		mustPublishTo(t, router, hostedSlug, "requests", "1.0.0")
		if e.upstream.hitsFor("/"+cargo.IndexPath("requests")) != probes {
			t.Fatal("a name with an override was probed")
		}
		// The override is per name, and the name is recorded once it is
		// published: the mirrors refuse it from then on.
		if rec := publishTo(t, router, hostedSlug, "numpy", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("another public name: %d", rec.Code)
		}
		if rec := e.mirrorIndex(router, "requests"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror after an overridden publish: %d", rec.Code)
		}

		// Listing and removing it; the removal is audited.
		list := e.apiCall(router, http.MethodGet, "/shadow-overrides?ecosystem=cargo", tokenAdmin, nil)
		if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"requests"`) {
			t.Fatalf("list: %d %s", list.Code, list.Body.String())
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=cargo&name=requests", tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("remove: %d", rec.Code)
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=cargo&name=requests", tokenAdmin, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("second remove: %d", rec.Code)
		}
		if len(e.auditEvents(audit.ActionShadowOverrideRemove)) != 1 {
			t.Fatal("the removal was not audited")
		}
	})
}

// Reservations: globs only warn; an exact public name is refused unless the
// request carries the override, which is then recorded and covers later
// publishes.
func TestGuardrail_ReservationsWarnOrRefuse(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regID := e.hosted
		e.upstream.setPublic("left-pad", "express")
		e.upstream.setStatus("flaky", http.StatusInternalServerError)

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

		// A glob: a warning, no refusal, and no probe.
		code, res := reserve("acme-*", nil)
		if code != http.StatusCreated || len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnPublicPrefix || res.Warnings[0].Name != "acme-*" {
			t.Fatalf("reserve acme-*: %d %+v", code, res)
		}
		if n := len(e.auditEvents(audit.ActionGuardrailPublicPrefix)); n != 1 {
			t.Fatalf("prefix warnings audited = %d, want 1", n)
		}
		if len(e.upstream.requests()) != 0 {
			t.Fatalf("a glob reservation probed the upstream: %+v", e.upstream.requests())
		}

		// An exact public name is refused, in any spelling.
		rec := e.reserveOn(router, regID, "Left_Pad", nil)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), e.namespace.mirror.Slug) || !strings.Contains(rec.Body.String(), string(rbac.PermissionRegistriesAdmin)) {
			t.Fatalf("exact public name: %d %s", rec.Code, rec.Body.String())
		}
		if e.upstream.hitsFor("/"+cargo.IndexPath("left-pad")) != 1 {
			t.Fatalf("probe paths: %+v", e.upstream.requests())
		}
		// An unknown name goes through without a warning; one the probe could
		// not check goes through with one.
		if code, res := reserve("brand-new", nil); code != http.StatusCreated || len(res.Warnings) != 0 {
			t.Fatalf("brand-new: %d %+v", code, res)
		}
		if code, res := reserve("flaky", nil); code != http.StatusCreated || len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnProbeUnavailable {
			t.Fatalf("flaky: %d %+v", code, res)
		}

		// The override flag applies to one exact name.
		if code, _ := reserve("other-*", map[string]any{"shadow_public_override": true}); code != http.StatusUnprocessableEntity {
			t.Fatalf("override on a glob: %d, want 422", code)
		}
		if code, _ := reserve("left-pad", map[string]any{"shadow_public_override": true}); code != http.StatusCreated {
			t.Fatalf("override with a reservation: %d", code)
		}
		if ov, ok, _ := e.namespace.overrides.Get(t.Context(), e.tenant, ecosystem.Cargo, "left-pad"); !ok || ov.OverrideBy == "" {
			t.Fatalf("override not recorded: %+v %v", ov, ok)
		}
		if len(e.auditEvents(audit.ActionShadowOverrideSet)) != 1 {
			t.Fatal("the override was not audited")
		}

		// It covers later publishes of the name under strict mode.
		e.setStrict(t, regID, true)
		mustPublishTo(t, router, hostedSlug, "left-pad", "1.0.0")
		// A public name without an override is still refused at publish.
		e.setStrict(t, regID, false)
		if rec := publishTo(t, router, hostedSlug, "express", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("express: %d", rec.Code)
		}
	})
}

// A publish with a dependency taken from crates.io warns, in the response
// cargo prints, when the tenant's mirrors refuse that name because a hosted
// registry reserves or hosts it; the publish still succeeds.
func TestPublish_WarnsAboutDependenciesTheMirrorsRefuse(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		mustReserve(t, e, router, e.hosted, "reserved-dep")
		mustPublishTo(t, router, hostedSlug, "hosted-dep", "1.0.0")

		dep := func(name, registry string) map[string]any {
			d := map[string]any{"name": name, "version_req": "^1", "features": []any{}, "optional": false, "default_features": true, "target": nil, "kind": "normal"}
			if registry != "" {
				d["registry"] = registry
			} else {
				d["registry"] = nil
			}
			return d
		}
		const git, sparse = "https://github.com/rust-lang/crates.io-index", "sparse+https://index.crates.io/"
		warningsOf := func(name string, deps ...map[string]any) []string {
			t.Helper()
			m := meta(name, "1.0.0")
			m["deps"] = deps
			rec := publish(t, router, publishSpec{meta: m})
			requireStatus(t, rec, http.StatusOK)
			var body struct {
				Warnings struct {
					Other []string `json:"other"`
				} `json:"warnings"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("response %s: %v", rec.Body.String(), err)
			}
			return body.Warnings.Other
		}

		got := warningsOf("app-one", dep("reserved-dep", git), dep("Hosted_Dep", sparse), dep("serde", git), dep("hosted-dep", ""))
		if len(got) != 2 || !strings.Contains(got[0], `"reserved-dep"`) || !strings.Contains(got[1], `"Hosted_Dep"`) {
			t.Fatalf("warnings = %q, want one each for reserved-dep and Hosted_Dep only", got)
		}
		// Dependencies on the registry itself, an ordinary crates.io crate or
		// another registry are not reported.
		if got := warningsOf("app-two", dep("hosted-dep", ""), dep("serde", git), dep("hosted-dep", "https://other.example/index")); len(got) != 0 {
			t.Fatalf("warnings = %q, want none", got)
		}
		requireStatus(t, get(router, hostedURL+"/"+cargo.IndexPath("app-one"), "kurra_test"), http.StatusOK)
	})
}

// A hosted crate and its dependencies are spelled by the spellings test.
func TestProberSpellings(t *testing.T) {
	for name, want := range map[string][]string{
		"serde":     {"serde"},
		"foo-bar":   {"foo-bar", "foo_bar"},
		"Foo_Bar":   {"foo-bar", "foo_bar"},
		"a-b-c":     {"a-b-c", "a_b-c", "a-b_c", "a_b_c"},
		"a-b-c-d-e": {"a-b-c-d-e", "a_b_c_d_e"},
	} {
		if got := cargohosted.Spellings(name); !slices.Equal(got, want) {
			t.Errorf("spellings(%q) = %v, want %v", name, got, want)
		}
	}
}
