package mavenhosted_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// recordingGovernance is the hosted.Governance the tests wire in: it keeps
// every reported event.
type recordingGovernance struct {
	mu     sync.Mutex
	events []hosted.Event
}

func (r *recordingGovernance) Decide(context.Context, hosted.Request) (hosted.Decision, error) {
	return hosted.Decision{Allowed: true}, nil
}

func (r *recordingGovernance) Report(_ context.Context, ev hosted.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
	return nil
}

func (r *recordingGovernance) all() []hosted.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hosted.Event(nil), r.events...)
}

func (r *recordingGovernance) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = nil
}

// of returns the recorded events of a kind.
func (r *recordingGovernance) of(kind hosted.EventKind) []hosted.Event {
	var out []hosted.Event
	for _, ev := range r.all() {
		if ev.Kind == kind {
			out = append(out, ev)
		}
	}
	return out
}

// only returns the single event recorded since the last reset.
func (r *recordingGovernance) only(t *testing.T) hosted.Event {
	t.Helper()
	evs := r.all()
	if len(evs) != 1 {
		t.Fatalf("recorded %d events, want exactly one: %+v", len(evs), evs)
	}
	return evs[0]
}

// withGovernance wires a recording governance into the env's handler.
func withGovernance(e *env) *recordingGovernance {
	gov := &recordingGovernance{}
	e.handler.Governance = gov
	return gov
}

// actorIs reports whether the event was caused by the test user of the given
// kind (the Postgres env prefixes its user ids).
func actorIs(ev hosted.Event, kind string) bool {
	return ev.Actor == "user-"+kind || ev.Actor == "user-pg-"+kind
}

func header(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

// Generated maven-metadata.xml carries a strong ETag (the digest of the
// document), Last-Modified from its lastUpdated and a private, revalidating
// Cache-Control; If-None-Match and If-Modified-Since answer 304; the tag moves
// when a version is deployed and not on a repeated read or an upload that
// changes nothing.
func TestMetadata_ValidatorsAndConditionalGet(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		path := hostedURL + "/" + gaDir + "maven-metadata.xml"

		rec := get(router, path)
		requireStatus(t, rec, http.StatusOK)
		etag, lastModified := rec.Header().Get("ETag"), rec.Header().Get("Last-Modified")
		_, _, want256, _ := sums(rec.Body.Bytes())
		if etag != `"`+want256+`"` {
			t.Fatalf("ETag = %q, want the document's sha256", etag)
		}
		if lastModified == "" {
			t.Error("no Last-Modified")
		}
		if got := rec.Header().Get("Cache-Control"); got != "private, no-cache" {
			t.Errorf("Cache-Control = %q", got)
		}

		for name, h := range map[string]http.Header{
			"If-None-Match":      header("If-None-Match", etag),
			"weak If-None-Match": header("If-None-Match", "W/"+etag),
			"list":               header("If-None-Match", `"other", `+etag),
			"any":                header("If-None-Match", "*"),
			"If-Modified-Since":  header("If-Modified-Since", lastModified),
		} {
			cond := request(router, http.MethodGet, path, tokenA, nil, h)
			if cond.Code != http.StatusNotModified || cond.Body.Len() != 0 {
				t.Errorf("%s: status %d with %d body bytes, want an empty 304", name, cond.Code, cond.Body.Len())
			}
			if cond.Header().Get("ETag") != etag {
				t.Errorf("%s: 304 ETag = %q", name, cond.Header().Get("ETag"))
			}
		}
		stale := request(router, http.MethodGet, path, tokenA, nil, header("If-None-Match", `"stale"`))
		requireStatus(t, stale, http.StatusOK)

		head := request(router, http.MethodHead, path, tokenA, nil, nil)
		requireStatus(t, head, http.StatusOK)
		if head.Header().Get("ETag") != etag || head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
			t.Errorf("HEAD: %v, %d body bytes", head.Header(), head.Body.Len())
		}

		// A metadata upload that lists what is already available changes
		// nothing, and neither does a refused file.
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
		put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("different"))
		if again := get(router, path); again.Header().Get("ETag") != etag {
			t.Errorf("ETag moved without a change: %q -> %q", etag, again.Header().Get("ETag"))
		}

		// A checksum is another representation of the document, with a tag
		// of its own, and answers conditional requests too.
		sum := get(router, path+".sha1")
		requireStatus(t, sum, http.StatusOK)
		sumTag := sum.Header().Get("ETag")
		if sumTag == "" || sumTag == etag {
			t.Errorf("checksum ETag = %q, document ETag = %q", sumTag, etag)
		}
		requireStatus(t, request(router, http.MethodGet, path+".sha1", tokenA, nil, header("If-None-Match", sumTag)), http.StatusNotModified)

		// A new version changes the document and its tag.
		time.Sleep(1100 * time.Millisecond)
		deployRelease(t, router, "1.1.0")
		after := get(router, path)
		requireStatus(t, after, http.StatusOK)
		if after.Header().Get("ETag") == etag {
			t.Error("ETag did not change after a new version")
		}
		if after.Header().Get("Last-Modified") == lastModified {
			t.Error("Last-Modified did not move after a new version")
		}
		requireStatus(t, request(router, http.MethodGet, path, tokenA, nil, header("If-None-Match", etag)), http.StatusOK)
	})
}

// A deployed file answers a strong ETag (its sha256), Last-Modified,
// Accept-Ranges and conditional requests; HEAD answers the same headers without
// the body; Range and If-Range are served as partial content.
func TestFile_ValidatorsHeadAndRange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		path := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.jar")
		body := "jar-1.0.0"
		_, _, sha256, _ := sums([]byte(body))
		etag := `"` + sha256 + `"`

		rec := get(router, path)
		requireStatus(t, rec, http.StatusOK)
		for h, want := range map[string]string{"ETag": etag, "Accept-Ranges": "bytes", "Cache-Control": "private", "Content-Type": "application/java-archive"} {
			if got := rec.Header().Get(h); got != want {
				t.Errorf("%s = %q, want %q", h, got, want)
			}
		}
		lastModified := rec.Header().Get("Last-Modified")
		if lastModified == "" {
			t.Fatal("no Last-Modified")
		}

		for name, h := range map[string]http.Header{
			"If-None-Match":     header("If-None-Match", etag),
			"If-Modified-Since": header("If-Modified-Since", lastModified),
		} {
			cond := request(router, http.MethodGet, path, tokenA, nil, h)
			if cond.Code != http.StatusNotModified || cond.Body.Len() != 0 {
				t.Errorf("%s: %d with %d body bytes", name, cond.Code, cond.Body.Len())
			}
		}

		head := request(router, http.MethodHead, path, tokenA, nil, nil)
		requireStatus(t, head, http.StatusOK)
		if head.Body.Len() != 0 || head.Header().Get("Content-Length") != "9" || head.Header().Get("ETag") != etag || head.Header().Get("Accept-Ranges") != "bytes" {
			t.Errorf("HEAD: %v, %d body bytes", head.Header(), head.Body.Len())
		}
		requireStatus(t, request(router, http.MethodHead, path, tokenA, nil, header("If-None-Match", etag)), http.StatusNotModified)

		part := request(router, http.MethodGet, path, tokenA, nil, header("Range", "bytes=4-8"))
		requireStatus(t, part, http.StatusPartialContent)
		if part.Body.String() != "1.0.0" || part.Header().Get("Content-Range") != "bytes 4-8/9" {
			t.Errorf("range: %q, Content-Range %q", part.Body.String(), part.Header().Get("Content-Range"))
		}
		suffix := request(router, http.MethodGet, path, tokenA, nil, header("Range", "bytes=-5"))
		requireStatus(t, suffix, http.StatusPartialContent)
		if suffix.Body.String() != "1.0.0" {
			t.Errorf("suffix range: %q", suffix.Body.String())
		}
		matching := request(router, http.MethodGet, path, tokenA, nil, header("Range", "bytes=0-2", "If-Range", etag))
		requireStatus(t, matching, http.StatusPartialContent)
		if matching.Body.String() != "jar" {
			t.Errorf("If-Range match: %q", matching.Body.String())
		}
		changed := request(router, http.MethodGet, path, tokenA, nil, header("Range", "bytes=0-2", "If-Range", `"stale"`))
		requireStatus(t, changed, http.StatusOK)
		if changed.Body.String() != body {
			t.Errorf("If-Range mismatch should send the whole file, got %q", changed.Body.String())
		}
		requireStatus(t, request(router, http.MethodGet, path, tokenA, nil, header("Range", "bytes=100-200")), http.StatusRequestedRangeNotSatisfiable)

		// A checksum sidecar has a tag of its own and a HEAD.
		sum := request(router, http.MethodHead, path+".sha1", tokenA, nil, nil)
		requireStatus(t, sum, http.StatusOK)
		if sum.Header().Get("ETag") == etag || sum.Header().Get("Content-Length") != "40" {
			t.Errorf("sidecar HEAD: %v", sum.Header())
		}
	})
}

// Gradle module metadata, the files Maven 4 asks for and a file that is only
// staged: the .module file is stored and served verbatim as JSON, the
// prefixes file is a definite 404 on GET and HEAD, and nothing of a half
// deployed version is served or listed.
func TestServe_ModuleMetadataPrefixesAndHalfDeployedVersions(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		module := `{"formatVersion":"1.1","component":{"group":"com.acme","module":"billing","version":"1.0.0"}}`
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.pom"), []byte("<project/>"))
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.module"), []byte(module))
		modulePath := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.module")

		// Staged: not served, not listed.
		requireStatus(t, get(router, modulePath), http.StatusNotFound)
		requireStatus(t, request(router, http.MethodHead, modulePath, tokenA, nil, nil), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/"+gaDir+"maven-metadata.xml"), http.StatusNotFound)

		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.jar"), []byte("jar"))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
		rec := get(router, modulePath)
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != module || rec.Header().Get("Content-Type") != "application/json" {
			t.Errorf("module: %q (%s)", rec.Body.String(), rec.Header().Get("Content-Type"))
		}
		if doc := readMetadata(t, router, gaDir+"maven-metadata.xml"); len(doc.Versioning.Versions) != 1 {
			t.Errorf("listed versions = %v", doc.Versioning.Versions)
		}

		for _, method := range []string{http.MethodGet, http.MethodHead} {
			for _, p := range []string{".meta/prefixes.txt", ".meta/other.txt", "archetype-catalog.xml"} {
				requireStatus(t, request(router, method, hostedURL+"/"+p, tokenA, nil, nil), http.StatusNotFound)
			}
		}
	})
}

// A bearer token and a token in the user name of a Basic header are accepted
// as well as the Basic password; a wrong one is a 401 with the Basic challenge
// and never echoed.
func TestAuth_CredentialStyles(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		path := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.jar")

		bearer := request(router, http.MethodGet, path, "", nil, header("Authorization", "Bearer "+tokenA))
		requireStatus(t, bearer, http.StatusOK)
		bearerPut := request(router, http.MethodPut, hostedURL+"/"+filePath("2.0.0", "billing-2.0.0.pom"), "", []byte("<p/>"), header("Authorization", "Bearer "+tokenA))
		requireStatus(t, bearerPut, http.StatusCreated)

		requireStatus(t, request(router, http.MethodGet, path, "", nil, nil), http.StatusUnauthorized)
		tokenAsUser := request(router, http.MethodGet, path, "", nil, header("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(tokenA+":"))))
		requireStatus(t, tokenAsUser, http.StatusOK)

		wrong := request(router, http.MethodGet, path, "", nil, header("Authorization", "Bearer kurra_wrong"))
		requireStatus(t, wrong, http.StatusUnauthorized)
		if got := wrong.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Basic ") || strings.Contains(wrong.Body.String(), "kurra_wrong") {
			t.Errorf("WWW-Authenticate = %q, body %q", got, wrong.Body.String())
		}
	})
}

// Downloads are metered through the governance seam with the bytes served; a
// HEAD, a 304, a checksum and a miss are not downloads.
func TestFile_DownloadsAreMetered(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		gov := withGovernance(e)
		router := e.router()
		deployRelease(t, router, "1.0.0")
		path := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.jar")
		_, _, sha256, _ := sums([]byte("jar-1.0.0"))
		gov.reset()

		requireStatus(t, get(router, path), http.StatusOK)
		reads := gov.of(hosted.EventRead)
		if len(reads) != 1 || reads[0].Bytes != 9 || reads[0].Name != "com.acme:billing" || reads[0].Version != "1.0.0" || reads[0].Registry.ID != e.hosted {
			t.Fatalf("reads after a GET: %+v", reads)
		}

		requireStatus(t, request(router, http.MethodHead, path, tokenA, nil, nil), http.StatusOK)
		requireStatus(t, request(router, http.MethodGet, path, tokenA, nil, header("If-None-Match", `"`+sha256+`"`)), http.StatusNotModified)
		requireStatus(t, get(router, path+".sha1"), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/"+gaDir+"maven-metadata.xml"), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/"+filePath("9.9.9", "billing-9.9.9.jar")), http.StatusNotFound)
		if got := gov.of(hosted.EventRead); len(got) != 1 {
			t.Fatalf("a HEAD, 304, checksum, metadata or miss was metered: %+v", got)
		}

		requireStatus(t, request(router, http.MethodGet, path, tokenA, nil, header("Range", "bytes=0-2")), http.StatusPartialContent)
		reads = gov.of(hosted.EventRead)
		if len(reads) != 2 || reads[1].Bytes != 3 {
			t.Fatalf("reads after a ranged GET: %+v", reads)
		}
	})
}

// Every write is audited: each file a deploy stores (and one it found already
// stored), the version becoming available, and each refusal with the reason the
// client was told.
func TestAudit_DeploySuccessAndRefusals(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		gov := withGovernance(e)
		router := e.router()
		pom, jar := []byte("<project>1.0.0</project>"), []byte("jar-bytes")
		pomPath, jarPath := filePath("1.0.0", "billing-1.0.0.pom"), filePath("1.0.0", "billing-1.0.0.jar")

		mustPut(t, router, pomPath, pom)
		ev := gov.only(t)
		if ev.Kind != hosted.EventChange || ev.Action != "hosted.deploy_file" || ev.Outcome != hosted.OutcomeSuccess ||
			ev.Name != "com.acme:billing" || ev.Version != "1.0.0" || !actorIs(ev, "a") ||
			!strings.Contains(ev.Detail, `file="`+pomPath+`"`) || !strings.Contains(ev.Detail, "changed=true") {
			t.Fatalf("deploy event: %+v", ev)
		}

		// An identical re-run changes nothing and says so.
		gov.reset()
		mustPut(t, router, pomPath, pom)
		if ev = gov.only(t); !strings.Contains(ev.Detail, "changed=false") {
			t.Fatalf("re-run event: %+v", ev)
		}

		mustPut(t, router, jarPath, jar)
		gov.reset()
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
		ev = gov.only(t)
		if ev.Kind != hosted.EventPublish || ev.Name != "com.acme:billing" || ev.Version != "1.0.0" || ev.Outcome != hosted.OutcomeSuccess {
			t.Fatalf("commit event: %+v", ev)
		}

		refused := func(name string, status int, outcome, reason string, send func() *httptest.ResponseRecorder) hosted.Event {
			t.Helper()
			gov.reset()
			if got := send(); got.Code != status {
				t.Fatalf("%s: status = %d, want %d (%s)", name, got.Code, status, got.Body.String())
			}
			ev := gov.only(t)
			if ev.Kind != hosted.EventRefused || ev.Outcome != outcome || !strings.Contains(ev.Detail, `operation="deploy"`) ||
				!strings.Contains(ev.Detail, "status="+strconv.Itoa(status)) || !strings.Contains(ev.Detail, reason) {
				t.Fatalf("%s: event %+v", name, ev)
			}
			return ev
		}

		refused("different bytes at a published path", http.StatusConflict, hosted.OutcomeConflict, "already deployed with different content", func() *httptest.ResponseRecorder {
			return put(router, hostedURL+"/"+jarPath, tokenA, []byte("rebuilt"))
		})
		refused("a checksum that does not match", http.StatusBadRequest, hosted.OutcomeRefused, "does not match", func() *httptest.ResponseRecorder {
			return put(router, hostedURL+"/"+jarPath+".sha1", tokenA, []byte(strings.Repeat("0", 40)))
		})
		refused("a path outside the layout", http.StatusBadRequest, hosted.OutcomeRefused, "not a Maven 2 repository layout path", func() *httptest.ResponseRecorder {
			return put(router, hostedURL+"/.meta/prefixes.txt", tokenA, []byte("x"))
		})
		ev = refused("a token that may not deploy", http.StatusForbidden, hosted.OutcomeRefused, string(rbac.PermissionMavenPublish), func() *httptest.ResponseRecorder {
			return put(router, hostedURL+"/"+filePath("2.0.0", "billing-2.0.0.pom"), tokenReader, []byte("x"))
		})
		if ev.Name != "com.acme:billing" || ev.Version != "2.0.0" || !actorIs(ev, "reader") {
			t.Errorf("the refused deploy names %q %q by %q", ev.Name, ev.Version, ev.Actor)
		}
		mustPut(t, router, filePath("3.0.0", "billing-3.0.0.pom"), []byte("<p/>"))
		refused("another principal's staged version", http.StatusConflict, hosted.OutcomeConflict, "another principal", func() *httptest.ResponseRecorder {
			return request(router, http.MethodPut, hostedURL+"/"+filePath("3.0.0", "billing-3.0.0.jar"), tokenB, []byte("x"), nil)
		})

		e.ent.licensed.Store(false)
		refused("a lapsed license", http.StatusForbidden, hosted.OutcomeRefused, "not licensed", func() *httptest.ResponseRecorder {
			return put(router, hostedURL+"/"+filePath("4.0.0", "billing-4.0.0.pom"), tokenA, []byte("x"))
		})
	})
}

// A write method the layout does not use is a 405 that names the methods the
// registry has and, for DELETE, where removal is done; it is audited on a
// hosted registry and changes nothing.
func TestAudit_UnsupportedMethods(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		gov := withGovernance(e)
		router := e.router()
		deployRelease(t, router, "1.0.0")
		path := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.jar")

		for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
			gov.reset()
			rec := request(router, method, path, tokenA, nil, nil)
			requireStatus(t, rec, http.StatusMethodNotAllowed)
			if rec.Header().Get("Allow") != "GET, HEAD, PUT" {
				t.Errorf("%s: Allow = %q", method, rec.Header().Get("Allow"))
			}
			if method == http.MethodDelete && !strings.Contains(rec.Body.String(), "admin API") {
				t.Errorf("DELETE does not say where removal is done: %q", rec.Body.String())
			}
			ev := gov.only(t)
			if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeUnsupported || ev.Name != "com.acme:billing" || ev.Version != "1.0.0" ||
				!strings.Contains(ev.Detail, method) {
				t.Errorf("%s: event %+v", method, ev)
			}
		}
		if got := get(router, path); got.Body.String() != "jar-1.0.0" {
			t.Fatalf("the file changed: %q", got.Body.String())
		}

		// A mirror takes no writes and audits nothing; the permission still
		// decides between 403 and 405.
		gov.reset()
		mirror := "/maven/" + mirrorSlug + "/org/public/lib/1.0/lib-1.0.jar"
		requireStatus(t, request(router, http.MethodDelete, mirror, tokenA, nil, nil), http.StatusMethodNotAllowed)
		requireStatus(t, request(router, http.MethodDelete, mirror, tokenReader, nil, nil), http.StatusForbidden)
		requireStatus(t, put(router, mirror, tokenA, []byte("x")), http.StatusMethodNotAllowed)
		requireStatus(t, put(router, mirror, tokenReader, []byte("x")), http.StatusForbidden)
		if got := gov.all(); len(got) != 0 {
			t.Fatalf("a mirror write was audited: %+v", got)
		}
	})
}

// The admin removal and promotion are audited, a refused attempt included, and
// both keep working under a lapsed license.
func TestAudit_AdminRemovalAndPromotion(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		gov := withGovernance(e)
		router := e.router()
		admin := "/api/v1/tenants/" + e.tenant + "/registries/" + e.hosted + "/maven-packages/com.acme/billing/"
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.pom"), []byte("<p/>"))
		gov.reset()

		rec := adminRequest(router, http.MethodPost, admin+"1.0.0:promote", tokenA)
		requireStatus(t, rec, http.StatusForbidden)
		ev := gov.only(t)
		if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused || ev.Name != "com.acme:billing" || ev.Version != "1.0.0" ||
			!strings.Contains(ev.Detail, `operation="promote"`) || !strings.Contains(ev.Detail, string(rbac.PermissionRegistriesAdmin)) {
			t.Fatalf("refused promotion: %+v", ev)
		}

		e.ent.licensed.Store(false)
		gov.reset()
		requireStatus(t, adminRequest(router, http.MethodPost, admin+"1.0.0:promote", tokenAdmin), http.StatusOK)
		ev = gov.only(t)
		if ev.Kind != hosted.EventPublish || ev.Version != "1.0.0" || !actorIs(ev, "admin") || !strings.Contains(ev.Detail, "promoted_by_admin=true") {
			t.Fatalf("promotion: %+v", ev)
		}

		gov.reset()
		requireStatus(t, adminRequest(router, http.MethodDelete, admin+"9.9.9", tokenAdmin), http.StatusNotFound)
		if ev := gov.only(t); ev.Kind != hosted.EventRefused || !strings.Contains(ev.Detail, `operation="remove"`) {
			t.Fatalf("removal of a missing version: %+v", ev)
		}
		gov.reset()
		requireStatus(t, adminRequest(router, http.MethodDelete, admin+"1.0.0", tokenReader), http.StatusForbidden)
		if ev := gov.only(t); ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused {
			t.Fatalf("removal without permission: %+v", ev)
		}
		// A deployer may publish but not remove: that needs maven:delete.
		gov.reset()
		requireStatus(t, adminRequest(router, http.MethodDelete, admin+"1.0.0", tokenA), http.StatusForbidden)
		if ev := gov.only(t); ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused || !strings.Contains(ev.Detail, string(rbac.PermissionMavenDelete)) {
			t.Fatalf("removal by a deployer: %+v", ev)
		}
		gov.reset()
		requireStatus(t, adminRequest(router, http.MethodDelete, admin+"1.0.0", tokenAdmin), http.StatusNoContent)
		if ev := gov.only(t); ev.Kind != hosted.EventDelete || ev.Name != "com.acme:billing" || ev.Version != "1.0.0" || !actorIs(ev, "admin") {
			t.Fatalf("removal: %+v", ev)
		}
	})
}
