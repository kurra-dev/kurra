package gomodhosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
)

// recorder is a hosted.Governance that keeps every event.
type recorder struct {
	mu     sync.Mutex
	events []hosted.Event
}

func (r *recorder) Decide(context.Context, hosted.Request) (hosted.Decision, error) {
	return hosted.Decision{Allowed: true}, nil
}

func (r *recorder) Report(_ context.Context, ev hosted.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
	return nil
}

func (r *recorder) all() []hosted.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hosted.Event(nil), r.events...)
}

// last returns the most recent event and fails if there is none.
func (r *recorder) last(t *testing.T) hosted.Event {
	t.Helper()
	evs := r.all()
	if len(evs) == 0 {
		t.Fatal("no event was reported")
	}
	return evs[len(evs)-1]
}

func (r *recorder) count(kind hosted.EventKind) int {
	n := 0
	for _, ev := range r.all() {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

// uploadFields posts a module with extra form fields.
func (e *env) uploadFields(t *testing.T, router http.Handler, token, modulePath, version string, zipBytes []byte, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range map[string]string{"module": modulePath, "version": version} {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	part, err := mw.CreateFormFile("zip", "module.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(zipBytes); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, e.uploadPath(e.hosted), &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return serve(router, req)
}

// do sends an authenticated request with the given method and headers.
func do(router http.Handler, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer kurra_test")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return serve(router, req)
}

func strongETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// Every document carries a strong ETag of its bytes and a private,
// revalidating Cache-Control, so a conditional request is a 304 and a new
// version changes the list's and @latest's validators.
func TestFidelity_ValidatorsAndConditionalGet(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))

		for _, rest := range []string{"@v/list", "@latest", "@v/v1.0.0.info", "@v/v1.0.0.mod", "@v/v1.0.0.zip"} {
			path := goPath(hostedSlug, testModule+"/"+rest)
			rec := get(router, path)
			requireStatus(t, rec, http.StatusOK)
			etag := rec.Header().Get("ETag")
			if !strings.HasPrefix(etag, `"`) || strings.HasPrefix(etag, "W/") {
				t.Errorf("%s: ETag = %q, want a strong tag", rest, etag)
			}
			cc := rec.Header().Get("Cache-Control")
			if cc != "private, no-cache" || strings.Contains(cc, "public") {
				t.Errorf("%s: Cache-Control = %q, want private, no-cache", rest, cc)
			}
			if !strings.HasSuffix(rest, ".zip") && etag != strongETag(rec.Body.Bytes()) {
				t.Errorf("%s: ETag %s is not the digest of the body", rest, etag)
			}

			cond := do(router, http.MethodGet, path, map[string]string{"If-None-Match": etag})
			requireStatus(t, cond, http.StatusNotModified)
			if cond.Body.Len() != 0 || cond.Header().Get("ETag") != etag {
				t.Errorf("%s: 304 body %q ETag %q", rest, cond.Body.String(), cond.Header().Get("ETag"))
			}
			stale := do(router, http.MethodGet, path, map[string]string{"If-None-Match": `"other"`})
			requireStatus(t, stale, http.StatusOK)
		}

		list := moduleListPath(testModule)
		before := get(router, list).Header().Get("ETag")
		latestBefore := get(router, goPath(hostedSlug, testModule+"/@latest")).Header().Get("ETag")
		e.mustUpload(t, router, testModule, "v1.1.0", buildModuleZip(t, testModule, "v1.1.0"))
		if after := get(router, list).Header().Get("ETag"); after == before {
			t.Error("the list ETag did not change after a new version")
		}
		if after := get(router, goPath(hostedSlug, testModule+"/@latest")).Header().Get("ETag"); after == latestBefore {
			t.Error("the @latest ETag did not change after a new release")
		}
	})
}

func moduleListPath(modulePath string) string {
	return goPath(hostedSlug, modulePath+"/@v/list")
}

// A HEAD is answered with the headers of the GET and no body, on every
// hosted route.
func TestFidelity_Head(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")
		e.mustUpload(t, router, testModule, "v1.0.0", zipBytes)

		for _, rest := range []string{"@v/list", "@latest", "@v/v1.0.0.info", "@v/v1.0.0.mod", "@v/v1.0.0.zip"} {
			path := goPath(hostedSlug, testModule+"/"+rest)
			full := get(router, path)
			head := do(router, http.MethodHead, path, nil)
			requireStatus(t, head, http.StatusOK)
			if head.Body.Len() != 0 {
				t.Errorf("%s: HEAD returned a body", rest)
			}
			if head.Header().Get("ETag") != full.Header().Get("ETag") {
				t.Errorf("%s: HEAD ETag %q, GET ETag %q", rest, head.Header().Get("ETag"), full.Header().Get("ETag"))
			}
			if got, want := head.Header().Get("Content-Length"), strconv.Itoa(full.Body.Len()); got != want {
				t.Errorf("%s: HEAD Content-Length = %q, want %s", rest, got, want)
			}
		}
		requireStatus(t, do(router, http.MethodHead, goPath(hostedSlug, testModule+"/@v/v9.9.9.zip"), nil), http.StatusNotFound)
	})
}

// A mirror streams from its upstream and has no HEAD.
func TestFidelity_MirrorHeadIs405(t *testing.T) {
	e := newEnv(t)
	rec := do(e.router(), http.MethodHead, goPath(mirrorSlug, "example.com/mirrored/@v/list"), nil)
	requireStatus(t, rec, http.StatusMethodNotAllowed)
	if rec.Header().Get("Allow") != "GET" {
		t.Errorf("Allow = %q, want GET", rec.Header().Get("Allow"))
	}
	if e.upstreamHits.Load() != 0 {
		t.Error("a HEAD reached the upstream")
	}
}

// A zip answers Range, If-Range and conditional requests from the version
// row's validators: the ETag is the zip's sha256.
func TestFidelity_ZipRange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")
		e.mustUpload(t, router, testModule, "v1.0.0", zipBytes)
		path := moduleURL(hostedSlug, testModule, "v1.0.0.zip")

		full := get(router, path)
		sum := sha256.Sum256(zipBytes)
		if got, want := full.Header().Get("ETag"), `"`+hex.EncodeToString(sum[:])+`"`; got != want {
			t.Fatalf("zip ETag = %q, want %q", got, want)
		}
		if full.Header().Get("Accept-Ranges") != "bytes" || full.Header().Get("Last-Modified") == "" {
			t.Errorf("headers = %v, want Accept-Ranges and Last-Modified", full.Header())
		}

		part := do(router, http.MethodGet, path, map[string]string{"Range": "bytes=10-29"})
		requireStatus(t, part, http.StatusPartialContent)
		if !bytes.Equal(part.Body.Bytes(), zipBytes[10:30]) {
			t.Errorf("range body = %d bytes, want zip[10:30]", part.Body.Len())
		}
		if got, want := part.Header().Get("Content-Range"), "bytes 10-29/"+strconv.Itoa(len(zipBytes)); got != want {
			t.Errorf("Content-Range = %q, want %q", got, want)
		}
		suffix := do(router, http.MethodGet, path, map[string]string{"Range": "bytes=-5"})
		requireStatus(t, suffix, http.StatusPartialContent)
		if !bytes.Equal(suffix.Body.Bytes(), zipBytes[len(zipBytes)-5:]) {
			t.Error("suffix range body differs")
		}
		beyond := do(router, http.MethodGet, path, map[string]string{"Range": "bytes=" + strconv.Itoa(len(zipBytes)+10) + "-"})
		requireStatus(t, beyond, http.StatusRequestedRangeNotSatisfiable)

		// A Range with a validator that no longer matches is the whole zip.
		whole := do(router, http.MethodGet, path, map[string]string{"Range": "bytes=0-9", "If-Range": `"stale"`})
		requireStatus(t, whole, http.StatusOK)
		if !bytes.Equal(whole.Body.Bytes(), zipBytes) {
			t.Error("a failed If-Range did not return the whole zip")
		}
	})
}

// Reads are metered through the governance seam with the bytes served; a HEAD
// or a 304 serves nothing and is not a read.
func TestFidelity_ReadsAreMetered(t *testing.T) {
	e := newEnv(t)
	rec := &recorder{}
	e.handler.Governance = rec
	router := e.router()
	zipBytes := buildModuleZip(t, testModule, "v1.0.0")
	e.mustUpload(t, router, testModule, "v1.0.0", zipBytes)
	reads := func() []hosted.Event {
		var out []hosted.Event
		for _, ev := range rec.all() {
			if ev.Kind == hosted.EventRead {
				out = append(out, ev)
			}
		}
		return out
	}

	zipPath := moduleURL(hostedSlug, testModule, "v1.0.0.zip")
	got := get(router, zipPath)
	if evs := reads(); len(evs) != 1 || evs[0].Bytes != int64(len(zipBytes)) || evs[0].Registry.ID != e.hosted {
		t.Fatalf("after a zip GET: reads = %+v, want one of %d bytes", evs, len(zipBytes))
	}
	list := get(router, moduleListPath(testModule))
	if evs := reads(); len(evs) != 2 || evs[1].Bytes != int64(list.Body.Len()) {
		t.Fatalf("after a list GET: reads = %+v", evs)
	}
	do(router, http.MethodHead, zipPath, nil)
	do(router, http.MethodGet, zipPath, map[string]string{"If-None-Match": got.Header().Get("ETag")})
	do(router, http.MethodGet, goPath(hostedSlug, testModule+"/@v/v9.9.9.mod"), nil)
	if evs := reads(); len(evs) != 2 {
		t.Fatalf("a HEAD, a 304 and a 404 were metered: %+v", evs)
	}
	part := do(router, http.MethodGet, zipPath, map[string]string{"Range": "bytes=0-99"})
	if evs := reads(); len(evs) != 3 || evs[2].Bytes != int64(part.Body.Len()) || part.Body.Len() == 0 {
		t.Fatalf("a range read: reads = %+v", evs)
	}
}

// Without a governance seam reads are metered straight to the usage recorder.
func TestFidelity_ReadsAreMeteredWithoutGovernance(t *testing.T) {
	e := newEnv(t)
	u := &countingUsage{}
	e.handler.Usage = u
	router := e.router()
	e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
	requireStatus(t, get(router, moduleListPath(testModule)), http.StatusOK)
	requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.info")), http.StatusOK)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.calls != 2 || u.ecosystem != "go" {
		t.Fatalf("usage calls = %d (ecosystem %q), want 2 under the registry's ecosystem go", u.calls, u.ecosystem)
	}
}

type countingUsage struct {
	fakeUsageStore
	mu        sync.Mutex
	calls     int
	ecosystem string
}

func (c *countingUsage) RecordRequest(_ context.Context, _, ecosystem string, _ int64, _ bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.ecosystem = ecosystem
	return nil
}

// .info reports the commit time the uploader gave, else the time the
// version was published.
func TestFidelity_InfoTime(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		before := time.Now().Add(-2 * time.Second)
		const commit = "2024-03-04T05:06:07Z"
		rec := e.uploadFields(t, router, "kurra_test", testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"), map[string]string{"time": commit})
		requireStatus(t, rec, http.StatusCreated)
		e.mustUpload(t, router, testModule, "v1.1.0", buildModuleZip(t, testModule, "v1.1.0"))

		infoTime := func(version string) time.Time {
			t.Helper()
			rec := get(router, moduleURL(hostedSlug, testModule, version+".info"))
			requireStatus(t, rec, http.StatusOK)
			var doc struct {
				Version string
				Time    time.Time
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || doc.Version != version {
				t.Fatalf("%s.info = %s", version, rec.Body.String())
			}
			return doc.Time
		}
		if got := infoTime("v1.0.0"); !got.Equal(time.Date(2024, 3, 4, 5, 6, 7, 0, time.UTC)) {
			t.Errorf("v1.0.0 Time = %s, want the recorded commit time", got)
		}
		if got := infoTime("v1.1.0"); got.Before(before) || got.After(time.Now().Add(time.Minute)) {
			t.Errorf("v1.1.0 Time = %s, want about now", got)
		}
		// @latest reports the same document as its version's .info.
		latest := get(router, goPath(hostedSlug, testModule+"/@latest"))
		info := get(router, moduleURL(hostedSlug, testModule, "v1.1.0.info"))
		if latest.Body.String() != info.Body.String() {
			t.Errorf("@latest = %s, .info = %s", latest.Body.String(), info.Body.String())
		}

		bad := e.uploadFields(t, router, "kurra_test", testModule, "v1.2.0", buildModuleZip(t, testModule, "v1.2.0"), map[string]string{"time": "yesterday"})
		requireStatus(t, bad, http.StatusBadRequest)
	})
}

// A pseudo-version is refused unless the uploader says it is meant, is left
// out of the list, and is what @latest answers only when there is no tagged
// version, choosing by time and not by version order.
func TestFidelity_PseudoVersions(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const (
			olderByTime = "v1.2.4-0.20190101000000-bbbbbbbbbbbb" // higher by semver
			newerByTime = "v0.0.0-20200101000000-aaaaaaaaaaaa"
		)
		refused := e.uploadFields(t, router, "kurra_test", testModule, newerByTime, buildModuleZip(t, testModule, newerByTime), nil)
		requireStatus(t, refused, http.StatusBadRequest)
		if !strings.Contains(refused.Body.String(), "allow_pseudo") {
			t.Errorf("body = %s, want allow_pseudo named", refused.Body.String())
		}
		for v, commit := range map[string]string{olderByTime: "2019-01-01T00:00:00Z", newerByTime: "2020-01-01T00:00:00Z"} {
			rec := e.uploadFields(t, router, "kurra_test", testModule, v, buildModuleZip(t, testModule, v), map[string]string{"allow_pseudo": "true", "time": commit})
			requireStatus(t, rec, http.StatusCreated)
		}

		latest := func() string {
			t.Helper()
			rec := get(router, goPath(hostedSlug, testModule+"/@latest"))
			requireStatus(t, rec, http.StatusOK)
			var doc struct{ Version string }
			if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
				t.Fatal(err)
			}
			return doc.Version
		}
		if got := latest(); got != newerByTime {
			t.Errorf("@latest = %s, want the most recent pseudo-version %s", got, newerByTime)
		}
		if got := get(router, moduleListPath(testModule)).Body.String(); got != "" {
			t.Errorf("@v/list = %q, want no pseudo-versions", got)
		}
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, newerByTime+".zip")), http.StatusOK)

		e.mustUpload(t, router, testModule, "v1.0.0-rc.1", buildModuleZip(t, testModule, "v1.0.0-rc.1"))
		if got := latest(); got != "v1.0.0-rc.1" {
			t.Errorf("@latest = %s, want the prerelease over a pseudo-version", got)
		}
		e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
		if got := latest(); got != "v1.0.0" {
			t.Errorf("@latest = %s, want the release", got)
		}
		if got := get(router, moduleListPath(testModule)).Body.String(); got != "v1.0.0-rc.1\nv1.0.0\n" {
			t.Errorf("@v/list = %q", got)
		}
	})
}

// retract and Deprecated are flags the client reads from go.mod: kurra lists
// and serves a retracted version like any other and never hides it.
func TestFidelity_RetractedAndDeprecatedStayServed(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
		goMod := "// Deprecated: use example.com/acme/bar.\nmodule " + testModule + "\n\ngo 1.21\n\nretract v1.0.0 // broken\n"
		e.mustUpload(t, router, testModule, "v1.1.0", buildModuleZipFiles(t, testModule, "v1.1.0", map[string]string{"go.mod": goMod, "foo.go": "package foo\n"}))

		if got := get(router, moduleListPath(testModule)).Body.String(); got != "v1.0.0\nv1.1.0\n" {
			t.Errorf("@v/list = %q, want the retracted version listed", got)
		}
		for _, file := range []string{"v1.0.0.info", "v1.0.0.mod", "v1.0.0.zip"} {
			requireStatus(t, get(router, moduleURL(hostedSlug, testModule, file)), http.StatusOK)
		}
		mod := get(router, moduleURL(hostedSlug, testModule, "v1.1.0.mod"))
		if mod.Body.String() != goMod {
			t.Errorf("v1.1.0.mod = %q, want the go.mod as uploaded, directives intact", mod.Body.String())
		}
	})
}

// A query that is not a version a hosted registry holds says so.
func TestFidelity_NonVersionQueryExplains(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
	rec := get(router, moduleURL(hostedSlug, testModule, "master.info"))
	requireStatus(t, rec, http.StatusNotFound)
	if !strings.Contains(rec.Body.String(), "branch, commit") {
		t.Errorf("body = %q, want the limit explained", rec.Body.String())
	}
}

// A 401 carries a Basic challenge, which is what makes the go command send
// its netrc credentials.
func TestFidelity_UnauthorizedChallenges(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	for _, token := range []string{"", "wrong"} {
		rec := getWithToken(router, goPath(hostedSlug, testModule+"/@v/list"), token)
		requireStatus(t, rec, http.StatusUnauthorized)
		if got := rec.Header().Get("WWW-Authenticate"); got != `Basic realm="kurra"` {
			t.Errorf("token %q: WWW-Authenticate = %q", token, got)
		}
	}
}

// The protocol has no writes: each write method is a 405 that changes
// nothing, audited on a hosted registry.
func TestFidelity_WriteMethodsAreUnsupported(t *testing.T) {
	e := newEnv(t)
	rec := &recorder{}
	e.handler.Governance = rec
	router := e.router()
	e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
	published := len(rec.all())

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		resp := do(router, method, moduleURL(hostedSlug, testModule, "v1.0.0.zip"), nil)
		requireStatus(t, resp, http.StatusMethodNotAllowed)
		if resp.Header().Get("Allow") != "GET, HEAD" || !strings.Contains(resp.Body.String(), "go-modules") {
			t.Errorf("%s: Allow %q body %q", method, resp.Header().Get("Allow"), resp.Body.String())
		}
		ev := rec.last(t)
		if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeUnsupported || !strings.Contains(ev.Detail, method) {
			t.Errorf("%s: event = %+v, want an unsupported refusal", method, ev)
		}
	}
	if len(rec.all()) != published+4 {
		t.Errorf("events = %d, want one per attempt", len(rec.all())-published)
	}
	requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusOK)

	// A mirror answers the same and audits nothing.
	n := len(rec.all())
	resp := do(router, http.MethodPut, goPath(mirrorSlug, "example.com/mirrored/@v/v1.0.0.zip"), nil)
	requireStatus(t, resp, http.StatusMethodNotAllowed)
	if len(rec.all()) != n || e.upstreamHits.Load() != 0 {
		t.Errorf("a write to a mirror was audited or reached the upstream")
	}
}

// Every upload, accepted or refused, is audited with the registry and, once
// read, the module and version it named.
func TestFidelity_UploadsAreAudited(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		rec := &recorder{}
		e.handler.Governance = rec
		router := e.router()
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")

		requireStatus(t, e.upload(t, router, e.hosted, testModule, "v1.0.0", zipBytes), http.StatusCreated)
		ev := rec.last(t)
		sum := sha256.Sum256(zipBytes)
		if ev.Kind != hosted.EventPublish || ev.Name != testModule || ev.Version != "v1.0.0" || ev.Outcome != hosted.OutcomeSuccess ||
			ev.Registry.ID != e.hosted || ev.Actor == "" || ev.Bytes != int64(len(zipBytes)) || !strings.Contains(ev.Detail, hex.EncodeToString(sum[:])) {
			t.Fatalf("publish event = %+v", ev)
		}

		type refusal struct {
			name    string
			do      func() *httptest.ResponseRecorder
			status  int
			outcome string
			module  string
			version string
		}
		cases := []refusal{
			{"duplicate", func() *httptest.ResponseRecorder {
				return e.upload(t, router, e.hosted, testModule, "v1.0.0", zipBytes)
			}, http.StatusConflict, hosted.OutcomeConflict, testModule, "v1.0.0"},
			{"invalid version", func() *httptest.ResponseRecorder {
				return e.upload(t, router, e.hosted, testModule, "1.0", zipBytes)
			}, http.StatusBadRequest, hosted.OutcomeRefused, testModule, "1.0"},
			{"zip of another module", func() *httptest.ResponseRecorder {
				return e.upload(t, router, e.hosted, "example.com/acme/bar", "v1.0.0", zipBytes)
			}, http.StatusBadRequest, hosted.OutcomeRefused, "example.com/acme/bar", "v1.0.0"},
			{"pseudo-version", func() *httptest.ResponseRecorder {
				v := "v0.0.0-20200101000000-aaaaaaaaaaaa"
				return e.upload(t, router, e.hosted, testModule, v, buildModuleZip(t, testModule, v))
			}, http.StatusBadRequest, hosted.OutcomeRefused, testModule, "v0.0.0-20200101000000-aaaaaaaaaaaa"},
			{"missing permission", func() *httptest.ResponseRecorder {
				return serve(router, newUploadRequest(t, tokenReader, e.uploadPath(e.hosted), testModule, "v1.1.0", zipBytes))
			}, http.StatusForbidden, hosted.OutcomeRefused, "", ""},
			{"missing zip", func() *httptest.ResponseRecorder {
				return e.upload(t, router, e.hosted, testModule, "v1.1.0", nil)
			}, http.StatusBadRequest, hosted.OutcomeRefused, testModule, "v1.1.0"},
		}
		for _, tc := range cases {
			n := len(rec.all())
			requireStatus(t, tc.do(), tc.status)
			if len(rec.all()) != n+1 {
				t.Errorf("%s: %d new events, want exactly one", tc.name, len(rec.all())-n)
				continue
			}
			ev := rec.last(t)
			if ev.Kind != hosted.EventRefused || ev.Outcome != tc.outcome || ev.Name != tc.module || ev.Version != tc.version || ev.Registry.ID != e.hosted {
				t.Errorf("%s: event = %+v, want a %s refusal of %q %q", tc.name, ev, tc.outcome, tc.module, tc.version)
			}
			if !strings.Contains(ev.Detail, `operation="upload"`) || !strings.Contains(ev.Detail, "status="+strconv.Itoa(tc.status)) {
				t.Errorf("%s: detail = %q", tc.name, ev.Detail)
			}
		}

		// A lapsed license is refused and audited, and reads are unaffected.
		e.ent.licensed.Store(false)
		n := len(rec.all())
		requireStatus(t, e.upload(t, router, e.hosted, testModule, "v1.2.0", buildModuleZip(t, testModule, "v1.2.0")), http.StatusForbidden)
		if ev := rec.last(t); len(rec.all()) != n+1 || ev.Kind != hosted.EventRefused || !strings.Contains(ev.Detail, "not licensed") {
			t.Errorf("license refusal: event = %+v", ev)
		}
		requireStatus(t, get(router, moduleListPath(testModule)), http.StatusOK)

		if got := rec.count(hosted.EventPublish); got != 1 {
			t.Errorf("publish events = %d, want 1", got)
		}
	})
}

// The audit lines the default governance writes name the registry, module and
// outcome.
func TestFidelity_AuditLineThroughDefaultGovernance(t *testing.T) {
	e := newEnv(t)
	log := &auditLog{}
	e.handler.Governance = hosted.NewDefault(log, nil, nil)
	router := e.router()
	e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))
	requireStatus(t, serve(router, newUploadRequest(t, tokenReader, e.uploadPath(e.hosted), testModule, "v1.1.0", []byte("x"))), http.StatusForbidden)

	log.mu.Lock()
	defer log.mu.Unlock()
	if len(log.events) != 2 {
		t.Fatalf("audit events = %+v, want a publish and a refusal", log.events)
	}
	if got := log.events[0]; got.Action != audit.ActionHostedPublish || got.Artifact != "go/"+hostedSlug+"/"+testModule+"@v1.0.0" || got.Actor != "user-t1" {
		t.Errorf("publish audit = %+v", got)
	}
	if got := log.events[1]; got.Action != audit.ActionHostedRefused || !strings.Contains(got.Detail, "outcome=refused") || got.Actor != "user-reader" {
		t.Errorf("refusal audit = %+v", got)
	}
}

type auditLog struct {
	mu     sync.Mutex
	events []audit.Event
}

func (a *auditLog) Record(_ context.Context, ev audit.Event) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, ev)
	return nil
}
