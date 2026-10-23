package composerhosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/usage"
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

// countingUsage is a usage.Store that sums the bytes it is asked to record.
type countingUsage struct{ bytes atomic.Int64 }

func (c *countingUsage) RecordRequest(_ context.Context, _, _ string, bytes int64, _ bool) error {
	c.bytes.Add(bytes)
	return nil
}

func (c *countingUsage) TenantUsage(context.Context, string) ([]usage.Counters, error) {
	return nil, nil
}

// do sends a request with the given method and headers, authenticated the way
// Composer's http-basic does, with the publisher token.
func do(router http.Handler, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.SetBasicAuth("token", "kurra_test")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return serve(router, req)
}

// adminDo sends an admin API request with the given token and optional JSON body.
func (e *env) adminDo(router http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return serve(router, req)
}

// abandonPath is the admin route of a package's abandoned flag.
func (e *env) abandonPath(registryID, name string) string {
	return "/api/v1/tenants/" + e.tenant + "/registries/" + registryID + "/composer-packages/" + name + "/abandoned"
}

// Every p2 document carries an ETag and Last-Modified and a private,
// revalidating Cache-Control; a conditional request is a 304, HEAD is answered
// with the same validators, and every change to the package moves them.
func TestFidelity_P2ValidatorsAndConditionalGet(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		path := composerPath(hostedSlug, "p2/acme/widgets.json")

		rec := get(router, path, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		etag, lastModified := rec.Header().Get("ETag"), rec.Header().Get("Last-Modified")
		if !strings.HasPrefix(etag, `"`) || lastModified == "" || rec.Header().Get("Cache-Control") != "private, no-cache" {
			t.Fatalf("validators: ETag %q, Last-Modified %q, Cache-Control %q", etag, lastModified, rec.Header().Get("Cache-Control"))
		}
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("Content-Type = %q", rec.Header().Get("Content-Type"))
		}
		if again := get(router, path, "kurra_test"); again.Header().Get("ETag") != etag || again.Header().Get("Last-Modified") != lastModified {
			t.Fatalf("a repeated read changed the validators: %q %q", again.Header().Get("ETag"), again.Header().Get("Last-Modified"))
		}

		// Composer revalidates with If-Modified-Since; other clients with If-None-Match.
		for name, headers := range map[string]map[string]string{
			"If-None-Match":     {"If-None-Match": etag},
			"weak list":         {"If-None-Match": `"other", W/` + etag},
			"If-Modified-Since": {"If-Modified-Since": lastModified},
		} {
			cond := do(router, http.MethodGet, path, headers)
			if cond.Code != http.StatusNotModified || cond.Body.Len() != 0 || cond.Header().Get("ETag") != etag || cond.Header().Get("Cache-Control") != "private, no-cache" {
				t.Fatalf("%s: status = %d, body = %d bytes, ETag %q", name, cond.Code, cond.Body.Len(), cond.Header().Get("ETag"))
			}
		}
		requireStatus(t, do(router, http.MethodGet, path, map[string]string{"If-None-Match": `"stale"`}), http.StatusOK)

		head := do(router, http.MethodHead, path, nil)
		if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("ETag") != etag {
			t.Fatalf("HEAD: status = %d, body = %d bytes, ETag %q", head.Code, head.Body.Len(), head.Header().Get("ETag"))
		}
		requireStatus(t, do(router, http.MethodHead, path, map[string]string{"If-None-Match": etag}), http.StatusNotModified)

		// A refused publish changes nothing.
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.0", pkgZip(t, "acme/widgets")), http.StatusConflict)
		if same := get(router, path, "kurra_test"); same.Header().Get("ETag") != etag {
			t.Fatal("a refused publish changed the ETag")
		}

		// A new version moves both validators, so a stale client refetches.
		e.mustUpload(t, router, "1.1.0", pkgZip(t, "acme/widgets"))
		next := get(router, path, "kurra_test")
		requireStatus(t, next, http.StatusOK)
		if next.Header().Get("ETag") == etag || next.Header().Get("Last-Modified") == lastModified {
			t.Fatalf("a publish left the validators at %q / %q", next.Header().Get("ETag"), next.Header().Get("Last-Modified"))
		}
		requireStatus(t, do(router, http.MethodGet, path, map[string]string{"If-None-Match": etag}), http.StatusOK)
		requireStatus(t, do(router, http.MethodGet, path, map[string]string{"If-Modified-Since": lastModified}), http.StatusOK)

		// The abandoned flag moves them, a repeat does not, and clearing it moves them again.
		before := next.Header().Get("ETag")
		abandon := e.abandonPath(e.hosted, "acme/widgets")
		requireStatus(t, e.adminDo(router, http.MethodDelete, abandon, "kurra_test", ""), http.StatusOK)
		if same := get(router, path, "kurra_test"); same.Header().Get("ETag") != before {
			t.Fatal("clearing a flag that was not set changed the ETag")
		}
		requireStatus(t, e.adminDo(router, http.MethodPut, abandon, "kurra_test", ""), http.StatusOK)
		flagged := get(router, path, "kurra_test").Header().Get("ETag")
		if flagged == before {
			t.Fatal("abandoning left the ETag unchanged")
		}
		requireStatus(t, e.adminDo(router, http.MethodPut, abandon, "kurra_test", ""), http.StatusOK)
		if same := get(router, path, "kurra_test").Header().Get("ETag"); same != flagged {
			t.Fatal("repeating the flag changed the ETag")
		}
		requireStatus(t, e.adminDo(router, http.MethodDelete, abandon, "kurra_test", ""), http.StatusOK)
		if cleared := get(router, path, "kurra_test").Header().Get("ETag"); cleared == flagged || cleared == before {
			t.Fatalf("clearing the flag gave ETag %q, which was already used", cleared)
		}
	})
}

// The same package in another registry, and the same registry behind another
// base URL, never share an ETag.
func TestFidelity_ETagIsPerPackageVariantAndBase(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		e.mustUpload(t, router, "dev-main", pkgZip(t, "acme/widgets"))
		requireStatus(t, e.upload(t, router, e.second, "1.0.0", pkgZip(t, "acme/widgets")), http.StatusCreated)

		plain := get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test").Header().Get("ETag")
		dev := get(router, composerPath(hostedSlug, "p2/acme/widgets~dev.json"), "kurra_test").Header().Get("ETag")
		other := get(router, composerPath(otherSlug, "p2/acme/widgets.json"), "kurra_test").Header().Get("ETag")
		if plain == "" || plain == dev || plain == other {
			t.Fatalf("ETags are not distinct: plain %q, dev %q, other registry %q", plain, dev, other)
		}
		// The ETag of one document does not make another a 304.
		requireStatus(t, do(router, http.MethodGet, composerPath(hostedSlug, "p2/acme/widgets~dev.json"), map[string]string{"If-None-Match": plain}), http.StatusOK)

		e.handler.BaseURL = "https://elsewhere.example.com"
		moved := get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")
		if moved.Header().Get("ETag") == plain {
			t.Fatal("a document with other URLs kept its ETag")
		}
	})
}

// A package whose versions were all removed answers an empty version list and
// stays in available-packages, so Composer does not fall through to a
// repository after it; a package never uploaded is still a 404.
func TestFidelity_AllRemovedKeepsTheNameWithAnEmptyList(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		e.mustUpload(t, router, "1.1.0", pkgZip(t, "acme/widgets"))
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/other")) // another package stays whole
		path := composerPath(hostedSlug, "p2/acme/widgets.json")
		first := get(router, path, "kurra_test").Header().Get("ETag")

		e.removeVersion("acme/widgets", "1.0.0")
		rec := get(router, path, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if got := decodeP2(t, rec.Body.Bytes(), "acme/widgets"); len(got) != 1 || got[0]["version"] != "1.1.0" {
			t.Fatalf("after removing one version: %v", got)
		}

		e.removeVersion("acme/widgets", "1.1.0")
		rec = get(router, path, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		var doc map[string]map[string][]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		list, ok := doc["packages"]["acme/widgets"]
		if !ok || len(list) != 0 {
			t.Fatalf("all-removed document = %s, want an empty list under the name", rec.Body.String())
		}
		if rec.Header().Get("ETag") == first || rec.Header().Get("ETag") == "" {
			t.Fatalf("a removal left the ETag at %q", rec.Header().Get("ETag"))
		}
		// No version means no ~dev document, which is not an empty answer.
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets~dev.json"), "kurra_test"), http.StatusNotFound)
		// The name is still the registry's: listed, and not found nowhere else.
		root := get(router, composerPath(hostedSlug, "packages.json"), "kurra_test")
		if !strings.Contains(root.Body.String(), `"acme/widgets"`) {
			t.Fatalf("packages.json dropped an all-removed name: %s", root.Body.String())
		}
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/never-uploaded.json"), "kurra_test"), http.StatusNotFound)
		if got := e.upstreamHits.Load(); got != 0 {
			t.Fatalf("the all-removed package made %d upstream requests", got)
		}
	})
}

type rootDoc struct {
	Packages          map[string]any `json:"packages"`
	MetadataURL       string         `json:"metadata-url"`
	AvailablePackages []string       `json:"available-packages"`
	List              string         `json:"list"`
}

// packages.json names the metadata URL, every package the registry holds and
// the list endpoint; the list answers a filter with * wildcards. Both carry
// validators.
func TestFidelity_RootAvailablePackagesAndList(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		path := composerPath(hostedSlug, "packages.json")

		var empty rootDoc
		rec := get(router, path, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil || empty.AvailablePackages == nil || len(empty.AvailablePackages) != 0 {
			t.Fatalf("an empty registry's packages.json = %s, %v; want an empty available-packages list", rec.Body.String(), err)
		}

		e.mustUpload(t, router, "1.0.0", pkgZip(t, "zeta/last"))
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		e.mustUpload(t, router, "dev-main", pkgZip(t, "acme/gadgets"))
		requireStatus(t, e.upload(t, router, e.second, "1.0.0", pkgZip(t, "other/registry")), http.StatusCreated)

		rec = get(router, path, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		var root rootDoc
		if err := json.Unmarshal(rec.Body.Bytes(), &root); err != nil {
			t.Fatal(err)
		}
		if root.MetadataURL != publicBase+"/composer/"+hostedSlug+"/p2/%package%.json" ||
			root.List != publicBase+"/composer/"+hostedSlug+"/packages/list.json" {
			t.Fatalf("root URLs = %q, %q", root.MetadataURL, root.List)
		}
		if got := strings.Join(root.AvailablePackages, ","); got != "acme/gadgets,acme/widgets,zeta/last" {
			t.Fatalf("available-packages = %s, want this registry's names only, sorted", got)
		}
		etag := rec.Header().Get("ETag")
		if etag == "" || rec.Header().Get("Last-Modified") == "" || rec.Header().Get("Cache-Control") != "private, no-cache" {
			t.Fatalf("root validators: %v", rec.Header())
		}
		requireStatus(t, do(router, http.MethodGet, path, map[string]string{"If-None-Match": etag}), http.StatusNotModified)
		requireStatus(t, do(router, http.MethodGet, path, map[string]string{"If-Modified-Since": rec.Header().Get("Last-Modified")}), http.StatusNotModified)
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/new"))
		requireStatus(t, do(router, http.MethodGet, path, map[string]string{"If-None-Match": etag}), http.StatusOK)

		list := func(query string) []string {
			t.Helper()
			rec := get(router, composerPath(hostedSlug, "packages/list.json"+query), "kurra_test")
			requireStatus(t, rec, http.StatusOK)
			var doc struct {
				PackageNames []string `json:"packageNames"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || doc.PackageNames == nil {
				t.Fatalf("list body = %s, %v", rec.Body.String(), err)
			}
			return doc.PackageNames
		}
		if got := strings.Join(list(""), ","); got != "acme/gadgets,acme/new,acme/widgets,zeta/last" {
			t.Fatalf("list = %s", got)
		}
		if got := strings.Join(list("?filter=acme/*"), ","); got != "acme/gadgets,acme/new,acme/widgets" {
			t.Fatalf("list acme/* = %s", got)
		}
		if got := strings.Join(list("?filter=ACME/W*"), ","); got != "acme/widgets" {
			t.Fatalf("list ACME/W* = %s", got)
		}
		if got := list("?filter=nothing/*"); len(got) != 0 {
			t.Fatalf("list of no match = %v, want an empty list", got)
		}
		// A filter is a pattern, not a regular expression.
		if got := list("?filter=" + "acme/widgets|zeta/last"); len(got) != 0 {
			t.Fatalf("list with a regexp alternation = %v", got)
		}
		lrec := get(router, composerPath(hostedSlug, "packages/list.json"), "kurra_test")
		requireStatus(t, do(router, http.MethodGet, composerPath(hostedSlug, "packages/list.json"), map[string]string{"If-None-Match": lrec.Header().Get("ETag")}), http.StatusNotModified)
		// Another registry's names never appear.
		for _, name := range list("") {
			if name == "other/registry" {
				t.Fatal("the list holds another registry's package")
			}
		}
	})
}

// A version entry carries what Composer reads: the dist's reference and sha1,
// a package-level time in the format Packagist uses, the abandoned flag
// (registry's, not the manifest's), and no source.
func TestFidelity_EntryFields(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildZip(t, zipSpec{name: "acme/widgets", extra: map[string]any{
			"abandoned":   "evil/replacement",
			"description": "a widget",
		}})
		before := time.Now().UTC().Add(-2 * time.Second)
		e.mustUpload(t, router, "1.0.0", zipBytes)
		e.mustUpload(t, router, "1.1.0", pkgZip(t, "acme/widgets"))

		rec := get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")
		entries := decodeP2(t, rec.Body.Bytes(), "acme/widgets")
		if len(entries) != 2 || entries[0]["version"] != "1.1.0" || entries[1]["version"] != "1.0.0" {
			t.Fatalf("entries are not newest first: %v", entries)
		}
		for _, entry := range entries {
			if _, has := entry["abandoned"]; has {
				t.Fatalf("an abandoned flag the manifest carries reached the registry's document: %v", entry)
			}
			dist, _ := entry["dist"].(map[string]any)
			if dist["type"] != "zip" || len(dist["reference"].(string)) != 40 || len(dist["shasum"].(string)) != 40 {
				t.Fatalf("dist = %v", dist)
			}
			if _, inside := dist["time"]; inside {
				t.Fatalf("time is inside dist: %v", dist)
			}
			when, err := time.Parse("2006-01-02T15:04:05-07:00", entry["time"].(string))
			if err != nil || when.Before(before) || when.After(time.Now().Add(5*time.Second)) {
				t.Fatalf("time = %v (%v), want the moment the version became ready", entry["time"], err)
			}
		}
		if entries[1]["description"] != "a widget" {
			t.Fatalf("the manifest's own fields were dropped: %v", entries[1])
		}

		requireStatus(t, e.adminDo(router, http.MethodPut, e.abandonPath(e.hosted, "acme/widgets"), "kurra_test", `{"replacement":"acme/gadgets"}`), http.StatusOK)
		rec = get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")
		for _, entry := range decodeP2(t, rec.Body.Bytes(), "acme/widgets") {
			if entry["abandoned"] != "acme/gadgets" {
				t.Fatalf("abandoned = %v, want the replacement's name", entry["abandoned"])
			}
		}
		requireStatus(t, e.adminDo(router, http.MethodPut, e.abandonPath(e.hosted, "acme/widgets"), "kurra_test", ""), http.StatusOK)
		rec = get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")
		for _, entry := range decodeP2(t, rec.Body.Bytes(), "acme/widgets") {
			if entry["abandoned"] != true {
				t.Fatalf("abandoned = %v, want true", entry["abandoned"])
			}
		}
		requireStatus(t, e.adminDo(router, http.MethodDelete, e.abandonPath(e.hosted, "acme/widgets"), "kurra_test", ""), http.StatusOK)
		rec = get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")
		for _, entry := range decodeP2(t, rec.Body.Bytes(), "acme/widgets") {
			if _, has := entry["abandoned"]; has {
				t.Fatalf("the flag is still set after clearing it: %v", entry)
			}
		}
	})
}

// A dev version is a branch: uploading it again moves it, the earlier upload
// stays downloadable by its reference for the retention window and then is a
// 404, and the document, the reference and the lock-visible fields follow.
func TestFidelity_DevUploadSupersedesAndKeepsTheOldZip(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		first := buildZip(t, zipSpec{name: "acme/widgets", payload: "first"})
		second := buildZip(t, zipSpec{name: "acme/widgets", payload: "second"})

		rec := e.upload(t, router, e.hosted, "dev-main", first)
		requireStatus(t, rec, http.StatusCreated)
		var resp map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		firstRef := composerpackage.Reference(sha256Hex(first))
		if resp["reference"] != firstRef {
			t.Fatalf("upload response = %v, want reference %s", resp, firstRef)
		}
		oldPath := e.zipPath(t, router, "acme/widgets", "dev-main")
		devDoc := composerPath(hostedSlug, "p2/acme/widgets~dev.json")
		oldETag := get(router, devDoc, "kurra_test").Header().Get("ETag")

		requireStatus(t, e.upload(t, router, e.hosted, "dev-main", second), http.StatusCreated)
		newPath := e.zipPath(t, router, "acme/widgets", "dev-main")
		if newPath == oldPath || !strings.HasSuffix(newPath, composerpackage.Reference(sha256Hex(second))+".zip") {
			t.Fatalf("the moved branch's dist URL = %s, was %s", newPath, oldPath)
		}
		entries := decodeP2(t, get(router, devDoc, "kurra_test").Body.Bytes(), "acme/widgets")
		if len(entries) != 1 || entries[0]["dist"].(map[string]any)["reference"] != composerpackage.Reference(sha256Hex(second)) {
			t.Fatalf("the ~dev document after the move = %v, want the new upload only", entries)
		}
		if get(router, devDoc, "kurra_test").Header().Get("ETag") == oldETag {
			t.Fatal("moving a branch left the ETag unchanged")
		}

		// The new upload serves its bytes; the old reference still serves the old.
		rec = get(router, newPath, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != string(second) {
			t.Fatal("the new reference serves other bytes")
		}
		rec = get(router, oldPath, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != string(first) {
			t.Fatal("the superseded upload's zip changed")
		}

		// Inside the retention window it is served; past it, it is gone.
		e.ageSuperseded("acme/widgets", "dev-main", time.Now().Add(-29*24*time.Hour))
		requireStatus(t, get(router, oldPath, "kurra_test"), http.StatusOK)
		e.ageSuperseded("acme/widgets", "dev-main", time.Now().Add(-31*24*time.Hour))
		gone := get(router, oldPath, "kurra_test")
		requireStatus(t, gone, http.StatusNotFound)
		if !strings.Contains(gone.Body.String(), "replaced") {
			t.Fatalf("the expired upload's 404 does not say why: %q", gone.Body.String())
		}
		requireStatus(t, get(router, newPath, "kurra_test"), http.StatusOK)

		// Uploading the same bytes again keeps the reference and supersedes nothing that matters.
		requireStatus(t, e.upload(t, router, e.hosted, "dev-main", second), http.StatusCreated)
		requireStatus(t, get(router, newPath, "kurra_test"), http.StatusOK)

		// A release is still written once.
		e.mustUpload(t, router, "1.0.0", first)
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.0", second), http.StatusConflict)
		// The audit line of a move names what it replaced.
		var moved *hosted.Event
		for _, ev := range e.gov.all() {
			if ev.Kind == hosted.EventPublish && strings.Contains(ev.Detail, "supersedes="+firstRef) {
				moved = &ev
			}
		}
		if moved == nil {
			t.Fatalf("no publish event names the superseded upload %s: %+v", firstRef, e.gov.all())
		}
	})
}

// A zip answers HEAD, conditional requests and ranges; the ETag is the zip's
// sha256 and the dist's own validators let a client skip the download.
func TestFidelity_ZipHeadRangeAndValidators(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildZip(t, zipSpec{name: "acme/widgets", payload: strings.Repeat("0123456789", 200)})
		e.mustUpload(t, router, "1.0.0", zipBytes)
		path := e.zipPath(t, router, "acme/widgets", "1.0.0")
		wantETag := `"` + sha256Hex(zipBytes) + `"`

		rec := get(router, path, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		h := rec.Header()
		if h.Get("ETag") != wantETag || h.Get("Last-Modified") == "" || h.Get("Accept-Ranges") != "bytes" ||
			h.Get("Content-Type") != "application/zip" || h.Get("Content-Length") != strconv.Itoa(len(zipBytes)) ||
			h.Get("Cache-Control") != "private, no-cache" {
			t.Fatalf("zip headers = %v", h)
		}

		head := do(router, http.MethodHead, path, nil)
		if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(len(zipBytes)) || head.Header().Get("ETag") != wantETag {
			t.Fatalf("HEAD: status %d, body %d bytes, headers %v", head.Code, head.Body.Len(), head.Header())
		}
		requireStatus(t, do(router, http.MethodGet, path, map[string]string{"If-None-Match": wantETag}), http.StatusNotModified)
		requireStatus(t, do(router, http.MethodGet, path, map[string]string{"If-Modified-Since": h.Get("Last-Modified")}), http.StatusNotModified)
		requireStatus(t, do(router, http.MethodHead, path, map[string]string{"If-None-Match": wantETag}), http.StatusNotModified)

		part := do(router, http.MethodGet, path, map[string]string{"Range": "bytes=10-19"})
		if part.Code != http.StatusPartialContent || part.Body.String() != string(zipBytes[10:20]) ||
			part.Header().Get("Content-Range") != "bytes 10-19/"+strconv.Itoa(len(zipBytes)) {
			t.Fatalf("range: status %d, body %q, Content-Range %q", part.Code, part.Body.String(), part.Header().Get("Content-Range"))
		}
		suffix := do(router, http.MethodGet, path, map[string]string{"Range": "bytes=-5"})
		if suffix.Code != http.StatusPartialContent || suffix.Body.String() != string(zipBytes[len(zipBytes)-5:]) {
			t.Fatalf("suffix range: status %d, body %q", suffix.Code, suffix.Body.String())
		}
		// If-Range with the current ETag keeps the range; with another it is the whole zip.
		kept := do(router, http.MethodGet, path, map[string]string{"Range": "bytes=0-3", "If-Range": wantETag})
		if kept.Code != http.StatusPartialContent || kept.Body.String() != string(zipBytes[:4]) {
			t.Fatalf("If-Range match: status %d", kept.Code)
		}
		whole := do(router, http.MethodGet, path, map[string]string{"Range": "bytes=0-3", "If-Range": `"other"`})
		if whole.Code != http.StatusOK || whole.Body.String() != string(zipBytes) {
			t.Fatalf("If-Range mismatch: status %d, %d bytes", whole.Code, whole.Body.Len())
		}
		requireStatus(t, do(router, http.MethodGet, path, map[string]string{"Range": "bytes=999999-"}), http.StatusRequestedRangeNotSatisfiable)

		// A missing object is a 502 for HEAD too, never a 404 that would send Composer elsewhere.
		sum := sha256Hex(zipBytes)
		if err := e.blobs.Delete(context.Background(), composerpackage.BlobKey(e.hosted, sum)); err != nil {
			t.Fatal(err)
		}
		requireStatus(t, do(router, http.MethodHead, path, nil), http.StatusBadGateway)
	})
}

// Reads are metered through the governance seam with the bytes served; a HEAD
// or a 304 is not a read.
func TestFidelity_ReadsAreMetered(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := pkgZip(t, "acme/widgets")
		e.mustUpload(t, router, "1.0.0", zipBytes)
		zipPath := e.zipPath(t, router, "acme/widgets", "1.0.0")
		base := e.gov.count(hosted.EventRead)

		for _, path := range []string{
			composerPath(hostedSlug, "packages.json"), composerPath(hostedSlug, "packages/list.json"),
			composerPath(hostedSlug, "p2/acme/widgets.json"), zipPath,
		} {
			rec := get(router, path, "kurra_test")
			requireStatus(t, rec, http.StatusOK)
			ev := e.gov.last(t)
			if ev.Kind != hosted.EventRead || ev.Bytes != int64(rec.Body.Len()) || ev.Bytes == 0 {
				t.Fatalf("%s: last event %+v, want a read of %d bytes", path, ev, rec.Body.Len())
			}
		}
		if got := e.gov.count(hosted.EventRead) - base; got != 4 {
			t.Fatalf("%d read events for four reads", got)
		}

		etag := get(router, zipPath, "kurra_test").Header().Get("ETag")
		before := e.gov.count(hosted.EventRead)
		do(router, http.MethodHead, zipPath, nil)
		do(router, http.MethodGet, zipPath, map[string]string{"If-None-Match": etag})
		do(router, http.MethodHead, composerPath(hostedSlug, "p2/acme/widgets.json"), nil)
		if got := e.gov.count(hosted.EventRead); got != before {
			t.Fatalf("a HEAD or 304 was metered (%d new reads)", got-before)
		}
		// A range counts the bytes it served.
		do(router, http.MethodGet, zipPath, map[string]string{"Range": "bytes=0-9"})
		if ev := e.gov.last(t); ev.Kind != hosted.EventRead || ev.Bytes != 10 {
			t.Fatalf("range read event = %+v, want 10 bytes", ev)
		}
		// A miss is not a read.
		before = e.gov.count(hosted.EventRead)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/none.json"), "kurra_test"), http.StatusNotFound)
		if e.gov.count(hosted.EventRead) != before {
			t.Fatal("a 404 was metered")
		}
	})
}

// Without a governance seam, zip reads are metered through the usage recorder.
func TestFidelity_ReadsAreMeteredWithoutGovernance(t *testing.T) {
	e := newEnv(t)
	usageStore := &countingUsage{}
	e.handler.Governance = nil
	e.handler.Usage = usageStore
	router := e.router()
	e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
	requireStatus(t, get(router, e.zipPath(t, router, "acme/widgets", "1.0.0"), "kurra_test"), http.StatusOK)
	if usageStore.bytes.Load() == 0 {
		t.Fatal("the zip read was not metered")
	}
}

// Every write attempt is audited, refused ones too: the permission, the
// license, the content and the conflicts, each with the registry and the
// package and version it named.
func TestFidelity_UploadAuditsEveryAttempt(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := pkgZip(t, "acme/widgets")

		rec := e.upload(t, router, e.hosted, "1.0.0", zipBytes)
		requireStatus(t, rec, http.StatusCreated)
		ev := e.gov.last(t)
		ref := composerpackage.Reference(sha256Hex(zipBytes))
		if ev.Kind != hosted.EventPublish || ev.Outcome != hosted.OutcomeSuccess || ev.Name != "acme/widgets" || ev.Version != "1.0.0" ||
			ev.Registry.ID != e.hosted || ev.Actor != "user-"+actorSuffix(e) || !strings.Contains(ev.Detail, "reference="+ref) || !strings.Contains(ev.Detail, "sha256="+sha256Hex(zipBytes)) {
			t.Fatalf("publish event = %+v", ev)
		}

		refused := func(name string, req *http.Request, wantStatus int, wantOutcome, wantName, wantVersion string) {
			t.Helper()
			before := len(e.gov.all())
			rec := serve(router, req)
			if rec.Code != wantStatus {
				t.Fatalf("%s: status = %d, body %s", name, rec.Code, rec.Body.String())
			}
			evs := e.gov.all()
			if len(evs) != before+1 {
				t.Fatalf("%s: %d new events, want exactly one", name, len(evs)-before)
			}
			ev := evs[len(evs)-1]
			if ev.Kind != hosted.EventRefused || ev.Outcome != wantOutcome || ev.Name != wantName || ev.Version != wantVersion ||
				ev.Registry.ID != e.hosted || !strings.Contains(ev.Detail, `operation="upload"`) || !strings.Contains(ev.Detail, "status="+strconv.Itoa(wantStatus)) {
				t.Fatalf("%s: event = %+v", name, ev)
			}
		}

		refused("duplicate", newUploadRequest(t, "kurra_test", e.uploadPath(e.hosted), "1.0.0", zipBytes), http.StatusConflict, hosted.OutcomeConflict, "acme/widgets", "1.0.0")
		refused("no permission", newUploadRequest(t, tokenReader, e.uploadPath(e.hosted), "1.0.1", zipBytes), http.StatusForbidden, hosted.OutcomeRefused, "", "")
		refused("bad version", newUploadRequest(t, "kurra_test", e.uploadPath(e.hosted), "not a version", zipBytes), http.StatusBadRequest, hosted.OutcomeRefused, "", "not a version")
		refused("no version", newUploadRequest(t, "kurra_test", e.uploadPath(e.hosted), "", zipBytes), http.StatusBadRequest, hosted.OutcomeRefused, "", "")
		refused("no zip", newUploadRequest(t, "kurra_test", e.uploadPath(e.hosted), "1.0.2", nil), http.StatusBadRequest, hosted.OutcomeRefused, "", "1.0.2")
		refused("not a zip", newUploadRequest(t, "kurra_test", e.uploadPath(e.hosted), "1.0.3", []byte("nope")), http.StatusBadRequest, hosted.OutcomeRefused, "", "1.0.3")
		refused("bad name", newUploadRequest(t, "kurra_test", e.uploadPath(e.hosted), "1.0.4", buildZip(t, zipSpec{name: "Not A Name"})), http.StatusBadRequest, hosted.OutcomeRefused, "Not A Name", "1.0.4")
		refused("version mismatch", newUploadRequest(t, "kurra_test", e.uploadPath(e.hosted), "1.0.5", buildZip(t, zipSpec{name: "acme/widgets", extra: map[string]any{"version": "9.9.9"}})), http.StatusBadRequest, hosted.OutcomeRefused, "acme/widgets", "1.0.5")
		e.tombstone("acme/widgets", "2.0.0")
		refused("removed", newUploadRequest(t, "kurra_test", e.uploadPath(e.hosted), "2.0.0", zipBytes), http.StatusConflict, hosted.OutcomeConflict, "acme/widgets", "2.0.0")

		e.ent.licensed.Store(false)
		refused("unlicensed", newUploadRequest(t, "kurra_test", e.uploadPath(e.hosted), "3.0.0", zipBytes), http.StatusForbidden, hosted.OutcomeRefused, "", "")
		e.ent.licensed.Store(true)

		// A registry that is a mirror has nothing to audit under a hosted registry.
		before := len(e.gov.all())
		requireStatus(t, e.upload(t, router, e.mirror, "1.0.0", zipBytes), http.StatusConflict)
		if len(e.gov.all()) != before {
			t.Fatal("an upload to a mirror was reported as a hosted event")
		}
	})
}

func timeAgoDays(days int) time.Time { return time.Now().Add(-time.Duration(days) * 24 * time.Hour) }

func actorSuffix(e *env) string {
	if e.fake == nil {
		return "pg"
	}
	return "t1"
}

// The abandoned flag needs composer:publish, works without a license,
// is audited whether it changed anything or was refused, and never touches the
// versions.
func TestFidelity_AbandonEndpoint(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		path := e.abandonPath(e.hosted, "acme/widgets")

		rec := e.adminDo(router, http.MethodPut, path, "kurra_test", `{"replacement":"acme/gadgets"}`)
		requireStatus(t, rec, http.StatusOK)
		var resp map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if resp["name"] != "acme/widgets" || resp["abandoned"] != true || resp["replacement"] != "acme/gadgets" {
			t.Fatalf("response = %v", resp)
		}
		ev := e.gov.last(t)
		if ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedDeprecate || ev.Outcome != hosted.OutcomeSuccess ||
			ev.Name != "acme/widgets" || !strings.Contains(ev.Detail, `operation="abandon"`) || !strings.Contains(ev.Detail, "changed=true") ||
			!strings.Contains(ev.Detail, `replacement="acme/gadgets"`) {
			t.Fatalf("abandon event = %+v", ev)
		}

		// The same flag again changes nothing, and says so.
		requireStatus(t, e.adminDo(router, http.MethodPut, path, "kurra_test", `{"replacement":"acme/gadgets"}`), http.StatusOK)
		if ev := e.gov.last(t); !strings.Contains(ev.Detail, "changed=false") {
			t.Fatalf("repeat event = %+v", ev)
		}

		// Not gated by the license: a lapsed organization can still flag or unflag.
		e.ent.licensed.Store(false)
		requireStatus(t, e.adminDo(router, http.MethodDelete, path, "kurra_test", ""), http.StatusOK)
		if ev := e.gov.last(t); ev.Action != audit.ActionHostedDeprecate || !strings.Contains(ev.Detail, `operation="unabandon"`) {
			t.Fatalf("unabandon event = %+v", ev)
		}
		e.ent.licensed.Store(true)

		// The versions were never touched.
		requireStatus(t, get(router, e.zipPath(t, router, "acme/widgets", "1.0.0"), "kurra_test"), http.StatusOK)

		refusedStatus := func(name string, rec *httptest.ResponseRecorder, want int) {
			t.Helper()
			if rec.Code != want {
				t.Fatalf("%s: status = %d, body %s", name, rec.Code, rec.Body.String())
			}
			ev := e.gov.last(t)
			if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused || ev.Registry.ID != e.hosted {
				t.Fatalf("%s: event = %+v", name, ev)
			}
		}
		refusedStatus("no permission", e.adminDo(router, http.MethodPut, path, tokenReader, ""), http.StatusForbidden)
		if ev := e.gov.last(t); ev.Name != "acme/widgets" || !strings.Contains(ev.Detail, string(rbac.PermissionComposerPublish)) {
			t.Fatalf("permission refusal event = %+v", ev)
		}
		refusedStatus("unknown package", e.adminDo(router, http.MethodPut, e.abandonPath(e.hosted, "acme/nope"), "kurra_test", ""), http.StatusNotFound)
		refusedStatus("malformed name", e.adminDo(router, http.MethodPut, e.abandonPath(e.hosted, "Acme/Widgets"), "kurra_test", ""), http.StatusNotFound)
		refusedStatus("bad replacement", e.adminDo(router, http.MethodPut, path, "kurra_test", `{"replacement":"Not A Name"}`), http.StatusBadRequest)
		refusedStatus("bad body", e.adminDo(router, http.MethodPut, path, "kurra_test", `{"replacement":`), http.StatusBadRequest)

		// A mirror, an unknown registry and another tenant are refused without a hosted event.
		before := len(e.gov.all())
		requireStatus(t, e.adminDo(router, http.MethodPut, e.abandonPath(e.mirror, "acme/widgets"), "kurra_test", ""), http.StatusConflict)
		requireStatus(t, e.adminDo(router, http.MethodPut, e.abandonPath("00000000-0000-4000-8000-0000000000ff", "acme/widgets"), "kurra_test", ""), http.StatusNotFound)
		if rec := e.adminDo(router, http.MethodPut, path, tokenOther, ""); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
			t.Fatalf("another tenant: status = %d", rec.Code)
		}
		if len(e.gov.all()) != before {
			t.Fatal("a request that named no hosted registry was reported as a hosted event")
		}
		// The same package in another registry of the tenant is not flagged.
		requireStatus(t, e.upload(t, router, e.second, "1.0.0", pkgZip(t, "acme/widgets")), http.StatusCreated)
		requireStatus(t, e.adminDo(router, http.MethodPut, path, "kurra_test", ""), http.StatusOK)
		other := get(router, composerPath(otherSlug, "p2/acme/widgets.json"), "kurra_test")
		for _, entry := range decodeP2(t, other.Body.Bytes(), "acme/widgets") {
			if _, has := entry["abandoned"]; has {
				t.Fatal("a flag leaked into another registry")
			}
		}
	})
}

// An abandon body past the JSON limit is refused with 413, audited as a
// refusal, and flags nothing.
func TestAbandon_OversizedBodyIsRefused(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		path := e.abandonPath(e.hosted, "acme/widgets")

		rec := e.adminDo(router, http.MethodPut, path, "kurra_test", `{"replacement":"`+strings.Repeat("a", api.DefaultJSONBodyLimit)+`"}`)
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		var got api.ErrorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Error.Code != api.CodeBadRequest {
			t.Fatalf("error = %+v (%v), want code %q", got.Error, err, api.CodeBadRequest)
		}
		ev := e.gov.last(t)
		if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused {
			t.Fatalf("event = %+v, want a refusal", ev)
		}
		p2 := get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")
		for _, entry := range decodeP2(t, p2.Body.Bytes(), "acme/widgets") {
			if _, has := entry["abandoned"]; has {
				t.Fatal("a refused body flagged the package")
			}
		}
	})
}

// The repository protocol is read-only: a write method is a 405 that points at
// the upload endpoint and changes nothing, audited on a hosted registry. A
// mirror answers 405 too, and HEAD is served on hosted routes only.
func TestFidelity_UnsupportedMethods(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		zipPath := e.zipPath(t, router, "acme/widgets", "1.0.0")
		before := get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")

		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			for _, path := range []string{composerPath(hostedSlug, "p2/acme/widgets.json"), zipPath, composerPath(hostedSlug, "packages.json"), composerPath(hostedSlug, "api/security-advisories/")} {
				n := len(e.gov.all())
				rec := do(router, method, path, nil)
				if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" || !strings.Contains(rec.Body.String(), "composer-packages") {
					t.Fatalf("%s %s: status = %d, Allow %q, body %q", method, path, rec.Code, rec.Header().Get("Allow"), rec.Body.String())
				}
				evs := e.gov.all()
				if len(evs) != n+1 {
					t.Fatalf("%s %s: %d new events, want one", method, path, len(evs)-n)
				}
				ev := evs[len(evs)-1]
				if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeUnsupported || ev.Registry.ID != e.hosted ||
					!strings.Contains(ev.Detail, strconv.Quote("composer "+method)) {
					t.Fatalf("%s %s: event = %+v", method, path, ev)
				}
			}
		}
		// Nothing changed.
		after := get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")
		if after.Body.String() != before.Body.String() || after.Header().Get("ETag") != before.Header().Get("ETag") {
			t.Fatal("a refused write changed the package")
		}
		requireStatus(t, get(router, zipPath, "kurra_test"), http.StatusOK)

		// A mirror: writes and HEAD are refused with Allow: GET.
		for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead} {
			rec := do(router, method, composerPath(mirrorSlug, "p2/mirrored/pkg.json"), nil)
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
				t.Fatalf("mirror %s: status = %d, Allow %q", method, rec.Code, rec.Header().Get("Allow"))
			}
		}
		for _, ev := range e.gov.all() {
			if ev.Registry.ID == e.mirror {
				t.Fatalf("a mirror request was reported as a hosted event: %+v", ev)
			}
		}
	})
}

// A 401 carries the Basic challenge, and a token is accepted as Composer sends
// it: the http-basic password (any username) or a bearer token. A wrong token
// of either kind is a 401, never a different registry's answer.
func TestFidelity_ChallengeAndCredentialStyles(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		path := composerPath(hostedSlug, "p2/acme/widgets.json")

		for name, setup := range map[string]func(*http.Request){
			"none":         func(*http.Request) {},
			"wrong basic":  func(r *http.Request) { r.SetBasicAuth("token", "nope") },
			"wrong bearer": func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") },
			"other scheme": func(r *http.Request) { r.Header.Set("Authorization", "Token kurra_test") },
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			setup(req)
			rec := serve(router, req)
			if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != `Basic realm="kurra"` {
				t.Fatalf("%s: status = %d, WWW-Authenticate %q", name, rec.Code, rec.Header().Get("WWW-Authenticate"))
			}
		}
		// The challenge covers the mirror and the dist routes of the registry as well.
		for _, p := range []string{composerPath(mirrorSlug, "packages.json"), composerPath(hostedSlug, "packages.json"), composerPath(hostedSlug, "packages/list.json")} {
			rec := serve(router, httptest.NewRequest(http.MethodGet, p, nil))
			if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
				t.Fatalf("%s: status = %d, challenge %q", p, rec.Code, rec.Header().Get("WWW-Authenticate"))
			}
		}

		for name, setup := range map[string]func(*http.Request){
			"basic, any username": func(r *http.Request) { r.SetBasicAuth("anything", "kurra_test") },
			"basic, empty user":   func(r *http.Request) { r.SetBasicAuth("", "kurra_test") },
			"bearer":              func(r *http.Request) { r.Header.Set("Authorization", "Bearer kurra_test") },
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			setup(req)
			if rec := serve(router, req); rec.Code != http.StatusOK {
				t.Fatalf("%s: status = %d, body %s", name, rec.Code, rec.Body.String())
			}
		}
	})
}

// A mirror's rewritten documents carry an ETag derived from their bytes, so a
// conditional request is a 304 when nothing changed.
func TestFidelity_MirrorDocumentsAreConditional(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, path := range []string{composerPath(mirrorSlug, "packages.json"), composerPath(mirrorSlug, "p2/mirrored/pkg.json")} {
			rec := get(router, path, "kurra_test")
			requireStatus(t, rec, http.StatusOK)
			etag := rec.Header().Get("ETag")
			if etag == "" {
				t.Fatalf("%s: no ETag", path)
			}
			if again := get(router, path, "kurra_test"); again.Header().Get("ETag") != etag {
				t.Fatalf("%s: ETag changed between identical reads", path)
			}
			cond := do(router, http.MethodGet, path, map[string]string{"If-None-Match": etag})
			if cond.Code != http.StatusNotModified || cond.Body.Len() != 0 {
				t.Fatalf("%s: conditional read: status = %d", path, cond.Code)
			}
			requireStatus(t, do(router, http.MethodGet, path, map[string]string{"If-None-Match": `"other"`}), http.StatusOK)
		}
	})
}
