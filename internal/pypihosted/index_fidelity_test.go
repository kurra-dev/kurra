package pypihosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/hosted"
)

const (
	jsonType = "application/vnd.pypi.simple.v1+json"
	htmlType = "text/html"
)

// send is an authenticated request with extra headers.
func send(router http.Handler, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.SetBasicAuth("__token__", "kurra_test")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// adminPost posts an optional JSON body to an admin route as the publisher
// token.
func adminPost(router http.Handler, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func releasePath(registryID, name, version, action string) string {
	return "/api/v1/tenants/t1/registries/" + registryID + "/pypi-packages/" + name + "/" + version + "/" + action
}

// yank and unyank call the admin routes for the hosted registry and require 200.
func yank(t *testing.T, e *env, name, version, reason string) {
	t.Helper()
	body := ""
	if reason != "" {
		body = `{"reason":` + quote(reason) + `}`
	}
	if rec := adminPost(e.router(), releasePath(hostedID, name, version, "yank"), tokenAdmin, body); rec.Code != http.StatusOK {
		t.Fatalf("yank %s %s: status = %d, body = %s", name, version, rec.Code, rec.Body.String())
	}
}

func unyank(t *testing.T, e *env, name, version string) {
	t.Helper()
	if rec := adminPost(e.router(), releasePath(hostedID, name, version, "unyank"), tokenAdmin, ""); rec.Code != http.StatusOK {
		t.Fatalf("unyank %s %s: status = %d, body = %s", name, version, rec.Code, rec.Body.String())
	}
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// fakeGovernance records the events the handler reports.
type fakeGovernance struct {
	mu     sync.Mutex
	events []hosted.Event
}

func (f *fakeGovernance) Decide(context.Context, hosted.Request) (hosted.Decision, error) {
	return hosted.Decision{Allowed: true}, nil
}

func (f *fakeGovernance) Report(_ context.Context, ev hosted.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, ev)
	return nil
}

func (f *fakeGovernance) kinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, ev := range f.events {
		k := string(ev.Kind)
		if ev.Action != "" {
			k += ":" + ev.Action
		}
		out = append(out, k)
	}
	return out
}

// metaIs reports whether meta holds want under key, compared as JSON.
func metaIs(meta map[string]any, key string, want any) bool {
	got, ok := meta[key]
	if !ok {
		return false
	}
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	return string(g) == string(w)
}

func (f *fakeGovernance) last() hosted.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.events[len(f.events)-1]
}

var uploadTimePattern = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{6}Z$`)

// decodeIndex decodes a JSON index and replaces every upload-time, after
// checking its format, so a golden document can be compared whole.
func decodeIndex(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("index is not JSON: %v\n%s", err, body)
	}
	files, _ := doc["files"].([]any)
	for _, f := range files {
		obj := f.(map[string]any)
		ts, _ := obj["upload-time"].(string)
		if !uploadTimePattern.MatchString(ts) {
			t.Fatalf("upload-time = %q, want six fractional digits and Z", ts)
		}
		obj["upload-time"] = "<time>"
	}
	return doc
}

// The JSON index of a project with an sdist, a wheel with core metadata and a
// yanked release, as a whole.
func TestSimpleIndex_JSONGolden(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	sdist := []byte("sdist-bytes")
	wheel := buildWheel(t, "demo_pkg", "1.0", ">=3.8")
	mustUpload(t, router, uploadSpec{name: "demo-pkg", version: "1.0", content: sdist, edit: set("requires_python", ">=3.8,<4")})
	mustUpload(t, router, uploadSpec{name: "demo-pkg", version: "1.0", filetype: "bdist_wheel", content: wheel})
	mustUpload(t, router, uploadSpec{name: "demo-pkg", version: "2.0", content: []byte("v2")})

	sdistSHA, _, _ := digests(sdist)
	wheelSHA, _, _ := digests(wheel)
	v2SHA, _, _ := digests([]byte("v2"))
	rec := get(router, "/pypi/main/simple/demo-pkg/", "kurra_test")
	if got := rec.Header().Get("Content-Type"); got != jsonType {
		t.Fatalf("Content-Type = %q, want %q", got, jsonType)
	}
	metaSHA := decodeIndex(t, rec.Body.Bytes())["files"].([]any)[1].(map[string]any)["core-metadata"].(map[string]any)["sha256"]

	base := publicBase + "/pypi/main/files/demo-pkg/"
	want := map[string]any{
		"meta":     map[string]any{"api-version": "1.3"},
		"name":     "demo-pkg",
		"versions": []any{"1.0", "2.0"},
		"files": []any{
			map[string]any{
				"filename": "demo-pkg-1.0.tar.gz", "url": base + "demo-pkg-1.0.tar.gz",
				"hashes": map[string]any{"sha256": sdistSHA}, "size": float64(len(sdist)),
				"upload-time": "<time>", "requires-python": ">=3.8,<4",
			},
			map[string]any{
				"filename": "demo_pkg-1.0-py3-none-any.whl", "url": base + "demo_pkg-1.0-py3-none-any.whl",
				"hashes": map[string]any{"sha256": wheelSHA}, "size": float64(len(wheel)),
				"upload-time": "<time>", "requires-python": ">=3.8",
				"core-metadata":      map[string]any{"sha256": metaSHA},
				"dist-info-metadata": map[string]any{"sha256": metaSHA},
			},
			map[string]any{
				"filename": "demo-pkg-2.0.tar.gz", "url": base + "demo-pkg-2.0.tar.gz",
				"hashes": map[string]any{"sha256": v2SHA}, "size": float64(2),
				"upload-time": "<time>",
			},
		},
	}
	got := decodeIndex(t, rec.Body.Bytes())
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", " ")
		wantJSON, _ := json.MarshalIndent(want, "", " ")
		t.Fatalf("index mismatch\n got: %s\nwant: %s", gotJSON, wantJSON)
	}

	// Yank with a reason and without: the reason, or true.
	yank(t, e, "demo-pkg", "1.0", `bad "build" <broken>`)
	yank(t, e, "demo-pkg", "2.0", "")
	got = decodeIndex(t, get(router, "/pypi/main/simple/demo-pkg/", "kurra_test").Body.Bytes())
	files := got["files"].([]any)
	for i, wantYank := range []any{`bad "build" <broken>`, `bad "build" <broken>`, true} {
		if y := files[i].(map[string]any)["yanked"]; y != wantYank {
			t.Fatalf("file %d yanked = %#v, want %#v", i, y, wantYank)
		}
	}
	if !reflect.DeepEqual(got["versions"], []any{"1.0", "2.0"}) {
		t.Fatalf("versions = %v: a yanked release stays listed", got["versions"])
	}
}

// The HTML representation carries the same facts as attributes.
func TestSimpleIndex_HTMLGolden(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	wheel := buildWheel(t, "demo_pkg", "1.0", ">=3.8")
	mustUpload(t, router, uploadSpec{name: "demo-pkg", version: "1.0", filetype: "bdist_wheel", content: wheel})
	mustUpload(t, router, uploadSpec{name: "demo-pkg", version: "2.0", content: []byte("v2")})
	mustUpload(t, router, uploadSpec{name: "demo-pkg", version: "3.0", content: []byte("v3")})
	yank(t, e, "demo-pkg", "1.0", `a & b "c"`)
	yank(t, e, "demo-pkg", "2.0", "")

	body := send(router, http.MethodGet, "/pypi/main/simple/demo-pkg/", map[string]string{"Accept": htmlType}).Body.String()
	wheelSHA, _, _ := digests(wheel)
	metaSHA := ""
	if m := regexp.MustCompile(`data-core-metadata="sha256=([0-9a-f]+)"`).FindStringSubmatch(body); m != nil {
		metaSHA = m[1]
	} else {
		t.Fatalf("no data-core-metadata in:\n%s", body)
	}
	v2SHA, _, _ := digests([]byte("v2"))
	v3SHA, _, _ := digests([]byte("v3"))
	base := publicBase + "/pypi/main/files/demo-pkg/"
	for _, want := range []string{
		`<a href="` + base + `demo_pkg-1.0-py3-none-any.whl#sha256=` + wheelSHA + `" data-requires-python="&gt;=3.8" data-core-metadata="sha256=` + metaSHA + `" data-dist-info-metadata="sha256=` + metaSHA + `" data-yanked="a &amp; b &#34;c&#34;">demo_pkg-1.0-py3-none-any.whl</a><br/>`,
		`<a href="` + base + `demo-pkg-2.0.tar.gz#sha256=` + v2SHA + `" data-yanked="">demo-pkg-2.0.tar.gz</a><br/>`,
		`<a href="` + base + `demo-pkg-3.0.tar.gz#sha256=` + v3SHA + `">demo-pkg-3.0.tar.gz</a><br/>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("HTML index missing\n%s\nin:\n%s", want, body)
		}
	}
}

// A package whose every release was removed still answers 200 with no files,
// in both representations, so a client does not read the name as free; a name
// never published is a 404.
func TestSimpleIndex_AllRemovedIsEmpty200(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})
	removeRelease(t, e, "my-package", "1.0.0")

	rec := get(router, "/pypi/main/simple/my-package/", "kurra_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"files":[]`) || !strings.Contains(body, `"versions":[]`) || !strings.Contains(body, `"name":"my-package"`) {
		t.Fatalf("body = %s, want empty files and versions arrays (not null)", body)
	}
	html := send(router, http.MethodGet, "/pypi/main/simple/my-package/", map[string]string{"Accept": htmlType})
	if html.Code != http.StatusOK || strings.Contains(html.Body.String(), "<a ") {
		t.Fatalf("HTML: status = %d, body = %s, want 200 with no links", html.Code, html.Body.String())
	}
	if rec := get(router, "/pypi/main/simple/never-published/", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("unpublished name: status = %d, want 404", rec.Code)
	}
}

// The ETag is strong, differs by representation, changes on every write
// (upload, yank, unyank, removal) and answers If-None-Match with a 304.
func TestSimpleIndex_ETagAcrossWrites(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})
	const path = "/pypi/main/simple/my-package/"

	etagOf := func(accept string) string {
		t.Helper()
		rec := send(router, http.MethodGet, path, map[string]string{"Accept": accept})
		if rec.Code != http.StatusOK {
			t.Fatalf("GET: status = %d", rec.Code)
		}
		etag := rec.Header().Get("ETag")
		if etag == "" || strings.HasPrefix(etag, "W/") || !strings.HasPrefix(etag, `"`) {
			t.Fatalf("ETag = %q, want a strong entity tag", etag)
		}
		if rec.Header().Get("Vary") != "Accept" || rec.Header().Get("Cache-Control") != "private, no-cache" {
			t.Fatalf("Vary = %q, Cache-Control = %q", rec.Header().Get("Vary"), rec.Header().Get("Cache-Control"))
		}
		return etag
	}
	jsonTag, htmlTag := etagOf(jsonType), etagOf(htmlType)
	if jsonTag == htmlTag {
		t.Fatalf("both representations share ETag %s", jsonTag)
	}
	if etagOf(jsonType) != jsonTag {
		t.Fatal("ETag changed without a write")
	}

	rec := send(router, http.MethodGet, path, map[string]string{"Accept": jsonType, "If-None-Match": jsonTag})
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 || rec.Header().Get("ETag") != jsonTag {
		t.Fatalf("If-None-Match: status = %d, body = %q, ETag = %q, want 304 with no body", rec.Code, rec.Body.String(), rec.Header().Get("ETag"))
	}
	// The other representation's tag does not validate this one.
	if rec := send(router, http.MethodGet, path, map[string]string{"Accept": jsonType, "If-None-Match": htmlTag}); rec.Code != http.StatusOK {
		t.Fatalf("If-None-Match of the other representation: status = %d, want 200", rec.Code)
	}
	if rec := send(router, http.MethodHead, path, map[string]string{"Accept": jsonType, "If-None-Match": jsonTag}); rec.Code != http.StatusNotModified {
		t.Fatalf("HEAD If-None-Match: status = %d, want 304", rec.Code)
	}

	seen := map[string]string{jsonTag: "first upload"}
	step := func(name string, write func()) {
		t.Helper()
		write()
		tag := etagOf(jsonType)
		if prev, dup := seen[tag]; dup {
			t.Fatalf("after %s the ETag %s is the one from %s", name, tag, prev)
		}
		seen[tag] = name
		if rec := send(router, http.MethodGet, path, map[string]string{"Accept": jsonType, "If-None-Match": jsonTag}); rec.Code != http.StatusOK {
			t.Fatalf("after %s the old ETag still validates (status %d)", name, rec.Code)
		}
		jsonTag = tag
	}
	step("a second upload", func() { mustUpload(t, router, uploadSpec{version: "1.1.0"}) })
	step("a yank", func() { yank(t, e, "my-package", "1.1.0", "oops") })
	step("a yank reason change", func() { yank(t, e, "my-package", "1.1.0", "different") })
	step("an unyank", func() { unyank(t, e, "my-package", "1.1.0") })
	step("a removal", func() { removeRelease(t, e, "my-package", "1.1.0") })
	step("removing the last release", func() { removeRelease(t, e, "my-package", "1.0.0") })
}

// A write that changes nothing does not change the ETag.
func TestSimpleIndex_NoOpWritesKeepETag(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})
	tag := get(router, "/pypi/main/simple/my-package/", "kurra_test").Header().Get("ETag")

	mustUpload(t, router, uploadSpec{}) // identical re-upload
	unyank(t, e, "my-package", "1.0.0") // not yanked
	if got := get(router, "/pypi/main/simple/my-package/", "kurra_test").Header().Get("ETag"); got != tag {
		t.Fatalf("ETag = %s after no-op writes, want %s", got, tag)
	}
}

// The root page lists the registry's projects, keeps those with every release
// removed, and is conditional like a project page.
func TestSimpleRoot_ListsProjects(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{name: "zeta"})
	mustUpload(t, router, uploadSpec{name: "Alpha_Pkg"})
	removeRelease(t, e, "zeta", "1.0.0")
	other := e.addHosted("t1", "other")
	mustUpload(t, router, uploadSpec{name: "elsewhere", slug: other.Slug})

	rec := get(router, "/pypi/main/simple/", "kurra_test")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != jsonType {
		t.Fatalf("status = %d, Content-Type = %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	want := map[string]any{
		"meta":     map[string]any{"api-version": "1.3"},
		"projects": []any{map[string]any{"name": "alpha-pkg"}, map[string]any{"name": "zeta"}},
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("root = %s (%v), want %v", rec.Body.String(), err, want)
	}

	html := send(router, http.MethodGet, "/pypi/main/simple/", map[string]string{"Accept": htmlType}).Body.String()
	for _, want := range []string{`<a href="alpha-pkg/">alpha-pkg</a>`, `<a href="zeta/">zeta</a>`} {
		if !strings.Contains(html, want) {
			t.Fatalf("HTML root missing %s:\n%s", want, html)
		}
	}
	if strings.Contains(html, "elsewhere") {
		t.Fatalf("root lists another registry's project:\n%s", html)
	}

	tag := rec.Header().Get("ETag")
	if rec := send(router, http.MethodGet, "/pypi/main/simple/", map[string]string{"If-None-Match": tag}); rec.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match: status = %d, want 304", rec.Code)
	}
	mustUpload(t, router, uploadSpec{name: "beta"})
	if rec := send(router, http.MethodGet, "/pypi/main/simple/", map[string]string{"If-None-Match": tag}); rec.Code != http.StatusOK {
		t.Fatalf("after an upload: status = %d, want 200", rec.Code)
	}
	if rec := send(router, http.MethodGet, "/pypi/main/simple/", map[string]string{"Accept": "image/png"}); rec.Code != http.StatusNotAcceptable {
		t.Fatalf("unacceptable: status = %d, want 406", rec.Code)
	}
	if rec := get(router, "/pypi/pypi/simple/", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("mirror root: status = %d, want 404", rec.Code)
	}
	if rec := get(router, "/pypi/main/simple/", tokenOther); rec.Code != http.StatusNotFound {
		t.Fatalf("another tenant: status = %d, want 404", rec.Code)
	}
}
