package pypihosted_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pypihosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

const jsonIndex = "application/vnd.pypi.simple.v1+json"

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
	ok, err := e.namespace.everHosted.Has(t.Context(), e.tenant, ecosystem.PyPI, name)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func hasProject(t *testing.T, e *env, regID, name string) bool {
	t.Helper()
	_, err := e.handler.Store.GetPackage(t.Context(), e.tenant, regID, name)
	return err == nil
}

// uploadTo uploads the sdist of name 1.0.0 (or version) to a hosted registry.
func uploadTo(router http.Handler, t *testing.T, slug, name, version string) *httptest.ResponseRecorder {
	t.Helper()
	return upload(t, router, uploadSpec{slug: slug, name: name, version: version})
}

func mustUploadTo(t *testing.T, router http.Handler, slug, name, version string) {
	t.Helper()
	if rec := uploadTo(router, t, slug, name, version); rec.Code != http.StatusOK {
		t.Fatalf("upload %s %s to %s: status = %d, body = %s", name, version, slug, rec.Code, rec.Body.String())
	}
}

// mirrorGet reads a path of the tenant's mirror.
func (e *env) mirrorGet(router http.Handler, path string) *httptest.ResponseRecorder {
	return doRequest(router, http.MethodGet, "/pypi/"+e.namespace.mirror.Slug+path, "kurra_test", jsonIndex)
}

// With strict mode on (the default of a hosted registry) an upload whose name
// no reservation of the registry covers is refused with 403 and a plain-text
// body twine prints; exact and glob reservations admit what they cover, names
// compare in their PEP 503 normal form; with strict mode off everything is
// admitted.
func TestStrictMode_UploadNeedsACoveringReservation(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regID := e.hosted
		e.setStrict(t, regID, true)

		rec := uploadTo(router, t, hostedSlug, "padlib", "1.0.0")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("unreserved name: status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("Content-Type = %q, want plain text", ct)
		}
		for _, want := range []string{`"padlib"`, "No reservation", "strict mode", string(rbac.PermissionRegistriesAdmin), "Nothing was uploaded"} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("body %q does not mention %q", rec.Body.String(), want)
			}
		}
		if hasProject(t, e, regID, "padlib") || everHostedHas(t, e, "padlib") {
			t.Fatal("a refused upload left a project or an ever-hosted record")
		}
		if got := e.govEvents(""); len(got) == 0 {
			t.Fatal("the refusal was not reported")
		}
		if ev := e.namespace.gov.last(); ev.Kind != "refused" || !strings.Contains(ev.Detail, "status=403") || ev.Name != "padlib" {
			t.Fatalf("refusal event = %+v", ev)
		}

		// An exact name admits it, and only it.
		mustReserve(t, e, router, regID, "padlib")
		mustUploadTo(t, router, hostedSlug, "padlib", "1.0.0")
		if rec := uploadTo(router, t, hostedSlug, "padlib-extra", "1.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("name next to an exact reservation: %d", rec.Code)
		}

		// A glob admits what it matches.
		mustReserve(t, e, router, regID, "acme-*")
		mustUploadTo(t, router, hostedSlug, "acme-tools", "1.0.0")
		for _, name := range []string{"acme", "acmetools", "tools-acme"} {
			if rec := uploadTo(router, t, hostedSlug, name, "1.0.0"); rec.Code != http.StatusForbidden {
				t.Fatalf("%q is not covered by acme-*: status = %d", name, rec.Code)
			}
		}

		// Normalisation: a reservation spelled one way covers every PEP 503
		// spelling of the name, in the form and in the filename.
		mustReserve(t, e, router, regID, "Foo_Bar")
		if rec := upload(t, router, uploadSpec{slug: hostedSlug, name: "foo.bar", filename: "foo.bar-1.0.0.tar.gz"}); rec.Code != http.StatusOK {
			t.Fatalf("foo.bar under a Foo_Bar reservation: %d %s", rec.Code, rec.Body.String())
		}
		if !everHostedHas(t, e, "foo-bar") || !hasProject(t, e, regID, "foo-bar") {
			t.Fatal("the normalized name was not stored and recorded")
		}
		if rec := upload(t, router, uploadSpec{slug: hostedSlug, name: "FOO__BAR", version: "2.0.0", filename: "foo__bar-2.0.0.tar.gz"}); rec.Code != http.StatusOK {
			t.Fatalf("FOO__BAR under a Foo_Bar reservation: %d %s", rec.Code, rec.Body.String())
		}

		// Another registry's reservations admit nothing here.
		other := e.newHosted(t, uniqueSlug("strict"))
		e.setStrict(t, other.ID, true)
		if rec := uploadTo(router, t, other.Slug, "acme-gadget", "1.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("another registry's reservation admitted an upload: %d", rec.Code)
		}

		// Strict mode off: unreserved names upload.
		e.setStrict(t, regID, false)
		mustUploadTo(t, router, hostedSlug, "free-for-all", "1.0.0")
	})
}

// The names an upload records are the mirrors' deny list: after uploading foo
// the tenant's mirror answers 403 for its index, its files (also when cached
// before) and its metadata, spelled however the client likes.
func TestEverHosted_UploadFeedsTheMirrorDenyList(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("foo")

		// Before: the mirror serves the public foo and caches a file.
		rec := e.mirrorGet(router, "/simple/foo/")
		if rec.Code != http.StatusOK {
			t.Fatalf("mirror index before the upload: %d %s", rec.Code, rec.Body.String())
		}
		var index struct {
			Files []struct {
				URL string `json:"url"`
			} `json:"files"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &index); err != nil || len(index.Files) != 1 {
			t.Fatalf("mirror index = %s (%v)", rec.Body.String(), err)
		}
		fileRoute := strings.TrimPrefix(index.Files[0].URL, publicBase)
		if rec := doRequest(router, http.MethodGet, fileRoute, "kurra_test", ""); rec.Code != http.StatusOK || rec.Body.String() != "public-file-bytes" {
			t.Fatalf("mirror file before the upload: %d %s", rec.Code, rec.Body.String())
		}

		// The name is public, so uploading it needs the administrator's
		// override.
		if rec := uploadTo(router, t, hostedSlug, "foo", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("uploading a public name: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "pypi", "name": "foo"}); rec.Code != http.StatusOK {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		mustUploadTo(t, router, hostedSlug, "foo", "1.0.0")
		mustUploadTo(t, router, hostedSlug, "Foo-Wheel_Thing", "1.0.0")

		if !everHostedHas(t, e, "foo") || !everHostedHas(t, e, "foo-wheel-thing") {
			t.Fatal("the uploaded names are not in the ever-hosted record")
		}
		if everHostedHas(t, e, "bar") {
			t.Fatal("a name that was not uploaded is in the record")
		}

		for _, path := range []string{
			"/simple/foo/",
			"/files/foo/" + strings.SplitN(strings.TrimPrefix(fileRoute, "/pypi/"+e.namespace.mirror.Slug+"/files/foo/"), "?", 2)[0],
			"/simple/foo-wheel-thing/",
		} {
			rec := e.mirrorGet(router, path)
			if path == "/simple/foo/" || strings.HasPrefix(path, "/simple/") {
				if rec.Code != http.StatusForbidden {
					t.Errorf("GET %s: status = %d, want 403", path, rec.Code)
				}
				continue
			}
			if rec.Code != http.StatusForbidden {
				t.Errorf("GET %s: status = %d, want 403 (cached content must not be served either)", path, rec.Code)
			}
		}
		for _, path := range []string{fileRoute, fileRoute + ".metadata"} {
			if rec := doRequest(router, http.MethodGet, path, "kurra_test", ""); rec.Code != http.StatusForbidden {
				t.Errorf("GET %s: status = %d, want 403", path, rec.Code)
			} else if !strings.Contains(rec.Body.String(), "reserved by a hosted registry") {
				t.Errorf("GET %s: body %q does not say why", path, rec.Body.String())
			}
		}
		if rec := e.mirrorGet(router, "/simple/bar/"); rec.Code != http.StatusNotFound {
			t.Errorf("an unrelated name is relayed from the upstream: %d", rec.Code)
		}
	})
}

// An upload that fails leaves no recorded name: the record is written only
// once the file is ready.
func TestEverHosted_FailedUploadRecordsNothing(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		rec := upload(t, router, uploadSpec{slug: hostedSlug, name: "fresh", edit: func(f map[string]string) { f["sha256_digest"] = strings.Repeat("0", 64) }})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("upload with a wrong digest: %d %s", rec.Code, rec.Body.String())
		}
		if everHostedHas(t, e, "fresh") || hasProject(t, e, e.hosted, "fresh") {
			t.Fatal("a failed upload left a record or a project")
		}
		mustUploadTo(t, router, hostedSlug, "fresh", "1.0.0")
		if !everHostedHas(t, e, "fresh") {
			t.Fatal("the successful upload did not record the name")
		}
		// A duplicate changes nothing and is still a success.
		mustUploadTo(t, router, hostedSlug, "fresh", "1.0.0")
	})
}

// Recording is retried; if it keeps failing the upload stands, the failure is
// audited, and the next upload of the name, an identical re-run included,
// records it.
func TestEverHosted_RecordingIsRetriedAndRepeatedByLaterUploads(t *testing.T) {
	defer pypihosted.SetEverHostedRetry(3, time.Millisecond)()
	e := newEnv(t)
	n := e.enableNamespace(t)
	router := e.router()
	eh := n.fakeEverHosted

	eh.Fail = 2
	mustUploadTo(t, router, hostedSlug, "flaky", "1.0.0")
	if !everHostedHas(t, e, "flaky") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want recorded after 3", everHostedHas(t, e, "flaky"), eh.Calls)
	}

	eh.Fail, eh.Calls = 10, 0
	mustUploadTo(t, router, hostedSlug, "flaky-two", "1.0.0")
	if everHostedHas(t, e, "flaky-two") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want 3 failed attempts", everHostedHas(t, e, "flaky-two"), eh.Calls)
	}
	if rec := get(router, "/pypi/main/files/flaky-two/flaky-two-1.0.0.tar.gz", "kurra_test"); rec.Code != http.StatusOK {
		t.Fatal("the upload must stand when recording fails")
	}
	failed := e.govEvents(audit.ActionEverHostedRecordFailed)
	if len(failed) != 1 || !strings.Contains(failed[0], "unrecorded") {
		t.Fatalf("the failed recording was not audited: %v", failed)
	}

	// The record heals with an identical re-run, as a CI retry sends.
	eh.Fail = 0
	mustUploadTo(t, router, hostedSlug, "flaky-two", "1.0.0")
	if !everHostedHas(t, e, "flaky-two") {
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
				codes[i] = uploadTo(router, t, hostedSlug, "racer", fmt.Sprintf("1.0.%d", i)).Code
			}()
		}
		close(start)
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusOK {
				t.Fatalf("uploader %d: status = %d", i, code)
			}
		}
		page, err := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{Ecosystem: ecosystem.PyPI})
		if err != nil || len(page.Records) != 1 || page.Records[0].Name != "racer" || page.Records[0].FirstRegistryID != e.hosted {
			t.Fatalf("ever-hosted records = %+v, %v; want exactly racer", page.Records, err)
		}
		if fake := e.namespace.fakeEverHosted; fake != nil && fake.Created != 1 {
			t.Fatalf("the fake created the record %d times", fake.Created)
		}
	})
}

// The same name in two hosted registries of one tenant: the record does not
// block the second registry and holds the name once, against the registry
// that uploaded it first. A reservation that would cover a name another
// hosted registry holds is refused until that name is purged.
func TestCrossRegistry_SameNameAndReservations(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regA := e.hosted
		b := e.newHosted(t, uniqueSlug("second"))

		mustUploadTo(t, router, hostedSlug, "shared", "1.0.0")
		mustUploadTo(t, router, b.Slug, "Shared", "2.0.0")
		mustUploadTo(t, router, b.Slug, "acme-gadget", "1.0.0")
		page, _ := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{})
		recorded := map[string]string{}
		for _, r := range page.Records {
			recorded[r.Name] = r.FirstRegistryID
		}
		if len(recorded) != 2 || recorded["shared"] != regA || recorded["acme-gadget"] != b.ID {
			t.Fatalf("ever-hosted record = %v, want shared (first registry A) and acme-gadget (B)", recorded)
		}

		// Registry A cannot reserve what B holds: an exact name in any
		// spelling, or a glob with a project of B under it.
		for _, pattern := range []string{"acme-gadget", "Acme_Gadget", "acme-*"} {
			rec := e.reserveOn(router, regA, pattern, nil)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "acme-gadget") || !strings.Contains(rec.Body.String(), b.ID) {
				t.Fatalf("reserve %q on A: status = %d, body = %s", pattern, rec.Code, rec.Body.String())
			}
		}
		if rec := e.reserveOn(router, regA, "shared", nil); rec.Code != http.StatusConflict {
			t.Fatalf("reserve shared on A: %d", rec.Code)
		}
		mustUploadTo(t, router, hostedSlug, "only-a", "1.0.0")
		mustReserve(t, e, router, regA, "only-a")

		// Once B's project is removed and purged it no longer holds its name.
		pkg := "/api/v1/tenants/" + e.tenant + "/registries/" + b.ID + "/pypi-packages/acme-gadget"
		for _, step := range []struct{ method, path string }{{http.MethodDelete, pkg}, {http.MethodPost, pkg + "/purge"}} {
			req := httptest.NewRequest(step.method, step.path, nil)
			req.Header.Set("Authorization", "Bearer "+tokenAdmin)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code >= 300 {
				t.Fatalf("%s %s: %d %s", step.method, step.path, rec.Code, rec.Body.String())
			}
		}
		mustReserve(t, e, router, regA, "acme-*")
	})
}

// Uploading a name a mirror's upstream serves is refused with a 409 that
// names the mirror and the override needed; a name the upstream does not have
// goes through; a name already in the ever-hosted record is not probed again.
func TestGuardrail_UploadOfAPublicNameIsRefused(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("requests", "foo-bar")
		regID := e.hosted

		rec := uploadTo(router, t, hostedSlug, "requests", "1.0.0")
		if rec.Code != http.StatusConflict {
			t.Fatalf("public name: status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("Content-Type = %q, want plain text", ct)
		}
		for _, want := range []string{`"requests"`, e.namespace.mirror.Slug, string(rbac.PermissionRegistriesAdmin), "shadow_public_override", "Nothing was uploaded"} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("body %q does not mention %q", rec.Body.String(), want)
			}
		}
		if hasProject(t, e, regID, "requests") || everHostedHas(t, e, "requests") {
			t.Fatal("a refused upload left a project or a record")
		}
		hits := e.upstream.requests()
		if len(hits) != 1 || hits[0].Path != "/simple/requests/" || !strings.Contains(hits[0].Accept, "application/vnd.pypi.simple.v1+json") {
			t.Fatalf("probe requests = %+v, want one index GET with the JSON Accept", hits)
		}

		// The probe asks for the normalized name, whatever the spelling.
		if rec := upload(t, router, uploadSpec{slug: hostedSlug, name: "Foo_Bar", filename: "foo_bar-1.0.0.tar.gz"}); rec.Code != http.StatusConflict {
			t.Fatalf("Foo_Bar: %d %s", rec.Code, rec.Body.String())
		}
		if e.upstream.hitsFor("/simple/foo-bar/") != 1 {
			t.Fatalf("probe paths: %+v", e.upstream.requests())
		}

		// A name the upstream does not have is uploaded, then recorded and
		// never probed again, even once the upstream starts serving it, and
		// a second file of the release is not probed either.
		mustUploadTo(t, router, hostedSlug, "private-thing", "1.0.0")
		e.upstream.setPublic("private-thing")
		mustUploadTo(t, router, hostedSlug, "private-thing", "1.1.0")
		if rec := upload(t, router, uploadSpec{slug: hostedSlug, name: "private-thing", filetype: "bdist_wheel"}); rec.Code != http.StatusOK && rec.Code != http.StatusBadRequest {
			t.Fatalf("wheel: %d %s", rec.Code, rec.Body.String())
		}
		if n := e.upstream.hitsFor("/simple/private-thing/"); n != 1 {
			t.Fatalf("private-thing was probed %d times, want 1", n)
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

		// An index the mirror fetched earlier.
		e.upstream.setPublic("lodash")
		if rec := e.mirrorGet(router, "/simple/lodash/"); rec.Code != http.StatusOK {
			t.Fatalf("mirror index: %d", rec.Code)
		}
		e.upstream.setStatus("lodash", http.StatusInternalServerError)
		rec := uploadTo(router, t, hostedSlug, "lodash", "1.0.0")
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "cache holds a record") {
			t.Fatalf("name with a cached index: %d %s", rec.Code, rec.Body.String())
		}

		// A file the mirror cached earlier.
		e.recordCachedFile(t, "chalk")
		e.upstream.setStatus("chalk", http.StatusServiceUnavailable)
		if rec := uploadTo(router, t, hostedSlug, "chalk", "1.0.0"); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "cache holds a record") {
			t.Fatalf("name with a cached file: %d %s", rec.Code, rec.Body.String())
		}
		if everHostedHas(t, e, "lodash") || everHostedHas(t, e, "chalk") {
			t.Fatal("a refused upload was recorded")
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
			if rec := uploadTo(router, t, hostedSlug, name, "1.0.0"); rec.Code != http.StatusOK {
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
	e.upstream.setStatus("first", http.StatusTooManyRequests)

	mustUploadTo(t, router, hostedSlug, "first", "1.0.0")
	before := len(e.upstream.requests())
	mustUploadTo(t, router, hostedSlug, "second", "1.0.0")
	if after := len(e.upstream.requests()); after != before {
		t.Fatalf("the upstream was contacted %d more time(s) inside its backoff window", after-before)
	}
	if n := len(e.govEvents(audit.ActionGuardrailProbeUnavailable)); n != 2 {
		t.Fatalf("probe_unavailable warnings = %d, want 2", n)
	}
}

// The probe uses each mirror's own upstream and credential; mirrors sharing
// an upstream are asked once, and every mirror of the tenant is asked.
func TestGuardrail_AsksEveryMirrorWithItsOwnUpstream(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t)
	router := e.router()
	second := newFakeUpstream(t, &e.upstreamHits)
	second.setPublic("only-second")
	e.regs.add(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.PyPI, Kind: registries.KindMirror, Slug: "internal", DisplayName: "internal", UpstreamURL: second.URL})
	e.regs.add(registries.Registry{TenantID: "t1", Ecosystem: ecosystem.PyPI, Kind: registries.KindMirror, Slug: "alias", DisplayName: "alias", UpstreamURL: e.upstream.URL})
	// Another tenant's mirror is never asked.
	third := newFakeUpstream(t, &e.upstreamHits)
	third.setPublic("only-third")
	e.regs.add(registries.Registry{TenantID: "t2", Ecosystem: ecosystem.PyPI, Kind: registries.KindMirror, Slug: "elsewhere", DisplayName: "elsewhere", UpstreamURL: third.URL})
	_ = n

	rec := uploadTo(router, t, hostedSlug, "only-second", "1.0.0")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "internal") {
		t.Fatalf("name public on the second mirror: %d %s", rec.Code, rec.Body.String())
	}
	if rec := uploadTo(router, t, hostedSlug, "only-third", "1.0.0"); rec.Code != http.StatusOK {
		t.Fatalf("name public on another tenant's mirror: %d %s", rec.Code, rec.Body.String())
	}
	if third.hitsFor("/simple/only-third/") != 0 {
		t.Fatal("another tenant's mirror was asked")
	}
	// Two mirrors share the default upstream: it was asked once.
	if got := e.upstream.hitsFor("/simple/only-second/"); got != 1 {
		t.Fatalf("shared upstream asked %d times for one name, want 1", got)
	}
}

// An administrator's override lets a public name through; the override says
// who set it and when, is audited, is per tenant and name, and can be
// removed.
func TestGuardrail_OverrideLetsAPublicNameThrough(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("requests", "numpy")
		override := func(token string) *httptest.ResponseRecorder {
			return e.apiCall(router, http.MethodPut, "/shadow-overrides", token, map[string]string{"ecosystem": "pypi", "name": "Requests"})
		}

		if rec := uploadTo(router, t, hostedSlug, "requests", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("before the override: %d", rec.Code)
		}
		// Only registries:admin may set it.
		for _, token := range []string{"kurra_test"} {
			if rec := override(token); rec.Code != http.StatusForbidden {
				t.Fatalf("override with %s: %d, want 403", token, rec.Code)
			}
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

		probes := e.upstream.hitsFor("/simple/requests/")
		mustUploadTo(t, router, hostedSlug, "requests", "1.0.0")
		if e.upstream.hitsFor("/simple/requests/") != probes {
			t.Fatal("a name with an override was probed")
		}
		// The override is per name, and it is recorded once the name is
		// uploaded: the mirrors refuse it from then on.
		if rec := uploadTo(router, t, hostedSlug, "numpy", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("another public name: %d", rec.Code)
		}
		if rec := e.mirrorGet(router, "/simple/requests/"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror after an overridden upload: %d", rec.Code)
		}

		// Listing and removing it; the removal is audited.
		list := e.apiCall(router, http.MethodGet, "/shadow-overrides?ecosystem=pypi", tokenAdmin, nil)
		if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"requests"`) {
			t.Fatalf("list: %d %s", list.Code, list.Body.String())
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=pypi&name=requests", tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("remove: %d", rec.Code)
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=pypi&name=requests", tokenAdmin, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("second remove: %d", rec.Code)
		}
		if len(e.auditEvents(audit.ActionShadowOverrideRemove)) != 1 {
			t.Fatal("the removal was not audited")
		}
	})
}

// Reservations: globs only warn; an exact public name is refused unless the
// request carries the override, which is then recorded and covers later
// uploads.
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
		if e.upstream.hitsFor("/simple/left-pad/") != 1 {
			t.Fatalf("probe paths: %+v", e.upstream.requests())
		}
		// An unknown name goes through without a warning; one the probe
		// could not check goes through with one.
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
		if ov, ok, _ := e.namespace.overrides.Get(t.Context(), e.tenant, ecosystem.PyPI, "left-pad"); !ok || ov.OverrideBy == "" {
			t.Fatalf("override not recorded: %+v %v", ov, ok)
		}
		if len(e.auditEvents(audit.ActionShadowOverrideSet)) != 1 {
			t.Fatal("the override was not audited")
		}

		// It covers later uploads of the name under strict mode.
		e.setStrict(t, regID, true)
		mustUploadTo(t, router, hostedSlug, "left-pad", "1.0.0")
		// A public name without an override is still refused at upload.
		e.setStrict(t, regID, false)
		if rec := uploadTo(router, t, hostedSlug, "express", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("express: %d", rec.Code)
		}
	})
}
