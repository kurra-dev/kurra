package composerhosted_test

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
	"github.com/kurra-dev/kurra/internal/composerhosted"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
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

func everHostedHas(t *testing.T, e *env, name string) bool {
	t.Helper()
	ok, err := e.namespace.everHosted.Has(t.Context(), e.tenant, ecosystem.Composer, name)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func hasPackage(t *testing.T, e *env, regID, name string) bool {
	t.Helper()
	vendor, pkg, _ := strings.Cut(name, "/")
	_, err := e.handler.Store.GetPackage(t.Context(), e.tenant, regID, vendor, pkg)
	if err != nil && !errors.Is(err, composerpackage.ErrNotFound) {
		t.Fatal(err)
	}
	return err == nil
}

// requireError requires the status and returns the message of the admin API's
// error envelope, which is what the client of the upload route sees.
func requireError(t *testing.T, rec *httptest.ResponseRecorder, want int) string {
	t.Helper()
	requireStatus(t, rec, want)
	msg := errorMessage(t, rec)
	if msg == "" {
		t.Fatalf("no error message in %q", rec.Body.String())
	}
	return msg
}

// uploadTo uploads version of name to a hosted registry.
func (e *env) uploadTo(t *testing.T, router http.Handler, regID, name, version string) *httptest.ResponseRecorder {
	t.Helper()
	return e.upload(t, router, regID, version, pkgZip(t, name))
}

func (e *env) mustUploadTo(t *testing.T, router http.Handler, regID, name, version string) {
	t.Helper()
	if rec := e.uploadTo(t, router, regID, name, version); rec.Code != http.StatusCreated {
		t.Fatalf("upload %s %s to %s: status = %d, body = %s", name, version, regID, rec.Code, rec.Body.String())
	}
}

// mirrorP2 reads name's provider document from the tenant's mirror.
func (e *env) mirrorP2(router http.Handler, name string) *httptest.ResponseRecorder {
	return get(router, composerPath(e.namespace.mirror.Slug, "p2/"+name+".json"), "kurra_test")
}

// mirrorDist downloads the dist of a public name through the tenant's mirror.
func (e *env) mirrorDist(router http.Handler, name string) *httptest.ResponseRecorder {
	return get(router, composerPath(e.namespace.mirror.Slug, "dists/"+name+"/"+publicReference+".zip"), "kurra_test")
}

// With strict mode on (the default of a hosted registry) an upload whose
// vendor no reservation of the registry covers is refused with 403 in the
// admin API's error envelope; a vendor reservation admits every package of the
// vendor and nothing next to it; with strict mode off everything is admitted.
func TestStrictMode_UploadNeedsACoveringReservation(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regID := e.hosted
		e.setStrict(t, regID, true)

		msg := requireError(t, e.uploadTo(t, router, regID, "acme/padlib", "1.0.0"), http.StatusForbidden)
		for _, want := range []string{`"acme"`, `"acme/padlib"`, "no reservation", "strict mode", string(rbac.PermissionRegistriesAdmin), "Nothing was uploaded"} {
			if !strings.Contains(msg, want) {
				t.Errorf("message %q does not mention %q", msg, want)
			}
		}
		if hasPackage(t, e, regID, "acme/padlib") || everHostedHas(t, e, "acme/padlib") {
			t.Fatal("a refused upload left a package or an ever-hosted record")
		}
		last := e.gov.last(t)
		if last.Kind != hosted.EventRefused || !strings.Contains(last.Detail, "status=403") || last.Name != "acme/padlib" {
			t.Fatalf("refusal event = %+v", last)
		}

		// A vendor admits all of its packages, and only that vendor.
		mustReserve(t, e, router, regID, "acme")
		e.mustUploadTo(t, router, regID, "acme/padlib", "1.0.0")
		e.mustUploadTo(t, router, regID, "acme/other", "1.0.0")
		for _, name := range []string{"acmecorp/padlib", "acme-labs/padlib", "other/acme"} {
			if rec := e.uploadTo(t, router, regID, name, "1.0.0"); rec.Code != http.StatusForbidden {
				t.Fatalf("%s is not covered by the vendor acme: status = %d", name, rec.Code)
			}
		}

		// Case is folded in the reservation: Beta covers beta/x.
		mustReserve(t, e, router, regID, "Beta")
		e.mustUploadTo(t, router, regID, "beta/thing", "1.0.0")
		if !everHostedHas(t, e, "beta/thing") || !hasPackage(t, e, regID, "beta/thing") {
			t.Fatal("the package was not stored and recorded")
		}

		// Another registry's reservations admit nothing here.
		other := e.newHosted(t, uniqueSlug("strict"))
		e.setStrict(t, other.ID, true)
		if rec := e.uploadTo(t, router, other.ID, "acme/gadget", "1.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("another registry's reservation admitted an upload: %d", rec.Code)
		}

		// Strict mode off: unreserved vendors upload.
		e.setStrict(t, regID, false)
		e.mustUploadTo(t, router, regID, "free/for-all", "1.0.0")
	})
}

// A glob is not a Composer reservation: the unit is the vendor.
func TestReservations_ComposerPatternsAreVendors(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		for _, pattern := range []string{"acme-*", "acme/widget", "*", "-acme"} {
			if rec := e.reserveOn(router, e.hosted, pattern, nil); rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("reserve %q: status = %d, want 422", pattern, rec.Code)
			}
		}
		mustReserve(t, e, router, e.hosted, "acme")
		// A vendor and a longer vendor sharing its characters do not overlap.
		mustReserve(t, e, router, e.second, "acme-labs")
		if rec := e.reserveOn(router, e.second, "ACME", nil); rec.Code != http.StatusConflict {
			t.Fatalf("the same vendor in another registry: %d, want 409", rec.Code)
		}
	})
}

// The names an upload records are the mirrors' deny list: after uploading
// acme/foo the tenant's mirror answers 403 for its provider documents and its
// dists (also when cached before), and still serves a package of the same
// vendor that was never hosted.
func TestEverHosted_UploadFeedsTheMirrorDenyList(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("acme/foo", "acme/bar")

		// Before: the mirror serves the public package and caches the dist.
		if rec := e.mirrorP2(router, "acme/foo"); rec.Code != http.StatusOK {
			t.Fatalf("mirror document before the upload: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.mirrorDist(router, "acme/foo"); rec.Code != http.StatusOK || rec.Body.String() != publicZipBytes {
			t.Fatalf("mirror dist before the upload: %d %s", rec.Code, rec.Body.String())
		}

		// The name is public, so uploading it needs the administrator's
		// override.
		if rec := e.uploadTo(t, router, e.hosted, "acme/foo", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("uploading a public name: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "composer", "name": "acme/foo"}); rec.Code != http.StatusOK {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		e.mustUploadTo(t, router, e.hosted, "acme/foo", "1.0.0")
		if rec := get(router, composerPath(hostedSlug, "p2/acme/foo.json"), "kurra_test"); rec.Code != http.StatusOK {
			t.Fatalf("the hosted registry itself must still serve it: %d", rec.Code)
		}

		if !everHostedHas(t, e, "acme/foo") {
			t.Fatal("the uploaded name is not in the ever-hosted record")
		}
		if everHostedHas(t, e, "acme/bar") {
			t.Fatal("a name that was not uploaded is in the record")
		}

		for name, rec := range map[string]*httptest.ResponseRecorder{
			"document":    e.mirrorP2(router, "acme/foo"),
			"cached dist": e.mirrorDist(router, "acme/foo"),
		} {
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved by a hosted registry") {
				t.Errorf("%s: status = %d, body = %q, want 403 saying why (cached content must not be served either)", name, rec.Code, rec.Body.String())
			}
		}
		// The record is per package, not per vendor.
		if rec := e.mirrorP2(router, "acme/bar"); rec.Code != http.StatusOK {
			t.Errorf("another package of the vendor: %d, want it relayed from the upstream", rec.Code)
		}
		if rec := e.mirrorP2(router, "nobody/here"); rec.Code != http.StatusNotFound {
			t.Errorf("an unrelated name: %d", rec.Code)
		}
	})
}

// A vendor reservation denies every package of the vendor on the tenant's
// mirrors, hosted or not, cached copies included.
func TestReservation_DeniesTheVendorOnMirrors(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("acme/foo", "acmecorp/foo")
		if rec := e.mirrorP2(router, "acme/foo"); rec.Code != http.StatusOK {
			t.Fatalf("before the reservation: %d", rec.Code)
		}
		mustReserve(t, e, router, e.hosted, "acme")
		if rec := e.mirrorP2(router, "acme/foo"); rec.Code != http.StatusForbidden {
			t.Fatalf("a reserved vendor on the mirror: %d, want 403", rec.Code)
		}
		if rec := e.mirrorP2(router, "acmecorp/foo"); rec.Code != http.StatusOK {
			t.Fatalf("a vendor sharing only a prefix: %d, want 200", rec.Code)
		}
	})
}

// An upload that fails leaves no recorded name: the record is written only
// once the version is ready.
func TestEverHosted_FailedUploadRecordsNothing(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		// A version removed earlier cannot be uploaded again.
		e.tombstone("fresh/thing", "9.9.9")
		requireError(t, e.uploadTo(t, router, e.hosted, "fresh/thing", "9.9.9"), http.StatusConflict)
		// A zip that is not a package.
		requireError(t, e.upload(t, router, e.hosted, "1.0.0", []byte("not a zip")), http.StatusBadRequest)
		if everHostedHas(t, e, "fresh/thing") || hasPackage(t, e, e.hosted, "fresh/thing") {
			t.Fatal("a failed upload left a record or a package")
		}

		e.mustUploadTo(t, router, e.hosted, "fresh/thing", "1.0.0")
		if !everHostedHas(t, e, "fresh/thing") {
			t.Fatal("the successful upload did not record the name")
		}
		// A duplicate changes nothing and is still refused.
		requireError(t, e.uploadTo(t, router, e.hosted, "fresh/thing", "1.0.0"), http.StatusConflict)
	})
}

// Recording is retried; if it keeps failing the upload stands, the failure is
// audited, and the next upload of the name, a duplicate included, records it.
func TestEverHosted_RecordingIsRetriedAndRepeatedByLaterUploads(t *testing.T) {
	defer composerhosted.SetEverHostedRetry(3, time.Millisecond)()
	e := newEnv(t)
	n := e.enableNamespace(t)
	router := e.router()
	eh := n.fakeEverHosted

	eh.Fail = 2
	e.mustUploadTo(t, router, e.hosted, "flaky/one", "1.0.0")
	if !everHostedHas(t, e, "flaky/one") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want recorded after 3", everHostedHas(t, e, "flaky/one"), eh.Calls)
	}

	eh.Fail, eh.Calls = 10, 0
	e.mustUploadTo(t, router, e.hosted, "flaky/two", "1.0.0")
	if everHostedHas(t, e, "flaky/two") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want 3 failed attempts", everHostedHas(t, e, "flaky/two"), eh.Calls)
	}
	if rec := get(router, composerPath(hostedSlug, "p2/flaky/two.json"), "kurra_test"); rec.Code != http.StatusOK {
		t.Fatal("the upload must stand when recording fails")
	}
	failed := e.govEvents(audit.ActionEverHostedRecordFailed)
	if len(failed) != 1 || !strings.Contains(failed[0], "unrecorded") {
		t.Fatalf("the failed recording was not audited: %v", failed)
	}

	// The record heals with a re-run of the same upload, as a CI retry sends;
	// the re-run itself is still the usual 409.
	eh.Fail = 0
	requireError(t, e.uploadTo(t, router, e.hosted, "flaky/two", "1.0.0"), http.StatusConflict)
	if !everHostedHas(t, e, "flaky/two") {
		t.Fatal("the re-run did not record the name")
	}
}

// Concurrent first uploads of one name record it once.
func TestEverHosted_ConcurrentFirstUploadsRecordOnce(t *testing.T) {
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
				codes[i] = e.uploadTo(t, router, e.hosted, "race/runner", fmt.Sprintf("1.0.%d", i)).Code
			}()
		}
		close(start)
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusCreated {
				t.Fatalf("uploader %d: status = %d", i, code)
			}
		}
		page, err := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{Ecosystem: ecosystem.Composer})
		if err != nil || len(page.Records) != 1 || page.Records[0].Name != "race/runner" || page.Records[0].FirstRegistryID != e.hosted {
			t.Fatalf("ever-hosted records = %+v, %v; want exactly race/runner", page.Records, err)
		}
		if fake := e.namespace.fakeEverHosted; fake != nil && fake.Created != 1 {
			t.Fatalf("the fake created the record %d times", fake.Created)
		}
	})
}

// removeAndPurge removes and purges a package of the main hosted registry.
func (e *env) removeAndPurge(t *testing.T, name string) {
	t.Helper()
	e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": name})
	e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, adminBody{"package": name})
}

// The same name in two hosted registries of one tenant: the record does not
// block the second registry and holds the name once, against the registry that
// uploaded it first. A reservation that would cover a vendor another hosted
// registry holds a package of is refused until that package is purged.
func TestCrossRegistry_SameNameAndReservations(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regA := e.second
		b := e.newHosted(t, uniqueSlug("third"))

		e.mustUploadTo(t, router, regA, "shared/pkg", "1.0.0")
		e.mustUploadTo(t, router, b.ID, "shared/pkg", "2.0.0")
		e.mustUploadTo(t, router, e.hosted, "acme/gadget", "1.0.0")
		page, _ := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{})
		recorded := map[string]string{}
		for _, r := range page.Records {
			recorded[r.Name] = r.FirstRegistryID
		}
		if len(recorded) != 2 || recorded["shared/pkg"] != regA || recorded["acme/gadget"] != e.hosted {
			t.Fatalf("ever-hosted record = %v, want shared/pkg (first registry A) and acme/gadget (the main registry)", recorded)
		}

		// Registry A cannot reserve the vendor of a package another registry
		// holds, in any letter case.
		for _, pattern := range []string{"acme", "Acme"} {
			rec := e.reserveOn(router, regA, pattern, nil)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "acme/gadget") || !strings.Contains(rec.Body.String(), e.hosted) {
				t.Fatalf("reserve %q on A: status = %d, body = %s", pattern, rec.Code, rec.Body.String())
			}
		}
		e.mustUploadTo(t, router, regA, "only/a", "1.0.0")
		mustReserve(t, e, router, regA, "only")

		// Once the package is removed and purged it no longer holds its vendor.
		e.removeAndPurge(t, "acme/gadget")
		mustReserve(t, e, router, regA, "acme")
	})
}

// Uploading a name a mirror's upstream serves is refused with a 409 that names
// the mirror and the override needed; a name the upstream does not have goes
// through; a name already in the ever-hosted record is not probed again.
func TestGuardrail_UploadOfAPublicNameIsRefused(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("monolog/monolog")
		regID := e.hosted

		msg := requireError(t, e.uploadTo(t, router, regID, "monolog/monolog", "1.0.0"), http.StatusConflict)
		for _, want := range []string{`"monolog/monolog"`, e.namespace.mirror.Slug, string(rbac.PermissionRegistriesAdmin), "shadow_public_override", "Nothing was uploaded"} {
			if !strings.Contains(msg, want) {
				t.Errorf("message %q does not mention %q", msg, want)
			}
		}
		if hasPackage(t, e, regID, "monolog/monolog") || everHostedHas(t, e, "monolog/monolog") {
			t.Fatal("a refused upload left a package or a record")
		}
		hits := e.upstream.requests()
		if len(hits) != 1 || hits[0].Path != "/p2/monolog/monolog.json" {
			t.Fatalf("probe requests = %+v, want one provider document GET", hits)
		}
		if ev := e.gov.last(t); ev.Kind != hosted.EventRefused || !strings.Contains(ev.Detail, "status=409") {
			t.Fatalf("refusal event = %+v", ev)
		}

		// A name the upstream does not have is uploaded, then recorded and
		// never probed again, even once the upstream starts serving it.
		e.mustUploadTo(t, router, regID, "private/thing", "1.0.0")
		before := len(e.upstream.requests())
		e.upstream.setPublic("private/thing")
		e.mustUploadTo(t, router, regID, "private/thing", "1.1.0")
		if after := len(e.upstream.requests()); after != before {
			t.Fatalf("private/thing was probed %d more time(s) after it was recorded", after-before)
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

		// A provider document the mirror fetched earlier.
		e.upstream.setPublic("lodash/lodash")
		if rec := e.mirrorP2(router, "lodash/lodash"); rec.Code != http.StatusOK {
			t.Fatalf("mirror document: %d", rec.Code)
		}
		e.upstream.setStatus("lodash/lodash", http.StatusInternalServerError)
		if msg := requireError(t, e.uploadTo(t, router, e.hosted, "lodash/lodash", "1.0.0"), http.StatusConflict); !strings.Contains(msg, "cache holds a record") {
			t.Fatalf("name with a cached document: %s", msg)
		}

		// A dist the mirror cached earlier.
		e.recordCachedDist(t, "chalk/chalk")
		e.upstream.setStatus("chalk/chalk", http.StatusServiceUnavailable)
		if msg := requireError(t, e.uploadTo(t, router, e.hosted, "chalk/chalk", "1.0.0"), http.StatusConflict); !strings.Contains(msg, "cache holds a record") {
			t.Fatalf("name with a cached dist: %s", msg)
		}
		if everHostedHas(t, e, "lodash/lodash") || everHostedHas(t, e, "chalk/chalk") {
			t.Fatal("a refused upload was recorded")
		}

		// A cached dist of another package that only shares the name's
		// leading characters is no record.
		e.recordCachedDist(t, "ink/ink-extra")
		e.upstream.setStatus("ink/ink", http.StatusServiceUnavailable)
		e.mustUploadTo(t, router, e.hosted, "ink/ink", "1.0.0")

		// No record, any failure: fail open with an audited warning. 500, 403
		// and a timeout are all "unreachable".
		for name, setup := range map[string]func(){
			"mystery/five-hundred": func() { e.upstream.setStatus("mystery/five-hundred", http.StatusInternalServerError) },
			"mystery/forbidden":    func() { e.upstream.setStatus("mystery/forbidden", http.StatusForbidden) },
			"mystery/slow":         func() { e.upstream.setDelay("mystery/slow", 5*time.Second) },
		} {
			setup()
			started := time.Now()
			if rec := e.uploadTo(t, router, e.hosted, name, "1.0.0"); rec.Code != http.StatusCreated {
				t.Fatalf("%s: status = %d, body = %s", name, rec.Code, rec.Body.String())
			}
			if elapsed := time.Since(started); elapsed > 3*time.Second {
				t.Fatalf("%s: the upload waited %v for the upstream", name, elapsed)
			}
			if !everHostedHas(t, e, name) {
				t.Fatalf("%s: an upload that failed open must still be recorded", name)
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
	e.upstream.setStatus("slow/first", http.StatusTooManyRequests)

	e.mustUploadTo(t, router, e.hosted, "slow/first", "1.0.0")
	before := len(e.upstream.requests())
	e.mustUploadTo(t, router, e.hosted, "slow/second", "1.0.0")
	if after := len(e.upstream.requests()); after != before {
		t.Fatalf("the upstream was contacted %d more time(s) inside its backoff window", after-before)
	}
	if n := len(e.govEvents(audit.ActionGuardrailProbeUnavailable)); n != 2 {
		t.Fatalf("probe_unavailable warnings = %d, want 2", n)
	}
}

// The probe uses each mirror's own upstream; mirrors sharing an upstream are
// asked once, and every mirror of the tenant is asked, no other tenant's.
func TestGuardrail_AsksEveryMirrorWithItsOwnUpstream(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	router := e.router()
	second := newFakeUpstream(t, &e.upstreamHits)
	second.setPublic("only/second")
	e.addMirror("internal", second.URL)
	e.addMirror("alias", e.upstream.URL)
	// Another tenant's mirror is never asked.
	third := newFakeUpstream(t, &e.upstreamHits)
	third.setPublic("only/third")
	e.regs.add(registries.Registry{ID: newRegistryID(), TenantID: "t2", Kind: registries.KindMirror, Slug: "elsewhere", DisplayName: "elsewhere", UpstreamURL: third.URL})

	if msg := requireError(t, e.uploadTo(t, router, e.hosted, "only/second", "1.0.0"), http.StatusConflict); !strings.Contains(msg, "internal") {
		t.Fatalf("name public on the second mirror: %s", msg)
	}
	if rec := e.uploadTo(t, router, e.hosted, "only/third", "1.0.0"); rec.Code != http.StatusCreated {
		t.Fatalf("name public on another tenant's mirror: %d %s", rec.Code, rec.Body.String())
	}
	if len(third.requests()) != 0 {
		t.Fatal("another tenant's mirror was asked")
	}
	// Three mirrors share the default upstream: it was asked once.
	if got := e.upstream.hitsFor("/p2/only/second.json"); got != 1 {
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
	e.addMirror("alias", e.upstream.URL)
	e.regs.mu.Lock()
	e.regs.rows[len(e.regs.rows)-1].UpstreamCredentialID = "cred-2"
	e.regs.mu.Unlock()

	e.mustUploadTo(t, router, e.hosted, "needs/auth", "1.0.0")
	var seen []string
	for _, h := range e.upstream.requests() {
		seen = append(seen, h.Authorization)
	}
	slices.Sort(seen)
	if want := []string{"Bearer mirror-secret", "Bearer other-secret"}; !slices.Equal(seen, want) {
		t.Fatalf("probe requests carried %v, want %v", seen, want)
	}
}

// An administrator's override lets a public name through; the override says
// who set it and when, is audited, is per tenant and name, and can be removed.
func TestGuardrail_OverrideLetsAPublicNameThrough(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("guzzle/http", "symfony/console")
		override := func(token string) *httptest.ResponseRecorder {
			return e.apiCall(router, http.MethodPut, "/shadow-overrides", token, map[string]string{"ecosystem": "composer", "name": "Guzzle/HTTP"})
		}

		if rec := e.uploadTo(t, router, e.hosted, "guzzle/http", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("before the override: %d", rec.Code)
		}
		// Only registries:admin may set it.
		if rec := override("kurra_test"); rec.Code != http.StatusForbidden {
			t.Fatalf("override as a publisher: %d, want 403", rec.Code)
		}
		rec := override(tokenAdmin)
		var o reservations.Override
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &o) != nil || o.Name != "guzzle/http" || o.OverrideBy == "" || o.OverrideAt.IsZero() {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		events := e.auditEvents(audit.ActionShadowOverrideSet)
		if len(events) != 1 || !strings.Contains(events[0].Detail, `name="guzzle/http"`) || events[0].Actor == "" {
			t.Fatalf("override audit = %+v", events)
		}
		// A name that is not vendor/name cannot carry an override.
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "composer", "name": "guzzle"}); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("override of a bare vendor: %d, want 422", rec.Code)
		}

		probes := e.upstream.hitsFor("/p2/guzzle/http.json")
		e.mustUploadTo(t, router, e.hosted, "guzzle/http", "1.0.0")
		if e.upstream.hitsFor("/p2/guzzle/http.json") != probes {
			t.Fatal("a name with an override was probed")
		}
		// The override is per name, and the name is recorded once it is
		// uploaded: the mirrors refuse it from then on.
		if rec := e.uploadTo(t, router, e.hosted, "symfony/console", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("another public name: %d", rec.Code)
		}
		if rec := e.mirrorP2(router, "guzzle/http"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror after an overridden upload: %d", rec.Code)
		}

		// Listing and removing it; the removal is audited.
		list := e.apiCall(router, http.MethodGet, "/shadow-overrides?ecosystem=composer", tokenAdmin, nil)
		if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"guzzle/http"`) {
			t.Fatalf("list: %d %s", list.Code, list.Body.String())
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=composer&name=guzzle/http", tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("remove: %d", rec.Code)
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=composer&name=guzzle/http", tokenAdmin, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("second remove: %d", rec.Code)
		}
		if len(e.auditEvents(audit.ActionShadowOverrideRemove)) != 1 {
			t.Fatal("the removal was not audited")
		}
	})
}

// A vendor reservation only warns: it names no package a mirror's upstream
// could be asked about, so the upstream is never probed, the warning is
// audited, and the exact-name override flag is refused.
func TestGuardrail_VendorReservationOnlyWarns(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("acme/known")

		type result struct {
			Warnings []reservations.Warning `json:"warnings"`
		}
		rec := e.reserveOn(router, e.hosted, "acme", nil)
		var res result
		_ = json.Unmarshal(rec.Body.Bytes(), &res)
		if rec.Code != http.StatusCreated || len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnPublicPrefix || res.Warnings[0].Name != "acme" {
			t.Fatalf("reserve acme: %d %s", rec.Code, rec.Body.String())
		}
		if n := len(e.auditEvents(audit.ActionGuardrailPublicPrefix)); n != 1 {
			t.Fatalf("prefix warnings audited = %d, want 1", n)
		}
		if len(e.upstream.requests()) != 0 {
			t.Fatalf("a vendor reservation probed the upstream: %+v", e.upstream.requests())
		}
		if rec := e.reserveOn(router, e.second, "other", map[string]any{"shadow_public_override": true}); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("override on a vendor: %d, want 422", rec.Code)
		}
	})
}

// The prober's single probe is the package's provider document, with nothing
// else asked of the upstream.
func TestProber_AsksOnlyTheProviderDocument(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	e.upstream.setPublic("a/b")
	res, err := e.namespace.prober.Probe(t.Context(), "org1", "t1", ecosystem.Composer, "a/b")
	if err != nil || res.Outcome != reservations.ProbePublic || len(res.Found) != 1 || res.FromCache {
		t.Fatalf("probe = %+v, %v", res, err)
	}
	res, err = e.namespace.prober.Probe(t.Context(), "org1", "t1", ecosystem.Composer, "a/missing")
	if err != nil || res.Outcome != reservations.ProbeNotPublic {
		t.Fatalf("probe of a missing name = %+v, %v", res, err)
	}
	paths := map[string]bool{}
	for _, h := range e.upstream.requests() {
		paths[h.Path] = true
	}
	if len(paths) != 2 || !paths["/p2/a/b.json"] || !paths["/p2/a/missing.json"] {
		t.Fatalf("probe paths = %v", paths)
	}
}
