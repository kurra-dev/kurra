package mavenhosted_test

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
	"github.com/kurra-dev/kurra/internal/mavenhosted"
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

func everHostedHas(t *testing.T, e *env, ga string) bool {
	t.Helper()
	ok, err := e.namespace.everHosted.Has(t.Context(), e.tenant, ecosystem.Maven, strings.ToLower(ga))
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func hasPackage(t *testing.T, e *env, regID, group, artifact string) bool {
	t.Helper()
	_, err := e.handler.Store.GetPackage(t.Context(), e.tenant, regID, group, artifact)
	return err == nil
}

// requireText requires the status and returns the plain-text body, which is
// what the client prints.
func requireText(t *testing.T, rec *httptest.ResponseRecorder, want int) string {
	t.Helper()
	requireStatus(t, rec, want)
	return rec.Body.String()
}

// layoutDir is the repository directory of an artifact.
func layoutDir(group, artifact string) string {
	return strings.ReplaceAll(group, ".", "/") + "/" + artifact + "/"
}

// putGA deploys one file of group:artifact version to the registry slug.
func putGA(router http.Handler, slug, group, artifact, version, name string, body []byte) *httptest.ResponseRecorder {
	return put(router, "/maven/"+slug+"/"+layoutDir(group, artifact)+version+"/"+name, tokenA, body)
}

// deployTo deploys a release the way mvn does: the pom first, then the jar,
// then the artifact's maven-metadata.xml. It returns the first response that is
// not a 201, or the last one.
func deployTo(router http.Handler, slug, group, artifact, version string) *httptest.ResponseRecorder {
	base := artifact + "-" + version
	rec := putGA(router, slug, group, artifact, version, base+".pom", []byte("<project>"+group+":"+artifact+":"+version+"</project>"))
	if rec.Code != http.StatusCreated {
		return rec
	}
	if rec = putGA(router, slug, group, artifact, version, base+".jar", []byte("jar-"+group+artifact+version)); rec.Code != http.StatusCreated {
		return rec
	}
	return put(router, "/maven/"+slug+"/"+layoutDir(group, artifact)+"maven-metadata.xml", tokenA, metadataOf(group, artifact, version))
}

func metadataOf(group, artifact string, versions ...string) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><metadata><groupId>` + group + `</groupId><artifactId>` + artifact + `</artifactId><versioning>`)
	b.WriteString(`<latest>` + versions[len(versions)-1] + `</latest><release>` + versions[len(versions)-1] + `</release><versions>`)
	for _, v := range versions {
		b.WriteString("<version>" + v + "</version>")
	}
	b.WriteString(`</versions><lastUpdated>20260101000000</lastUpdated></versioning></metadata>`)
	return []byte(b.String())
}

func mustDeploy(t *testing.T, router http.Handler, slug, group, artifact, version string) {
	t.Helper()
	if rec := deployTo(router, slug, group, artifact, version); rec.Code != http.StatusCreated {
		t.Fatalf("deploy %s:%s:%s to %s: status = %d, body = %s", group, artifact, version, slug, rec.Code, rec.Body.String())
	}
}

// mirrorGet reads a path of the tenant's mirror.
func (e *env) mirrorGet(router http.Handler, path string) *httptest.ResponseRecorder {
	return get(router, "/maven/"+e.namespace.mirror.Slug+"/"+path)
}

func (e *env) mirrorJar(router http.Handler, group, artifact string) *httptest.ResponseRecorder {
	return e.mirrorGet(router, layoutDir(group, artifact)+"1.0.0/"+artifact+"-1.0.0.jar")
}

func (e *env) mirrorMetadata(router http.Handler, group, artifact string) *httptest.ResponseRecorder {
	return e.mirrorGet(router, layoutDir(group, artifact)+"maven-metadata.xml")
}

func (e *env) setOverride(router http.Handler, token, name string) *httptest.ResponseRecorder {
	return e.apiCall(router, http.MethodPut, "/shadow-overrides", token, map[string]string{"ecosystem": "maven", "name": name})
}

// removeAndPurge removes and purges a version of a package of a hosted
// registry through the admin API.
func (e *env) removeAndPurge(t *testing.T, regID, group, artifact, version string) {
	t.Helper()
	base := "/api/v1/tenants/" + e.tenant + "/registries/" + regID + "/maven-packages/" + group + "/" + artifact + "/" + version
	router := e.router()
	if rec := adminRequest(router, http.MethodDelete, base, tokenAdmin); rec.Code != http.StatusNoContent {
		t.Fatalf("remove %s:%s:%s: %d %s", group, artifact, version, rec.Code, rec.Body.String())
	}
	if rec := adminRequest(router, http.MethodPost, base+":purge", tokenAdmin); rec.Code != http.StatusOK {
		t.Fatalf("purge %s:%s:%s: %d %s", group, artifact, version, rec.Code, rec.Body.String())
	}
}

// With strict mode on (the default of a hosted registry) a deploy whose groupId
// no reservation of the registry covers is refused with 403 and a plain-text
// message; a reservation is a groupId prefix of whole dot-separated segments;
// with strict mode off everything is admitted.
func TestStrictMode_DeployNeedsACoveringReservation(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regID := e.hosted
		e.setStrict(t, regID, true)

		body := requireText(t, deployTo(router, hostedSlug, "com.padlib", "core", "1.0.0"), http.StatusForbidden)
		for _, want := range []string{`"com.padlib"`, "no reservation", "strict mode", string(rbac.PermissionRegistriesAdmin), "Nothing was deployed"} {
			if !strings.Contains(body, want) {
				t.Errorf("body %q does not mention %q", body, want)
			}
		}
		if hasPackage(t, e, regID, "com.padlib", "core") || everHostedHas(t, e, "com.padlib:core") {
			t.Fatal("a refused deploy left a package or an ever-hosted record")
		}
		if ev := e.namespace.gov.of(hosted.EventRefused); len(ev) == 0 || !strings.Contains(ev[len(ev)-1].Detail, "status=403") || ev[len(ev)-1].Name != "com.padlib:core" {
			t.Fatalf("refusal events = %+v", ev)
		}
		if e.upstream.probesFor("com.padlib:core") != 0 {
			t.Fatal("a deploy refused by strict mode probed the upstream")
		}

		// A prefix admits its own group and the groups below it.
		mustReserve(t, e, router, regID, "com.padlib")
		mustDeploy(t, router, hostedSlug, "com.padlib", "core", "1.0.0")
		mustDeploy(t, router, hostedSlug, "com.padlib.deep.more", "x", "1.0.0")
		// Whole segments only: a longer segment is a different prefix.
		for _, group := range []string{"com.padlibextra", "com.padlibs", "com", "org.padlib"} {
			if rec := deployTo(router, hostedSlug, group, "x", "1.0.0"); rec.Code != http.StatusForbidden {
				t.Fatalf("%q is not covered by com.padlib: status = %d", group, rec.Code)
			}
		}

		// Letter case is folded when comparing.
		mustReserve(t, e, router, regID, "Org.Contoso")
		mustDeploy(t, router, hostedSlug, "org.contoso", "sdk", "1.0.0")

		// Plugin prefixes at the group level need a covering reservation too.
		plugins := []byte(`<metadata><plugins><plugin><name>Tool</name><prefix>tool</prefix><artifactId>tool-maven-plugin</artifactId></plugin></plugins></metadata>`)
		if rec := put(router, hostedURL+"/org/uncovered/maven-metadata.xml", tokenA, plugins); rec.Code != http.StatusForbidden {
			t.Fatalf("plugin metadata of an uncovered group: %d %s", rec.Code, rec.Body.String())
		}
		if rec := put(router, hostedURL+"/org/contoso/maven-metadata.xml", tokenA, plugins); rec.Code != http.StatusCreated {
			t.Fatalf("plugin metadata of a covered group: %d %s", rec.Code, rec.Body.String())
		}

		// Another registry's reservations admit nothing here.
		other := e.addHosted(t, uniqueSlug("strict"))
		e.setStrict(t, other.ID, true)
		if rec := deployTo(router, other.Slug, "com.padlib", "core", "2.0.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("another registry's reservation admitted a deploy: %d", rec.Code)
		}

		// Strict mode off: unreserved groups deploy.
		e.setStrict(t, regID, false)
		mustDeploy(t, router, hostedSlug, "net.free", "all", "1.0.0")
	})
}

// The artifacts a deploy records are the mirrors' deny list: after deploying
// com.foo:bar the tenant's mirror answers 403 for its metadata and files (also
// when cached before), without asking the upstream.
func TestEverHosted_DeployFeedsTheMirrorDenyList(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("com.foo:bar")

		// Before: the mirror serves the public artifact and caches its jar.
		if rec := e.mirrorMetadata(router, "com.foo", "bar"); rec.Code != http.StatusOK {
			t.Fatalf("mirror metadata before the deploy: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.mirrorJar(router, "com.foo", "bar"); rec.Code != http.StatusOK || rec.Body.String() != publicJarBytes {
			t.Fatalf("mirror jar before the deploy: %d %s", rec.Code, rec.Body.String())
		}

		// The artifact is public, so deploying it needs the administrator's
		// override.
		if rec := deployTo(router, hostedSlug, "com.foo", "bar", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("deploying a public artifact: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.setOverride(router, tokenAdmin, "com.foo:bar"); rec.Code != http.StatusOK {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		mustDeploy(t, router, hostedSlug, "com.foo", "bar", "1.0.0")
		mustDeploy(t, router, hostedSlug, "com.zed", "thing", "1.0.0")
		requireStatus(t, get(router, hostedURL+"/"+layoutDir("com.foo", "bar")+"maven-metadata.xml"), http.StatusOK)

		if !everHostedHas(t, e, "com.foo:bar") || !everHostedHas(t, e, "com.zed:thing") {
			t.Fatal("the deployed artifacts are not in the ever-hosted record")
		}
		if everHostedHas(t, e, "com.foo:other") {
			t.Fatal("an artifact that was not deployed is in the record")
		}

		before := len(e.upstream.requests())
		for name, rec := range map[string]*httptest.ResponseRecorder{
			"metadata com.foo:bar":   e.mirrorMetadata(router, "com.foo", "bar"),
			"cached jar":             e.mirrorJar(router, "com.foo", "bar"),
			"pom":                    e.mirrorGet(router, layoutDir("com.foo", "bar")+"1.0.0/bar-1.0.0.pom"),
			"metadata com.zed:thing": e.mirrorMetadata(router, "com.zed", "thing"),
			"jar com.zed:thing":      e.mirrorJar(router, "com.zed", "thing"),
		} {
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved by a hosted registry") {
				t.Errorf("%s: status = %d, body = %q, want 403 saying why (cached content must not be served either)", name, rec.Code, rec.Body.String())
			}
		}
		if after := len(e.upstream.requests()); after != before {
			t.Fatalf("denied requests reached the upstream %d time(s)", after-before)
		}
		// A sibling artifact of the same group is not recorded, so it is
		// relayed from the upstream.
		if rec := e.mirrorMetadata(router, "com.foo", "baz"); rec.Code == http.StatusForbidden {
			t.Errorf("a sibling artifact is denied: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.mirrorMetadata(router, "org.public", "lib"); rec.Code != http.StatusOK {
			t.Errorf("an unrelated public artifact: %d", rec.Code)
		}
	})
}

// A deploy that fails leaves no recorded artifact, and so does one that has not
// finished: the record is written only once a version is available.
func TestEverHosted_OnlyAnAvailableVersionIsRecorded(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		// A version removed earlier cannot be deployed again.
		e.tombstone("com.fresh", "pkg", "9.9.9")
		requireText(t, deployTo(router, hostedSlug, "com.fresh", "pkg", "9.9.9"), http.StatusConflict)
		if everHostedHas(t, e, "com.fresh:pkg") || hasPackage(t, e, e.hosted, "com.fresh", "pkg") {
			t.Fatal("a refused deploy left a record or a package")
		}

		// Staged files are not yet served, so they hold no name.
		requireStatus(t, putGA(router, hostedSlug, "com.fresh", "pkg", "1.0.0", "pkg-1.0.0.pom", []byte("<project/>")), http.StatusCreated)
		requireStatus(t, putGA(router, hostedSlug, "com.fresh", "pkg", "1.0.0", "pkg-1.0.0.jar", []byte("jar")), http.StatusCreated)
		if everHostedHas(t, e, "com.fresh:pkg") {
			t.Fatal("a staged version was recorded")
		}

		// The client's maven-metadata.xml commits it.
		requireStatus(t, put(router, hostedURL+"/"+layoutDir("com.fresh", "pkg")+"maven-metadata.xml", tokenA, metadataOf("com.fresh", "pkg", "1.0.0")), http.StatusCreated)
		if !everHostedHas(t, e, "com.fresh:pkg") {
			t.Fatal("the committed version was not recorded")
		}
	})
}

// An administrator's promotion of a staged version records it too.
func TestEverHosted_PromotionRecordsTheArtifact(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		requireStatus(t, putGA(router, hostedSlug, "com.promo", "lib", "1.0", "lib-1.0.pom", []byte("<project/>")), http.StatusCreated)
		requireStatus(t, putGA(router, hostedSlug, "com.promo", "lib", "1.0", "lib-1.0.jar", []byte("jar")), http.StatusCreated)
		if everHostedHas(t, e, "com.promo:lib") {
			t.Fatal("a staged version was recorded")
		}
		requireStatus(t, adminRequest(router, http.MethodPost, adminPackages(e)+"/com.promo/lib/1.0:promote", tokenAdmin), http.StatusOK)
		if !everHostedHas(t, e, "com.promo:lib") {
			t.Fatal("the promoted version was not recorded")
		}
	})
}

// Recording is retried; if it keeps failing the deploy stands, the failure is
// audited, and a re-run of the same deploy records it.
func TestEverHosted_RecordingIsRetriedAndRepeatedByLaterDeploys(t *testing.T) {
	defer mavenhosted.SetEverHostedRetry(3, time.Millisecond)()
	e := newEnv(t)
	n := e.enableNamespace(t)
	router := e.router()
	eh := n.fakeEverHosted

	eh.Fail = 2
	mustDeploy(t, router, hostedSlug, "com.flaky", "one", "1.0.0")
	if !everHostedHas(t, e, "com.flaky:one") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want recorded after 3", everHostedHas(t, e, "com.flaky:one"), eh.Calls)
	}

	eh.Fail, eh.Calls = 10, 0
	mustDeploy(t, router, hostedSlug, "com.flaky", "two", "1.0.0")
	if everHostedHas(t, e, "com.flaky:two") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want 3 failed attempts", everHostedHas(t, e, "com.flaky:two"), eh.Calls)
	}
	requireStatus(t, get(router, hostedURL+"/"+filePath2("com.flaky", "two", "1.0.0", "two-1.0.0.jar")), http.StatusOK)
	failed := e.govEvents(audit.ActionEverHostedRecordFailed)
	if len(failed) != 1 || !strings.Contains(failed[0], "unrecorded") {
		t.Fatalf("the failed recording was not audited: %v", failed)
	}

	// The record heals with a re-run of the same deploy, as a CI retry sends;
	// every file is found already stored and the re-run still succeeds.
	eh.Fail = 0
	mustDeploy(t, router, hostedSlug, "com.flaky", "two", "1.0.0")
	if !everHostedHas(t, e, "com.flaky:two") {
		t.Fatal("the re-run did not record the artifact")
	}
}

func filePath2(group, artifact, version, name string) string {
	return layoutDir(group, artifact) + version + "/" + name
}

// Concurrent first deploys of one artifact record it once.
func TestEverHosted_ConcurrentFirstDeploysRecordOnce(t *testing.T) {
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
				codes[i] = deployTo(router, hostedSlug, "com.racer", "pkg", fmt.Sprintf("1.0.%d", i)).Code
			}()
		}
		close(start)
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusCreated {
				t.Fatalf("deployer %d: status = %d", i, code)
			}
		}
		page, err := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{Ecosystem: ecosystem.Maven})
		if err != nil || len(page.Records) != 1 || page.Records[0].Name != "com.racer:pkg" || page.Records[0].FirstRegistryID != e.hosted {
			t.Fatalf("ever-hosted records = %+v, %v; want exactly com.racer:pkg", page.Records, err)
		}
		if fake := e.namespace.fakeEverHosted; fake != nil && fake.Created != 1 {
			t.Fatalf("the fake created the record %d times", fake.Created)
		}
	})
}

// The same artifact in two hosted registries of one tenant: the record does not
// block the second registry and holds the name once, against the registry that
// deployed it first. A reservation that would cover a group another hosted
// registry holds is refused until that artifact is purged.
func TestCrossRegistry_SameArtifactAndReservations(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regA := e.hosted
		b := e.addHosted(t, uniqueSlug("second"))

		mustDeploy(t, router, hostedSlug, "com.shared", "pkg", "1.0.0")
		mustDeploy(t, router, b.Slug, "com.shared", "pkg", "2.0.0")
		mustDeploy(t, router, b.Slug, "com.acme.gadget", "app", "1.0.0")
		page, _ := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{})
		recorded := map[string]string{}
		for _, r := range page.Records {
			recorded[r.Name] = r.FirstRegistryID
		}
		if len(recorded) != 2 || recorded["com.shared:pkg"] != regA || recorded["com.acme.gadget:app"] != b.ID {
			t.Fatalf("ever-hosted record = %v, want com.shared:pkg (first registry A) and com.acme.gadget:app (B)", recorded)
		}

		// Registry A cannot reserve a group B holds: the group itself or a
		// prefix above it.
		for _, pattern := range []string{"com.acme.gadget", "com.acme", "COM.ACME"} {
			rec := e.reserveOn(router, regA, pattern, nil)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "com.acme.gadget:app") || !strings.Contains(rec.Body.String(), b.ID) {
				t.Fatalf("reserve %q on A: status = %d, body = %s", pattern, rec.Code, rec.Body.String())
			}
		}
		// A group that merely starts with the same letters covers nothing
		// of B's.
		mustDeploy(t, router, hostedSlug, "com.only.a", "x", "1.0.0")
		mustReserve(t, e, router, regA, "com.only")
		mustReserve(t, e, router, regA, "com.acm")

		// Once B's artifact is purged it no longer holds its group.
		e.removeAndPurge(t, b.ID, "com.acme.gadget", "app", "1.0.0")
		mustReserve(t, e, router, regA, "com.acme")
	})
}

// Deploying an artifact a mirror's upstream serves is refused with a 409 that
// names the mirror and the override needed; an artifact the upstream does not
// have goes through; a name already in the ever-hosted record is not probed
// again, and neither is a file of an artifact the registry already holds.
func TestGuardrail_DeployOfAPublicArtifactIsRefused(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("org.serilog:sinks")
		regID := e.hosted

		body := requireText(t, deployTo(router, hostedSlug, "org.serilog", "sinks", "1.0.0"), http.StatusConflict)
		for _, want := range []string{`"org.serilog:sinks"`, e.namespace.mirror.Slug, string(rbac.PermissionRegistriesAdmin), "shadow_public_override", "Nothing was deployed"} {
			if !strings.Contains(body, want) {
				t.Errorf("body %q does not mention %q", body, want)
			}
		}
		if hasPackage(t, e, regID, "org.serilog", "sinks") || everHostedHas(t, e, "org.serilog:sinks") {
			t.Fatal("a refused deploy left a package or a record")
		}
		hits := e.upstream.requests()
		if len(hits) != 1 || hits[0].Path != "/org/serilog/sinks/maven-metadata.xml" {
			t.Fatalf("probe requests = %+v, want one maven-metadata.xml GET", hits)
		}
		if evs := e.namespace.gov.of(hosted.EventRefused); len(evs) == 0 || !strings.Contains(evs[len(evs)-1].Detail, "status=409") {
			t.Fatalf("refusal events = %+v", evs)
		}

		// An artifact the upstream does not have is deployed: its three files
		// ask the mirrors once, not three times.
		mustDeploy(t, router, hostedSlug, "com.private", "thing", "1.0.0")
		before := e.upstream.probesFor("com.private:thing")
		if before != 1 {
			t.Fatalf("com.private:thing was probed %d times, want once", before)
		}
		// Once recorded it is never probed again, even when the upstream starts
		// serving it.
		e.upstream.setPublic("com.private:thing")
		mustDeploy(t, router, hostedSlug, "com.private", "thing", "1.1.0")
		if after := e.upstream.probesFor("com.private:thing"); after != before {
			t.Fatalf("com.private:thing was probed %d more time(s) after it was recorded", after-before)
		}
	})
}

// When the upstream cannot be asked, kurra's own cache records for the mirror
// decide: a record refuses like a found artifact, no record fails open with an
// audited warning.
func TestGuardrail_UnreachableUpstreamFallsBackToCacheRecords(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.namespace.prober.Timeout = 150 * time.Millisecond
		mirrorID := e.namespace.mirror.ID

		// A maven-metadata.xml the mirror fetched earlier.
		e.upstream.setPublic("org.lodash:core")
		requireStatus(t, e.mirrorMetadata(router, "org.lodash", "core"), http.StatusOK)
		e.upstream.setStatus("org.lodash:core", http.StatusInternalServerError)
		if body := requireText(t, deployTo(router, hostedSlug, "org.lodash", "core", "1.0.0"), http.StatusConflict); !strings.Contains(body, "cache holds a record") {
			t.Fatalf("artifact with cached metadata: %s", body)
		}

		// A file the mirror cached earlier.
		e.recordCachedFile(t, "org.chalk", "color")
		e.upstream.setStatus("org.chalk:color", http.StatusServiceUnavailable)
		if body := requireText(t, deployTo(router, hostedSlug, "org.chalk", "color", "1.0.0"), http.StatusConflict); !strings.Contains(body, "cache holds a record") {
			t.Fatalf("artifact with a cached file: %s", body)
		}
		if everHostedHas(t, e, "org.lodash:core") || everHostedHas(t, e, "org.chalk:color") {
			t.Fatal("a refused deploy was recorded")
		}

		// A cached file of another artifact that only shares the prefix is no
		// record.
		e.recordCachedFile(t, "org.ink", "ink-extra")
		e.upstream.setStatus("org.ink:ink", http.StatusServiceUnavailable)
		mustDeploy(t, router, hostedSlug, "org.ink", "ink", "1.0.0")

		// No record, any failure: fail open with an audited warning. 500, 403
		// and a timeout are all "unreachable".
		for ga, setup := range map[string]func(){
			"org.mystery:five": func() { e.upstream.setStatus("org.mystery:five", http.StatusInternalServerError) },
			"org.mystery:four": func() { e.upstream.setStatus("org.mystery:four", http.StatusForbidden) },
			"org.mystery:slow": func() { e.upstream.setDelay("org.mystery:slow", 5*time.Second) },
		} {
			setup()
			group, artifact, _ := strings.Cut(ga, ":")
			started := time.Now()
			if rec := deployTo(router, hostedSlug, group, artifact, "1.0.0"); rec.Code != http.StatusCreated {
				t.Fatalf("%s: status = %d, body = %s", ga, rec.Code, rec.Body.String())
			}
			if elapsed := time.Since(started); elapsed > 3*time.Second {
				t.Fatalf("%s: the deploy waited %v for the upstream", ga, elapsed)
			}
			if !everHostedHas(t, e, ga) {
				t.Fatalf("%s: a deploy that failed open must still be recorded", ga)
			}
			var found bool
			for _, detail := range e.govEvents(audit.ActionGuardrailProbeUnavailable) {
				found = found || (strings.Contains(detail, ga) && strings.Contains(detail, mirrorID))
			}
			if !found {
				t.Fatalf("%s: no audit warning naming the artifact and the failed upstream: %v", ga, e.govEvents(audit.ActionGuardrailProbeUnavailable))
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
	e.upstream.setStatus("com.first:pkg", http.StatusTooManyRequests)

	mustDeploy(t, router, hostedSlug, "com.first", "pkg", "1.0.0")
	before := len(e.upstream.requests())
	mustDeploy(t, router, hostedSlug, "com.second", "pkg", "1.0.0")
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
	n := e.enableNamespace(t)
	router := e.router()
	second := newFakeUpstreamServer(t)
	second.setPublic("com.only:second")
	e.addMirror(t, "internal", second.URL, "")
	e.addMirror(t, "alias", n.mirror.UpstreamURL, "")
	// Another tenant's mirror is never asked.
	third := newFakeUpstreamServer(t)
	third.setPublic("com.only:third")
	e.regs.add(registries.Registry{TenantID: "t2", Kind: registries.KindMirror, Slug: "elsewhere", DisplayName: "elsewhere", UpstreamURL: third.URL})

	if body := requireText(t, deployTo(router, hostedSlug, "com.only", "second", "1.0.0"), http.StatusConflict); !strings.Contains(body, "internal") {
		t.Fatalf("artifact public on the second mirror: %s", body)
	}
	if rec := deployTo(router, hostedSlug, "com.only", "third", "1.0.0"); rec.Code != http.StatusCreated {
		t.Fatalf("artifact public on another tenant's mirror: %d %s", rec.Code, rec.Body.String())
	}
	if len(third.requests()) != 0 {
		t.Fatal("another tenant's mirror was asked")
	}
	// Three mirrors share the default upstream: it was asked once.
	if got := e.upstream.probesFor("com.only:second"); got != 1 {
		t.Fatalf("shared upstream asked %d times for one artifact, want 1", got)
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
	n := e.enableNamespace(t)
	e.gateway.UpstreamCredentials = credByID{"cred-1": "mirror-secret", "cred-2": "other-secret"}
	router := e.router()
	e.regs.mu.Lock()
	for i := range e.regs.rows {
		if e.regs.rows[i].ID == e.mirror {
			e.regs.rows[i].UpstreamCredentialID = "cred-1"
		}
	}
	e.regs.mu.Unlock()
	e.addMirror(t, "alias", n.mirror.UpstreamURL, "cred-2")

	mustDeploy(t, router, hostedSlug, "com.needs", "auth", "1.0.0")
	var auths []string
	for _, h := range e.upstream.requests() {
		if h.Path == "/com/needs/auth/maven-metadata.xml" {
			auths = append(auths, h.Authorization)
		}
	}
	slices.Sort(auths)
	if want := []string{"Bearer mirror-secret", "Bearer other-secret"}; !slices.Equal(auths, want) {
		t.Fatalf("probe requests carried %v, want %v", auths, want)
	}
}

// An administrator's override lets a public artifact through; the override says
// who set it and when, is audited, is per tenant and artifact, and can be
// removed.
func TestGuardrail_OverrideLetsAPublicArtifactThrough(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("com.requests:http", "com.numpy:arrays")

		if rec := deployTo(router, hostedSlug, "com.requests", "http", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("before the override: %d", rec.Code)
		}
		// Only registries:admin may set it.
		if rec := e.setOverride(router, tokenA, "com.requests:http"); rec.Code != http.StatusForbidden {
			t.Fatalf("override as a publisher: %d, want 403", rec.Code)
		}
		rec := e.setOverride(router, tokenAdmin, "com.Requests:HTTP")
		var o reservations.Override
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &o) != nil || o.Name != "com.requests:http" || o.OverrideBy == "" || o.OverrideAt.IsZero() {
			t.Fatalf("set override: %d %s", rec.Code, rec.Body.String())
		}
		events := e.auditEvents(audit.ActionShadowOverrideSet)
		if len(events) != 1 || !strings.Contains(events[0].Detail, `name="com.requests:http"`) || events[0].Actor == "" {
			t.Fatalf("override audit = %+v", events)
		}
		// A bare groupId is not a Maven name.
		if rec := e.setOverride(router, tokenAdmin, "com.requests"); rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusBadRequest {
			t.Fatalf("override of a bare group: %d", rec.Code)
		}

		probes := e.upstream.probesFor("com.requests:http")
		mustDeploy(t, router, hostedSlug, "com.requests", "http", "1.0.0")
		if e.upstream.probesFor("com.requests:http") != probes {
			t.Fatal("an artifact with an override was probed")
		}
		// The override is per artifact, and the artifact is recorded once it
		// is deployed: the mirrors refuse it from then on.
		if rec := deployTo(router, hostedSlug, "com.numpy", "arrays", "1.0.0"); rec.Code != http.StatusConflict {
			t.Fatalf("another public artifact: %d", rec.Code)
		}
		if rec := e.mirrorMetadata(router, "com.requests", "http"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved") {
			t.Fatalf("mirror after an overridden deploy: %d %s", rec.Code, rec.Body.String())
		}

		// Listing and removing it; the removal is audited.
		list := e.apiCall(router, http.MethodGet, "/shadow-overrides?ecosystem=maven", tokenAdmin, nil)
		if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"com.requests:http"`) {
			t.Fatalf("list: %d %s", list.Code, list.Body.String())
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=maven&name=com.requests:http", tokenAdmin, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("remove: %d", rec.Code)
		}
		if rec := e.apiCall(router, http.MethodDelete, "/shadow-overrides?ecosystem=maven&name=com.requests:http", tokenAdmin, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("second remove: %d", rec.Code)
		}
		if len(e.auditEvents(audit.ActionShadowOverrideRemove)) != 1 {
			t.Fatal("the removal was not audited")
		}
	})
}

// Reservations are groupId prefixes, which have no exact-name endpoint to ask:
// they only warn that the mirrors will refuse everything they cover, public
// artifacts included, and the exact-name override flag is refused on them. A
// public artifact under a reserved group is still checked when it is deployed,
// and an override covers it.
func TestGuardrail_PrefixReservationsOnlyWarn(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		regID := e.hosted
		e.upstream.setPublic("com.left:pad", "com.express:net")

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

		// A prefix: a warning, no refusal, and no probe, even when it covers a
		// public artifact.
		code, res := reserve("com.acme.tools", nil)
		if code != http.StatusCreated || len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnPublicPrefix || !strings.Contains(res.Warnings[0].Name, "com.acme.tools") {
			t.Fatalf("reserve com.acme.tools: %d %+v", code, res)
		}
		if n := len(e.auditEvents(audit.ActionGuardrailPublicPrefix)); n != 1 {
			t.Fatalf("prefix warnings audited = %d, want 1", n)
		}
		if code, res := reserve("com.left", nil); code != http.StatusCreated || len(res.Warnings) != 1 {
			t.Fatalf("reserve com.left (a public group): %d %+v", code, res)
		}
		if len(e.upstream.requests()) != 0 {
			t.Fatalf("a prefix reservation probed the upstream: %+v", e.upstream.requests())
		}

		// The override flag needs an exact name.
		if code, _ := reserve("com.other", map[string]any{"shadow_public_override": true}); code != http.StatusUnprocessableEntity {
			t.Fatalf("override flag on a prefix: %d, want 422", code)
		}
		// A malformed prefix is refused.
		if code, _ := reserve("com..tools", nil); code != http.StatusUnprocessableEntity {
			t.Fatalf("empty segment: %d, want 422", code)
		}

		// Under strict mode the reservation admits the group, the guardrail
		// still refuses a public artifact, and an override lets it through.
		e.setStrict(t, regID, true)
		if rec := deployTo(router, hostedSlug, "com.left", "pad", "1.0.0"); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "already public") {
			t.Fatalf("deploy of a reserved public artifact: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.setOverride(router, tokenAdmin, "com.left:pad"); rec.Code != http.StatusOK {
			t.Fatalf("override: %d", rec.Code)
		}
		mustDeploy(t, router, hostedSlug, "com.left", "pad", "1.0.0")
		mustDeploy(t, router, hostedSlug, "com.acme.tools.core", "x", "1.0.0")
	})
}

// A mirror serves a name that no hosted registry holds and no reservation
// covers; a reservation denies every group it covers on the mirrors of the
// whole tenant, whether or not anything was deployed.
func TestReservation_DeniesCoveredGroupsOnMirrors(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env, router http.Handler) {
		e.upstream.setPublic("org.contoso:sdk", "org.contosoextra:sdk")
		requireStatus(t, e.mirrorMetadata(router, "org.contoso", "sdk"), http.StatusOK)
		mustReserve(t, e, router, e.hosted, "org.contoso")
		for _, ga := range [][2]string{{"org.contoso", "sdk"}, {"org.contoso.deep", "sdk"}} {
			for name, rec := range map[string]*httptest.ResponseRecorder{
				"metadata": e.mirrorMetadata(router, ga[0], ga[1]),
				"jar":      e.mirrorJar(router, ga[0], ga[1]),
			} {
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved") {
					t.Errorf("%s of %s:%s through the mirror: %d %s, want the reservation's 403", name, ga[0], ga[1], rec.Code, rec.Body.String())
				}
			}
		}
		// Whole segments only.
		requireStatus(t, e.mirrorMetadata(router, "org.contosoextra", "sdk"), http.StatusOK)
	})
}

// A mirror with no upstream URL leaves nothing to ask, and a name that is not a
// groupId:artifactId is not asked about.
func TestProber_NothingToAsk(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t)
	res, err := n.prober.Probe(t.Context(), "org1", e.tenant, ecosystem.Maven, "org.public:lib")
	if err != nil || res.Outcome != reservations.ProbePublic {
		t.Fatalf("probe = %+v, %v, want the public org.public:lib found", res, err)
	}
	for _, name := range []string{"com.acme", "com.acme:", ":core", "com..acme:core", "com.acme:../core", "com.acme:co/re"} {
		before := len(e.upstream.requests())
		res, err := n.prober.Probe(t.Context(), "org1", e.tenant, ecosystem.Maven, name)
		if err != nil || res.Outcome != reservations.ProbeNotPublic || len(e.upstream.requests()) != before {
			t.Fatalf("probe of %q = %+v, %v, requests %d", name, res, err, len(e.upstream.requests())-before)
		}
	}

	e.regs.mu.Lock()
	for i := range e.regs.rows {
		if e.regs.rows[i].ID == e.mirror {
			e.regs.rows[i].UpstreamURL = ""
		}
	}
	e.regs.mu.Unlock()
	before := len(e.upstream.requests())
	res, err = n.prober.Probe(t.Context(), "org1", e.tenant, ecosystem.Maven, "org.public:lib")
	if err != nil || res.Outcome != reservations.ProbeNotPublic || len(e.upstream.requests()) != before {
		t.Fatalf("probe without an upstream = %+v, %v", res, err)
	}
}
