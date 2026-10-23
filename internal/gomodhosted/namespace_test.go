package gomodhosted_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/gomodhosted"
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
	ok, err := e.namespace.everHosted.Has(t.Context(), e.tenant, ecosystem.Go, name)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func escaped(t *testing.T, modulePath string) string {
	t.Helper()
	esc, err := module.EscapePath(modulePath)
	if err != nil {
		t.Fatal(err)
	}
	return esc
}

func hasModule(t *testing.T, e *env, regID, modulePath string) bool {
	t.Helper()
	_, _, err := e.handler.Store.ListVersions(t.Context(), e.tenant, regID, escaped(t, modulePath))
	return err == nil
}

// uploadTo uploads a module version to a hosted registry of the env's tenant.
func (e *env) uploadTo(t *testing.T, router http.Handler, regID, modulePath, version string) *httptest.ResponseRecorder {
	t.Helper()
	return e.upload(t, router, regID, modulePath, version, buildModuleZip(t, modulePath, version))
}

func (e *env) mustUploadTo(t *testing.T, router http.Handler, regID, modulePath, version string) {
	t.Helper()
	if rec := e.uploadTo(t, router, regID, modulePath, version); rec.Code != http.StatusCreated {
		t.Fatalf("upload %s %s to %s: status = %d, body = %s", modulePath, version, regID, rec.Code, rec.Body.String())
	}
}

// mirrorGet reads a path of the tenant's mirror.
func (e *env) mirrorGet(router http.Handler, rest string) *httptest.ResponseRecorder {
	return get(router, goPath(e.namespace.mirror.Slug, rest))
}

// mirrorList reads the version list of a module path from the tenant's mirror.
func (e *env) mirrorList(t *testing.T, router http.Handler, modulePath string) *httptest.ResponseRecorder {
	t.Helper()
	return e.mirrorGet(router, escaped(t, modulePath)+"/@v/list")
}

// mirrorZip downloads v1.0.0's zip of a module path through the tenant's
// mirror.
func (e *env) mirrorZip(t *testing.T, router http.Handler, modulePath string) *httptest.ResponseRecorder {
	t.Helper()
	return e.mirrorGet(router, escaped(t, modulePath)+"/@v/v1.0.0.zip")
}

// With strict mode on (the default of a hosted registry) an upload whose
// module path no reservation of the registry covers is refused with 403 and
// says why; a reservation admits its path and everything below it on a path
// element boundary, paths compare case-insensitively, and with strict mode off
// everything is admitted.
func TestStrictMode_UploadNeedsACoveringReservation(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regID := e.hosted
		e.setStrict(t, regID, true)

		rec := e.uploadTo(t, router, regID, "example.com/pad/lib", "v1.0.0")
		requireStatus(t, rec, http.StatusForbidden)
		msg := errMessage(t, rec)
		for _, want := range []string{`"example.com/pad/lib"`, "no reservation", "strict mode", string(rbac.PermissionRegistriesAdmin), "Nothing was uploaded"} {
			if !strings.Contains(msg, want) {
				t.Errorf("message %q does not mention %q", msg, want)
			}
		}
		if hasModule(t, e, regID, "example.com/pad/lib") || everHostedHas(t, e, "example.com/pad/lib") {
			t.Fatal("a refused upload left a module or an ever-hosted record")
		}
		if ev := e.namespace.gov.last(t); ev.Kind != hosted.EventRefused || !strings.Contains(ev.Detail, "status=403") || ev.Name != "example.com/pad/lib" {
			t.Fatalf("refusal event = %+v", ev)
		}

		// A prefix admits the path itself and everything below it, only.
		mustReserve(t, e, router, regID, "example.com/acme")
		e.mustUploadTo(t, router, regID, "example.com/acme", "v1.0.0")
		e.mustUploadTo(t, router, regID, "example.com/acme/tools/v2", "v2.0.0")
		for _, path := range []string{"example.com/acmeextra", "example.com/other", "example.org/acme", "example.com"} {
			if rec := e.uploadTo(t, router, regID, path, "v1.0.0"); rec.Code != http.StatusForbidden {
				t.Fatalf("%q is not covered by example.com/acme: status = %d", path, rec.Code)
			}
		}

		// Case is folded: a reservation spelled one way covers every spelling.
		mustReserve(t, e, router, regID, "Example.com/Corp")
		e.mustUploadTo(t, router, regID, "example.com/corp/lib", "v1.0.0")
		e.mustUploadTo(t, router, regID, "example.com/Corp/Other", "v1.0.0")
		if !everHostedHas(t, e, "example.com/corp/lib") || !everHostedHas(t, e, "example.com/corp/other") {
			t.Fatal("the paths were not recorded under their case-folded form")
		}

		// Another registry's reservations admit nothing here.
		other := e.newHosted(t, uniqueSlug("strict"))
		e.setStrict(t, other.ID, true)
		if rec := e.uploadTo(t, router, other.ID, "example.com/acme/gadget", "v1.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("another registry's reservation admitted an upload: %d", rec.Code)
		}

		// Strict mode off: unreserved paths upload.
		e.setStrict(t, regID, false)
		e.mustUploadTo(t, router, regID, "example.com/free/for/all", "v1.0.0")
	})
}

// Reservations of the Go ecosystem are module path prefixes: the first path
// element must be a domain name, and golang.org/toolchain cannot be reserved.
func TestReservations_AreModulePathPrefixes(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		for _, pattern := range []string{"acme", "golang.org/toolchain", "golang.org/toolchain/go1.22", "example.com//x", "example.com/ac me"} {
			if rec := e.reserveOn(router, e.hosted, pattern, nil); rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("reserve %q: status = %d, want 422 (%s)", pattern, rec.Code, rec.Body.String())
			}
		}
		mustReserve(t, e, router, e.hosted, "example.com/acme")
		// The same prefix cannot be reserved twice, nor one below it by another
		// registry of the organisation.
		other := e.newHosted(t, uniqueSlug("overlap"))
		for _, pattern := range []string{"example.com/acme", "example.com/acme/sub", "example.com"} {
			if rec := e.reserveOn(router, other.ID, pattern, nil); rec.Code != http.StatusConflict {
				t.Errorf("overlapping reservation %q on another registry: status = %d, want 409", pattern, rec.Code)
			}
		}
		mustReserve(t, e, router, other.ID, "example.com/acmeextra")
	})
}

// The paths an upload records are the mirrors' deny list: after uploading a
// module the tenant's mirror answers 403 for its list, its files and its
// checksum database lookups, also for a copy cached before, spelled however the
// client likes.
func TestEverHosted_UploadFeedsTheMirrorDenyList(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("example.com/pub/foo")

		// Before: the mirror serves the public module and caches its zip.
		if rec := e.mirrorList(t, router, "example.com/pub/foo"); rec.Code != http.StatusOK {
			t.Fatalf("mirror list before the upload: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.mirrorZip(t, router, "example.com/pub/foo"); rec.Code != http.StatusOK || rec.Body.String() != publicZipBytes {
			t.Fatalf("mirror zip before the upload: %d %s", rec.Code, rec.Body.String())
		}

		// The path is public, so uploading it needs the administrator's
		// override.
		if rec := e.uploadTo(t, router, e.hosted, "example.com/pub/foo", "v1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("uploading a public path: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "go", "name": "example.com/pub/foo"}); rec.Code != http.StatusOK {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		e.mustUploadTo(t, router, e.hosted, "example.com/pub/foo", "v1.0.0")
		e.mustUploadTo(t, router, e.hosted, "example.com/Zed/Thing", "v1.0.0")
		if rec := get(router, goPath(hostedSlug, "example.com/pub/foo/@v/list")); rec.Code != http.StatusOK {
			t.Fatalf("the hosted registry itself must still serve it: %d", rec.Code)
		}

		if !everHostedHas(t, e, "example.com/pub/foo") || !everHostedHas(t, e, "example.com/zed/thing") {
			t.Fatal("the uploaded paths are not in the ever-hosted record")
		}
		if everHostedHas(t, e, "example.com/pub/bar") {
			t.Fatal("a path that was not uploaded is in the record")
		}

		for name, rec := range map[string]*httptest.ResponseRecorder{
			"list foo":            e.mirrorList(t, router, "example.com/pub/foo"),
			"cached zip foo":      e.mirrorZip(t, router, "example.com/pub/foo"),
			"info foo":            e.mirrorGet(router, "example.com/pub/foo/@v/v1.0.0.info"),
			"latest foo":          e.mirrorGet(router, "example.com/pub/foo/@latest"),
			"list zed/thing":      e.mirrorGet(router, "example.com/!zed/!thing/@v/list"),
			"list lowercase zed":  e.mirrorGet(router, "example.com/zed/thing/@v/list"),
			"zip of Zed/Thing":    e.mirrorGet(router, "example.com/!zed/!thing/@v/v1.0.0.zip"),
			"sumdb lookup of foo": e.mirrorGet(router, "sumdb/sum.golang.org/lookup/example.com/pub/foo@v1.0.0"),
		} {
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved by a hosted registry") {
				t.Errorf("%s: status = %d, body = %q, want 403 saying why (cached content must not be served either)", name, rec.Code, rec.Body.String())
			}
		}
		if rec := e.mirrorList(t, router, "example.com/mirrored"); rec.Code != http.StatusOK {
			t.Errorf("an unrelated module is relayed from the upstream: %d", rec.Code)
		}
	})
}

// An upload that fails leaves no recorded path: the record is written only once
// the version is ready.
func TestEverHosted_FailedUploadRecordsNothing(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		const path = "example.com/fresh/lib"
		// A zip that is not a module zip, and a version removed earlier.
		requireStatus(t, e.upload(t, router, e.hosted, path, "v1.0.0", []byte("not a zip")), http.StatusBadRequest)
		e.tombstone(path, "v1.9.9")
		requireStatus(t, e.uploadTo(t, router, e.hosted, path, "v1.9.9"), http.StatusConflict)
		if everHostedHas(t, e, path) || hasModule(t, e, e.hosted, path) {
			t.Fatal("a failed upload left a record or a module")
		}

		e.mustUploadTo(t, router, e.hosted, path, "v1.0.0")
		if !everHostedHas(t, e, path) {
			t.Fatal("the successful upload did not record the path")
		}
		// A duplicate changes nothing and is still refused.
		requireStatus(t, e.uploadTo(t, router, e.hosted, path, "v1.0.0"), http.StatusConflict)
	})
}

// Recording is retried; if it keeps failing the upload stands, the failure is
// audited, and the next upload of the path, a duplicate included, records it.
func TestEverHosted_RecordingIsRetriedAndRepeatedByLaterUploads(t *testing.T) {
	defer gomodhosted.SetEverHostedRetry(3, time.Millisecond)()
	e := newEnv(t)
	n := e.enableNamespace(t)
	router := e.router()
	eh := n.fakeEverHosted

	eh.Fail = 2
	e.mustUploadTo(t, router, e.hosted, "example.com/flaky/one", "v1.0.0")
	if !everHostedHas(t, e, "example.com/flaky/one") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want recorded after 3", everHostedHas(t, e, "example.com/flaky/one"), eh.Calls)
	}

	eh.Fail, eh.Calls = 10, 0
	e.mustUploadTo(t, router, e.hosted, "example.com/flaky/two", "v1.0.0")
	if everHostedHas(t, e, "example.com/flaky/two") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want 3 failed attempts", everHostedHas(t, e, "example.com/flaky/two"), eh.Calls)
	}
	if rec := get(router, goPath(hostedSlug, "example.com/flaky/two/@v/v1.0.0.mod")); rec.Code != http.StatusOK {
		t.Fatal("the upload must stand when recording fails")
	}
	failed := e.govEvents(audit.ActionEverHostedRecordFailed)
	if len(failed) != 1 || !strings.Contains(failed[0], "unrecorded") {
		t.Fatalf("the failed recording was not audited: %v", failed)
	}

	// The record heals with a re-run of the same upload, as a CI retry sends;
	// the re-run itself is still the usual 409.
	eh.Fail = 0
	requireStatus(t, e.uploadTo(t, router, e.hosted, "example.com/flaky/two", "v1.0.0"), http.StatusConflict)
	if !everHostedHas(t, e, "example.com/flaky/two") {
		t.Fatal("the re-run did not record the path")
	}
}

// Concurrent first uploads of one module record it once.
func TestEverHosted_ConcurrentFirstUploadsRecordOnce(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		const n = 8
		zips := make([][]byte, n)
		for i := range n {
			zips[i] = buildModuleZip(t, "example.com/racer/lib", fmt.Sprintf("v1.0.%d", i))
		}
		codes := make([]int, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i] = e.upload(t, router, e.hosted, "example.com/racer/lib", fmt.Sprintf("v1.0.%d", i), zips[i]).Code
			}()
		}
		close(start)
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusCreated {
				t.Fatalf("uploader %d: status = %d", i, code)
			}
		}
		page, err := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{Ecosystem: ecosystem.Go})
		if err != nil || len(page.Records) != 1 || page.Records[0].Name != "example.com/racer/lib" || page.Records[0].FirstRegistryID != e.hosted {
			t.Fatalf("ever-hosted records = %+v, %v; want exactly the module", page.Records, err)
		}
		if fake := e.namespace.fakeEverHosted; fake != nil && fake.Created != 1 {
			t.Fatalf("the fake created the record %d times", fake.Created)
		}
	})
}

// removeAndPurge removes and purges a module of another hosted registry.
func (e *env) removeAndPurge(t *testing.T, regID, modulePath string) {
	t.Helper()
	for _, action := range []string{"remove", "purge"} {
		rec := e.adminDoAt(e.adminPath(regID, action), tokenAdmin, adminBody{"module": modulePath})
		if rec.Code >= 300 {
			t.Fatalf("%s %s: %d %s", action, modulePath, rec.Code, rec.Body.String())
		}
	}
}

// The same path in two hosted registries of one tenant: the record does not
// block the second registry and holds the path once, against the registry that
// uploaded it first. A reservation that would cover a path another hosted
// registry holds is refused until that path is purged.
func TestCrossRegistry_SamePathAndReservations(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regA := e.hosted
		b := e.newHosted(t, uniqueSlug("second"))

		e.mustUploadTo(t, router, regA, "example.com/shared/lib", "v1.0.0")
		e.mustUploadTo(t, router, b.ID, "example.com/Shared/Lib", "v1.1.0")
		e.mustUploadTo(t, router, b.ID, "example.com/acme/gadget", "v1.0.0")
		page, _ := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{})
		recorded := map[string]string{}
		for _, r := range page.Records {
			recorded[r.Name] = r.FirstRegistryID
		}
		if len(recorded) != 2 || recorded["example.com/shared/lib"] != regA || recorded["example.com/acme/gadget"] != b.ID {
			t.Fatalf("ever-hosted record = %v, want shared/lib (first registry A) and acme/gadget (B)", recorded)
		}

		// Registry A cannot reserve what B holds: the exact path in any
		// letter case, or a prefix with a module of B under it.
		for _, pattern := range []string{"example.com/acme/gadget", "Example.com/Acme/Gadget", "example.com/acme"} {
			rec := e.reserveOn(router, regA, pattern, nil)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "example.com/acme/gadget") || !strings.Contains(rec.Body.String(), b.ID) {
				t.Fatalf("reserve %q on A: status = %d, body = %s", pattern, rec.Code, rec.Body.String())
			}
		}
		if rec := e.reserveOn(router, regA, "example.com/shared/lib", nil); rec.Code != http.StatusConflict {
			t.Fatalf("reserve shared/lib on A, which B holds too: %d", rec.Code)
		}
		e.mustUploadTo(t, router, regA, "example.com/only/a", "v1.0.0")
		mustReserve(t, e, router, regA, "example.com/only/a")

		// Once B's module is removed and purged it no longer holds its path.
		e.removeAndPurge(t, b.ID, "example.com/acme/gadget")
		mustReserve(t, e, router, regA, "example.com/acme")
	})
}

// Uploading a path a mirror's upstream serves is refused with a 409 that names
// the mirror and the override needed; a path the upstream does not have goes
// through; a path already in the ever-hosted record is not probed again.
func TestGuardrail_UploadOfAPublicPathIsRefused(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("example.com/pub/requests", "example.com/pub/snake_case")
		regID := e.hosted

		rec := e.uploadTo(t, router, regID, "example.com/pub/requests", "v1.0.0")
		requireStatus(t, rec, http.StatusConflict)
		msg := errMessage(t, rec)
		for _, want := range []string{`"example.com/pub/requests"`, e.namespace.mirror.Slug, string(rbac.PermissionRegistriesAdmin), "shadow_public_override", "Nothing was uploaded"} {
			if !strings.Contains(msg, want) {
				t.Errorf("message %q does not mention %q", msg, want)
			}
		}
		if hasModule(t, e, regID, "example.com/pub/requests") || everHostedHas(t, e, "example.com/pub/requests") {
			t.Fatal("a refused upload left a module or a record")
		}
		if got := e.upstream.listPaths(); !slices.Equal(got, []string{"/example.com/pub/requests/@v/list"}) {
			t.Fatalf("probe requests = %v, want one version list GET", got)
		}
		if ev := e.namespace.gov.last(t); ev.Kind != hosted.EventRefused || !strings.Contains(ev.Detail, "status=409") {
			t.Fatalf("refusal event = %+v", ev)
		}

		// The proxy looks a module up by its escaped path, so the probe asks
		// for the path as given and in lowercase.
		requireStatus(t, e.uploadTo(t, router, regID, "example.com/Pub/Snake_Case", "v1.0.0"), http.StatusConflict)
		if e.upstream.hitsFor("/example.com/!pub/!snake_!case/@v/list") != 1 || e.upstream.hitsFor("/example.com/pub/snake_case/@v/list") != 1 {
			t.Fatalf("probe paths: %v", e.upstream.listPaths())
		}

		// A module the upstream knows only in its own letter case is found by
		// the spelling it was uploaded with.
		e.upstream.setPublic("example.com/Pub/RedCloth")
		requireStatus(t, e.uploadTo(t, router, regID, "example.com/Pub/RedCloth", "v1.0.0"), http.StatusConflict)
		if e.upstream.hitsFor("/example.com/!pub/!red!cloth/@v/list") != 1 {
			t.Fatalf("probe paths: %v", e.upstream.listPaths())
		}

		// A path the upstream does not have is uploaded, then recorded and
		// never probed again, even once the upstream starts serving it.
		e.mustUploadTo(t, router, regID, "example.com/private/thing", "v1.0.0")
		before := len(e.upstream.requests())
		e.upstream.setPublic("example.com/private/thing")
		e.mustUploadTo(t, router, regID, "example.com/private/thing", "v1.1.0")
		if after := len(e.upstream.requests()); after != before {
			t.Fatalf("private/thing was probed %d more time(s) after it was recorded", after-before)
		}
	})
}

// When the upstream cannot be asked, kurra's own cache records for the mirror
// decide: a record refuses like a found path, no record fails open with an
// audited warning.
func TestGuardrail_UnreachableUpstreamFallsBackToCacheRecords(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.namespace.prober.Timeout = 150 * time.Millisecond
		mirrorID := e.namespace.mirror.ID

		// A version list the mirror fetched earlier.
		e.upstream.setPublic("example.com/pub/lodash")
		if rec := e.mirrorList(t, router, "example.com/pub/lodash"); rec.Code != http.StatusOK {
			t.Fatalf("mirror list: %d", rec.Code)
		}
		e.upstream.setStatus("example.com/pub/lodash", http.StatusInternalServerError)
		rec := e.uploadTo(t, router, e.hosted, "example.com/pub/lodash", "v1.0.0")
		requireStatus(t, rec, http.StatusConflict)
		if msg := errMessage(t, rec); !strings.Contains(msg, "cache holds a record") {
			t.Fatalf("path with a cached version list: %s", msg)
		}

		// A zip the mirror cached earlier.
		e.recordCachedModule(t, "example.com/pub/chalk")
		e.upstream.setStatus("example.com/pub/chalk", http.StatusServiceUnavailable)
		rec = e.uploadTo(t, router, e.hosted, "example.com/pub/chalk", "v1.0.0")
		requireStatus(t, rec, http.StatusConflict)
		if msg := errMessage(t, rec); !strings.Contains(msg, "cache holds a record") {
			t.Fatalf("path with a cached zip: %s", msg)
		}
		if everHostedHas(t, e, "example.com/pub/lodash") || everHostedHas(t, e, "example.com/pub/chalk") {
			t.Fatal("a refused upload was recorded")
		}

		// A zip cached for a module with capitals in its path is found under
		// the escaped key the mirror stores it under.
		e.recordCachedModule(t, "example.com/Pub/Mixed")
		e.upstream.setStatus("example.com/pub/mixed", http.StatusServiceUnavailable)
		rec = e.uploadTo(t, router, e.hosted, "example.com/Pub/Mixed", "v1.0.0")
		requireStatus(t, rec, http.StatusConflict)
		if msg := errMessage(t, rec); !strings.Contains(msg, "cache holds a record") {
			t.Fatalf("path with capitals and a cached zip: %s", msg)
		}

		// A cached module whose path only shares the prefix is no record.
		e.recordCachedModule(t, "example.com/pub/ink-extra")
		e.upstream.setStatus("example.com/pub/ink", http.StatusServiceUnavailable)
		e.mustUploadTo(t, router, e.hosted, "example.com/pub/ink", "v1.0.0")

		// No record, any failure: fail open with an audited warning. 500, 403
		// and a timeout are all "unreachable".
		for name, setup := range map[string]func(path string){
			"example.com/m/mystery-500":  func(p string) { e.upstream.setStatus(p, http.StatusInternalServerError) },
			"example.com/m/mystery-403":  func(p string) { e.upstream.setStatus(p, http.StatusForbidden) },
			"example.com/m/mystery-slow": func(p string) { e.upstream.setDelay(p, 5*time.Second) },
		} {
			setup(name)
			started := time.Now()
			if rec := e.uploadTo(t, router, e.hosted, name, "v1.0.0"); rec.Code != http.StatusCreated {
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
				t.Fatalf("%s: no audit warning naming the path and the failed upstream: %v", name, e.govEvents(audit.ActionGuardrailProbeUnavailable))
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
	e.upstream.setStatus("example.com/t/first", http.StatusTooManyRequests)

	e.mustUploadTo(t, router, e.hosted, "example.com/t/first", "v1.0.0")
	before := len(e.upstream.requests())
	e.mustUploadTo(t, router, e.hosted, "example.com/t/second", "v1.0.0")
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
	second.setPublic("example.com/p/only-second")
	e.addMirror("internal", second.URL)
	e.addMirror("alias", e.upstream.URL)
	// Another tenant's mirror is never asked.
	third := newFakeUpstream(t, &e.upstreamHits)
	third.setPublic("example.com/p/only-third")
	e.regs.add(registries.Registry{TenantID: "t2", Kind: registries.KindMirror, Slug: "elsewhere", DisplayName: "elsewhere", UpstreamURL: third.URL})

	rec := e.uploadTo(t, router, e.hosted, "example.com/p/only-second", "v1.0.0")
	requireStatus(t, rec, http.StatusConflict)
	if msg := errMessage(t, rec); !strings.Contains(msg, "internal") {
		t.Fatalf("path public on the second mirror: %s", msg)
	}
	if rec := e.uploadTo(t, router, e.hosted, "example.com/p/only-third", "v1.0.0"); rec.Code != http.StatusCreated {
		t.Fatalf("path public on another tenant's mirror: %d %s", rec.Code, rec.Body.String())
	}
	if len(third.requests()) != 0 {
		t.Fatal("another tenant's mirror was asked")
	}
	// Three mirrors share the default upstream: it was asked once.
	if got := e.upstream.hitsFor("/example.com/p/only-second/@v/list"); got != 1 {
		t.Fatalf("shared upstream asked %d times for one path, want 1", got)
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

	// A lowercase path is asked for once with each credential.
	e.mustUploadTo(t, router, e.hosted, "example.com/needs/auth", "v1.0.0")
	var seen []string
	for _, h := range e.upstream.requests() {
		seen = append(seen, h.Authorization)
	}
	slices.Sort(seen)
	if want := []string{"Bearer mirror-secret", "Bearer other-secret"}; !slices.Equal(seen, want) {
		t.Fatalf("probe requests carried %v, want %v", seen, want)
	}
}

// An administrator's override lets a public path through; the override says
// who set it and when, is audited, is per tenant and path, and can be removed.
func TestGuardrail_OverrideLetsAPublicPathThrough(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("example.com/pub/requests", "example.com/pub/numpy")
		override := func(token string) *httptest.ResponseRecorder {
			return e.apiCall(router, http.MethodPut, "/shadow-overrides", token, map[string]string{"ecosystem": "go", "name": "Example.com/Pub/Requests"})
		}

		if rec := e.uploadTo(t, router, e.hosted, "example.com/pub/requests", "v1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("before the override: %d", rec.Code)
		}
		// Only registries:admin may set it.
		if rec := override("kurra_test"); rec.Code != http.StatusForbidden {
			t.Fatalf("override as a publisher: %d, want 403", rec.Code)
		}
		rec := override(tokenAdmin)
		var o reservations.Override
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &o) != nil || o.Name != "example.com/pub/requests" || o.OverrideBy == "" || o.OverrideAt.IsZero() {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		events := e.auditEvents(audit.ActionShadowOverrideSet)
		if len(events) != 1 || !strings.Contains(events[0].Detail, `name="example.com/pub/requests"`) || events[0].Actor == "" {
			t.Fatalf("override audit = %+v", events)
		}

		probes := e.upstream.hitsFor("/example.com/pub/requests/@v/list")
		e.mustUploadTo(t, router, e.hosted, "example.com/pub/requests", "v1.0.0")
		if e.upstream.hitsFor("/example.com/pub/requests/@v/list") != probes {
			t.Fatal("a path with an override was probed")
		}
		// The override is per path, and the path is recorded once it is
		// uploaded: the mirrors refuse it from then on.
		if rec := e.uploadTo(t, router, e.hosted, "example.com/pub/numpy", "v1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("another public path: %d", rec.Code)
		}
		if rec := e.mirrorList(t, router, "example.com/pub/requests"); rec.Code != http.StatusForbidden {
			t.Fatalf("mirror after an overridden upload: %d", rec.Code)
		}

		// Listing and removing it; the removal is audited.
		list := e.apiCall(router, http.MethodGet, "/shadow-overrides?ecosystem=go", tokenAdmin, nil)
		if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"example.com/pub/requests"`) {
			t.Fatalf("list: %d %s", list.Code, list.Body.String())
		}
		removal := "/shadow-overrides?ecosystem=go&name=" + url.QueryEscape("example.com/pub/requests")
		if rec := e.apiCall(router, http.MethodDelete, removal, tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("remove: %d", rec.Code)
		}
		if rec := e.apiCall(router, http.MethodDelete, removal, tokenAdmin, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("second remove: %d", rec.Code)
		}
		if len(e.auditEvents(audit.ActionShadowOverrideRemove)) != 1 {
			t.Fatal("the removal was not audited")
		}
	})
}

// Reservations of Go are path prefixes, so they only warn: the mirrors will
// refuse everything below the prefix, nothing is probed, and the override flag,
// which applies to one exact name, is rejected.
func TestGuardrail_ReservationsOnlyWarn(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("example.com/pub/left-pad")

		type result struct {
			Pattern  string                 `json:"pattern"`
			Warnings []reservations.Warning `json:"warnings"`
		}
		reserve := func(pattern string, extra map[string]any) (int, result) {
			rec := e.reserveOn(router, e.hosted, pattern, extra)
			var res result
			_ = json.Unmarshal(rec.Body.Bytes(), &res)
			return rec.Code, res
		}

		// Even a prefix that is a public module's own path is only a warning.
		code, res := reserve("example.com/pub/left-pad", nil)
		if code != http.StatusCreated || len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnPublicPrefix || res.Warnings[0].Name != "example.com/pub/left-pad" {
			t.Fatalf("reserve a public path: %d %+v", code, res)
		}
		code, res = reserve("example.com/acme", nil)
		if code != http.StatusCreated || len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnPublicPrefix {
			t.Fatalf("reserve example.com/acme: %d %+v", code, res)
		}
		if n := len(e.auditEvents(audit.ActionGuardrailPublicPrefix)); n != 2 {
			t.Fatalf("prefix warnings audited = %d, want 2", n)
		}
		if len(e.upstream.requests()) != 0 {
			t.Fatalf("a prefix reservation probed the upstream: %+v", e.upstream.requests())
		}
		if code, _ := reserve("example.com/other", map[string]any{"shadow_public_override": true}); code != http.StatusUnprocessableEntity {
			t.Fatalf("override on a prefix: %d, want 422", code)
		}
		// The uploads the prefix admits are still checked against the mirrors.
		e.setStrict(t, e.hosted, true)
		requireStatus(t, e.uploadTo(t, router, e.hosted, "example.com/pub/left-pad", "v1.0.0"), http.StatusConflict)
		e.mustUploadTo(t, router, e.hosted, "example.com/acme/new", "v1.0.0")
	})
}

// The prober asks for the module path as given and in lowercase when that
// differs.
func TestProberSpellings(t *testing.T) {
	for name, want := range map[string][]string{
		"example.com/foo":            {"example.com/foo"},
		"github.com/BurntSushi/toml": {"github.com/BurntSushi/toml", "github.com/burntsushi/toml"},
		"example.com/a_b":            {"example.com/a_b"},
		"not a path":                 nil,
	} {
		if got := gomodhosted.Spellings(name); !slices.Equal(got, want) {
			t.Errorf("spellings(%q) = %v, want %v", name, got, want)
		}
	}
}
