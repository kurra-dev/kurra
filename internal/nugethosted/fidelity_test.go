package nugethosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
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

// metaHas reports whether meta's value under key, as text, contains sub.
func metaHas(meta map[string]any, key, sub string) bool {
	got, ok := meta[key]
	return ok && strings.Contains(fmt.Sprint(got), sub)
}

// only returns the single event recorded since the last reset, failing when
// there are none or several.
func (r *recordingGovernance) only(t *testing.T) hosted.Event {
	t.Helper()
	evs := r.all()
	if len(evs) != 1 {
		t.Fatalf("recorded %d events, want exactly one: %+v", len(evs), evs)
	}
	return evs[0]
}

// reads returns the recorded read events.
func (r *recordingGovernance) reads() []hosted.Event {
	var out []hosted.Event
	for _, ev := range r.all() {
		if ev.Kind == hosted.EventRead {
			out = append(out, ev)
		}
	}
	return out
}

// conditional sends a GET with extra headers as the publisher token.
func conditional(router http.Handler, method, path string, header map[string]string) *httptest.ResponseRecorder {
	h := http.Header{}
	for k, v := range header {
		h.Set(k, v)
	}
	return request(router, method, path, "kurra_test", nil, h)
}

// validators returns the ETag and Last-Modified of a successful response.
func validators(t *testing.T, rec *httptest.ResponseRecorder) (etag, lastModified string) {
	t.Helper()
	requireStatus(t, rec, http.StatusOK)
	etag, lastModified = rec.Header().Get("ETag"), rec.Header().Get("Last-Modified")
	if !strings.HasPrefix(etag, `"`) || strings.HasPrefix(etag, "W/") {
		t.Fatalf("ETag = %q, want a strong quoted tag", etag)
	}
	return etag, lastModified
}

// requireNotModified requires a 304 with no body that repeats the ETag.
func requireNotModified(t *testing.T, rec *httptest.ResponseRecorder, etag string) {
	t.Helper()
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 || rec.Header().Get("ETag") != etag {
		t.Fatalf("conditional request: status %d, body %d bytes, ETag %q; want 304, empty, %q", rec.Code, rec.Body.Len(), rec.Header().Get("ETag"), etag)
	}
}

// adminDo sends an admin API request with the given token and JSON body.
func (e *env) adminDo(router http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// deprecationPath is the admin route of a version's deprecation.
func (e *env) deprecationPath(registryID, id, version string) string {
	return "/api/v1/tenants/" + e.tenant + "/registries/" + registryID + "/nuget-packages/" + id + "/versions/" + version + "/deprecation"
}

func unlist(t *testing.T, router http.Handler, id, version string) {
	t.Helper()
	requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/"+id+"/"+version, tokenAdmin, nil, nil), http.StatusNoContent)
}

// The version list carries a strong ETag, Last-Modified and a revalidating
// Cache-Control; a conditional request is a 304 and HEAD has the same
// validators; every change to the package moves them and a call that changes
// nothing does not.
func TestValidators_VersionList(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		path := hostedURL + "/v3-flatcontainer/acme.widgets/index.json"

		rec := get(router, path)
		etag, lastModified := validators(t, rec)
		if lastModified == "" || rec.Header().Get("Cache-Control") != "private, no-cache" {
			t.Fatalf("Last-Modified %q, Cache-Control %q", lastModified, rec.Header().Get("Cache-Control"))
		}
		if again := get(router, path); again.Header().Get("ETag") != etag || again.Header().Get("Last-Modified") != lastModified {
			t.Fatal("a repeated read changed the validators")
		}
		for name, h := range map[string]map[string]string{
			"If-None-Match":     {"If-None-Match": etag},
			"weak list":         {"If-None-Match": `"other", W/` + etag},
			"If-Modified-Since": {"If-Modified-Since": lastModified},
		} {
			cond := conditional(router, http.MethodGet, path, h)
			if cond.Code != http.StatusNotModified || cond.Body.Len() != 0 || cond.Header().Get("ETag") != etag {
				t.Errorf("%s: status %d, body %d bytes, ETag %q; want 304, empty, %q", name, cond.Code, cond.Body.Len(), cond.Header().Get("ETag"), etag)
			}
		}
		if cond := conditional(router, http.MethodGet, path, map[string]string{"If-None-Match": `"stale"`}); cond.Code != http.StatusOK {
			t.Errorf("a stale tag: status = %d, want 200", cond.Code)
		}
		head := conditional(router, http.MethodHead, path, nil)
		if headTag, _ := validators(t, head); headTag != etag || head.Body.Len() != 0 {
			t.Errorf("HEAD: ETag %q (want %q), %d body bytes", headTag, etag, head.Body.Len())
		}

		// A push, an unlist and a relist each move the tag; repeats do not.
		tags := []string{etag}
		step := func(name string, do func()) {
			t.Helper()
			do()
			tag, _ := validators(t, get(router, path))
			if tag == tags[len(tags)-1] {
				t.Fatalf("%s did not change the ETag", name)
			}
			if old := conditional(router, http.MethodGet, path, map[string]string{"If-None-Match": tags[len(tags)-1]}); old.Code != http.StatusOK {
				t.Fatalf("%s: the old tag still matches (status %d)", name, old.Code)
			}
			tags = append(tags, tag)
		}
		step("a push", func() { mustPush(t, router, simple(t, "Acme.Widgets", "2.0.0")) })
		step("an unlist", func() { unlist(t, router, "acme.widgets", "2.0.0") })
		same := func(name string, do func()) {
			t.Helper()
			do()
			if tag, _ := validators(t, get(router, path)); tag != tags[len(tags)-1] {
				t.Fatalf("%s moved the ETag", name)
			}
		}
		same("a repeated unlist", func() { unlist(t, router, "acme.widgets", "2.0.0") })
		same("a refused duplicate push", func() {
			requireStatus(t, push(router, hostedURL, simple(t, "Acme.Widgets", "2.0.0"), t), http.StatusConflict)
		})
		step("a relist", func() {
			requireStatus(t, request(router, http.MethodPost, hostedURL+"/v3/push/acme.widgets/2.0.0", tokenAdmin, nil, nil), http.StatusOK)
		})
		same("a repeated relist", func() {
			requireStatus(t, request(router, http.MethodPost, hostedURL+"/v3/push/acme.widgets/2.0.0", tokenAdmin, nil, nil), http.StatusOK)
		})

		// An unknown package is a 404 with no validators, and the same id in
		// another registry is a different package.
		rec = get(router, hostedURL+"/v3-flatcontainer/acme.nope/index.json")
		requireStatus(t, rec, http.StatusNotFound)
		if rec.Header().Get("ETag") != "" || rec.Header().Get("Last-Modified") != "" {
			t.Errorf("a 404 carries validators: %v", rec.Header())
		}
		mustPushTo(t, router, "/nuget/"+otherSlug, simple(t, "Acme.Widgets", "1.0.0"))
		if other, _ := validators(t, get(router, "/nuget/"+otherSlug+"/v3-flatcontainer/acme.widgets/index.json")); other == tags[len(tags)-1] {
			t.Error("two registries' packages share an ETag")
		}
	})
}

func mustPushTo(t *testing.T, router http.Handler, prefix string, nupkg []byte) {
	t.Helper()
	if rec := push(router, prefix, nupkg, t); rec.Code != http.StatusCreated {
		t.Fatalf("push to %s: status = %d, body = %s", prefix, rec.Code, rec.Body.String())
	}
}

// The service index revalidates with a 304, and its tag differs between
// registries, whose URLs differ.
func TestValidators_ServiceIndex(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		rec := get(router, hostedURL+"/v3/index.json")
		etag, _ := validators(t, rec)
		if rec.Header().Get("Cache-Control") != "private, no-cache" {
			t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
		requireNotModified(t, conditional(router, http.MethodGet, hostedURL+"/v3/index.json", map[string]string{"If-None-Match": etag}), etag)
		if other, _ := validators(t, get(router, "/nuget/"+otherSlug+"/v3/index.json")); other == etag {
			t.Error("two registries' service indexes share an ETag")
		}
		head := conditional(router, http.MethodHead, hostedURL+"/v3/index.json", nil)
		if tag, _ := validators(t, head); tag != etag || head.Body.Len() != 0 {
			t.Errorf("HEAD: ETag %q, %d body bytes", tag, head.Body.Len())
		}
	})
}

// Registration documents carry validators that follow the package: the hives,
// the index, a page and a leaf all revalidate, differ from each other, and move
// with a push, an unlist and a deprecation.
func TestValidators_Registration(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		docs := map[string]string{
			"index":          hostedURL + "/v3/registration/acme.widgets/index.json",
			"semver2 index":  hostedURL + "/v3/registration-semver2/acme.widgets/index.json",
			"page":           hostedURL + "/v3/registration/acme.widgets/page/1.0.0/1.0.0.json",
			"leaf":           hostedURL + "/v3/registration/acme.widgets/1.0.0.json",
			"semver2 leaf":   hostedURL + "/v3/registration-semver2/acme.widgets/1.0.0.json",
			"other registry": "",
		}
		delete(docs, "other registry")
		tags := map[string]string{}
		seen := map[string]string{}
		for name, path := range docs {
			rec := get(router, path)
			etag, _ := validators(t, rec)
			if rec.Header().Get("Cache-Control") != "private, no-cache" || rec.Header().Get("Last-Modified") == "" {
				t.Errorf("%s: Cache-Control %q, Last-Modified %q", name, rec.Header().Get("Cache-Control"), rec.Header().Get("Last-Modified"))
			}
			if prev, dup := seen[etag]; dup {
				t.Errorf("%s and %s share the ETag %s", name, prev, etag)
			}
			seen[etag], tags[name] = name, etag
			requireNotModified(t, conditional(router, http.MethodGet, path, map[string]string{"If-None-Match": etag}), etag)
			head := conditional(router, http.MethodHead, path, nil)
			if tag, _ := validators(t, head); tag != etag || head.Body.Len() != 0 {
				t.Errorf("%s HEAD: ETag %q, %d body bytes", name, tag, head.Body.Len())
			}
		}

		// Every change to the package moves every document's tag.
		changes := []struct {
			name string
			do   func()
		}{
			{"a push", func() { mustPush(t, router, simple(t, "Acme.Widgets", "1.1.0")) }},
			{"an unlist", func() { unlist(t, router, "acme.widgets", "1.0.0") }},
			{"a deprecation", func() {
				requireStatus(t, e.adminDo(router, http.MethodPut, e.deprecationPath(e.hosted, "acme.widgets", "1.1.0"), "kurra_test", `{"reasons":["Legacy"],"message":"old"}`), http.StatusOK)
			}},
		}
		for _, ch := range changes {
			ch.do()
			for name, path := range docs {
				if name == "page" {
					continue // the page's bounds are not the new version's
				}
				rec := get(router, path)
				if rec.Code == http.StatusNotFound {
					continue
				}
				if tag, _ := validators(t, rec); tag == tags[name] {
					t.Errorf("%s: %s did not move the ETag", ch.name, name)
				} else {
					tags[name] = tag
				}
			}
		}
	})
}

// A deprecated version carries registration's deprecation object: reasons, the
// message and the alternate package. The version stays listed and downloadable,
// the flag is reversible, and the registration of other versions is unchanged.
func TestDeprecation_Registration(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		mustPush(t, router, simple(t, "Acme.Widgets", "2.0.0"))
		path := e.deprecationPath(e.hosted, "ACME.widgets", "1")

		rec := e.adminDo(router, http.MethodPut, path, "kurra_test", `{"reasons":["legacy","CriticalBugs","Legacy"],"message":"use the new one","alternate_package":{"id":"Acme.Gadgets","range":"[2.0.0,)"}}`)
		requireStatus(t, rec, http.StatusOK)
		var resp struct {
			ID         string   `json:"id"`
			Version    string   `json:"version"`
			Deprecated bool     `json:"deprecated"`
			Reasons    []string `json:"reasons"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.Deprecated || resp.Version != "1.0.0" || resp.ID != "acme.widgets" ||
			strings.Join(resp.Reasons, ",") != "Legacy,CriticalBugs" {
			t.Fatalf("response = %s (%v)", rec.Body.String(), err)
		}

		index := decode[regIndex](t, get(router, hostedURL+"/v3/registration/acme.widgets/index.json"))
		var raw struct {
			Items []struct {
				Items []struct {
					CatalogEntry struct {
						Version     string `json:"version"`
						Listed      bool   `json:"listed"`
						Deprecation *struct {
							Message string   `json:"message"`
							Reasons []string `json:"reasons"`
							Alt     *struct {
								ID    string `json:"id"`
								Range string `json:"range"`
							} `json:"alternatePackage"`
						} `json:"deprecation"`
					} `json:"catalogEntry"`
				} `json:"items"`
			} `json:"items"`
		}
		body := get(router, hostedURL+"/v3/registration/acme.widgets/index.json").Body.Bytes()
		if err := json.Unmarshal(body, &raw); err != nil || index.Count != 1 {
			t.Fatalf("registration: %v\n%s", err, body)
		}
		for _, item := range raw.Items[0].Items {
			d := item.CatalogEntry.Deprecation
			switch item.CatalogEntry.Version {
			case "1.0.0":
				if d == nil || d.Message != "use the new one" || strings.Join(d.Reasons, ",") != "Legacy,CriticalBugs" || d.Alt == nil || d.Alt.ID != "Acme.Gadgets" || d.Alt.Range != "[2.0.0,)" {
					t.Errorf("deprecation of 1.0.0 = %+v", d)
				}
				if !item.CatalogEntry.Listed {
					t.Error("a deprecated version is unlisted")
				}
			case "2.0.0":
				if d != nil {
					t.Errorf("an untouched version has a deprecation: %+v", d)
				}
			}
		}
		// Still downloadable and in the flat list.
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg"), http.StatusOK)
		if got := versionsOf(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json")); len(got) != 2 {
			t.Errorf("versions = %v", got)
		}

		// An alternate package without a range defaults to any version.
		requireStatus(t, e.adminDo(router, http.MethodPut, path, "kurra_test", `{"reasons":["Other"],"alternate_package":{"id":"Acme.Gadgets"}}`), http.StatusOK)
		if !strings.Contains(get(router, hostedURL+"/v3/registration/acme.widgets/index.json").Body.String(), `"range":"*"`) {
			t.Error("an alternate package with no range does not default to *")
		}

		// Clearing removes it; clearing again is a no-op.
		requireStatus(t, e.adminDo(router, http.MethodDelete, path, "kurra_test", ""), http.StatusOK)
		requireStatus(t, e.adminDo(router, http.MethodDelete, path, "kurra_test", ""), http.StatusOK)
		if strings.Contains(get(router, hostedURL+"/v3/registration/acme.widgets/index.json").Body.String(), `"deprecation"`) {
			t.Error("a cleared deprecation is still served")
		}
	})
}

// The deprecation endpoint validates its input, is scoped to the caller's
// tenant and to hosted NuGet registries, needs nuget:publish, and every attempt
// is audited, refused ones included. It is a flag.
func TestDeprecation_EndpointRules(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		path := e.deprecationPath(e.hosted, "acme.widgets", "1.0.0")
		e.gov.reset()

		put := func(token, p, body string) *httptest.ResponseRecorder {
			return e.adminDo(router, http.MethodPut, p, token, body)
		}
		cases := []struct {
			name   string
			rec    *httptest.ResponseRecorder
			status int
		}{
			{"no reasons", put("kurra_test", path, `{}`), http.StatusBadRequest},
			{"unknown reason", put("kurra_test", path, `{"reasons":["Boring"]}`), http.StatusBadRequest},
			{"bad json", put("kurra_test", path, `{`), http.StatusBadRequest},
			{"bad alternate id", put("kurra_test", path, `{"reasons":["Legacy"],"alternate_package":{"id":"not valid!"}}`), http.StatusBadRequest},
			{"unknown version", put("kurra_test", e.deprecationPath(e.hosted, "acme.widgets", "9.9.9"), `{"reasons":["Legacy"]}`), http.StatusNotFound},
			{"unknown package", put("kurra_test", e.deprecationPath(e.hosted, "acme.nope", "1.0.0"), `{"reasons":["Legacy"]}`), http.StatusNotFound},
			{"malformed version", put("kurra_test", e.deprecationPath(e.hosted, "acme.widgets", "x.y"), `{"reasons":["Legacy"]}`), http.StatusNotFound},
			{"the mirror", put("kurra_test", e.deprecationPath(e.mirror, "acme.widgets", "1.0.0"), `{"reasons":["Legacy"]}`), http.StatusConflict},
			{"reader token", put(tokenReader, path, `{"reasons":["Legacy"]}`), http.StatusForbidden},
			{"another tenant", put(tokenOther, path, `{"reasons":["Legacy"]}`), http.StatusForbidden},
		}
		for _, tc := range cases {
			if tc.rec.Code != tc.status {
				t.Errorf("%s: status = %d, want %d (%s)", tc.name, tc.rec.Code, tc.status, tc.rec.Body.String())
			}
		}
		if v := mustVersion(t, e, "acme.widgets", "1.0.0"); v.Deprecation != nil {
			t.Fatalf("a refused request set a deprecation: %+v", v.Deprecation)
		}
		// The attempts that reached the registry are audited as refused; the
		// ones that named another tenant's or a mirror's registry never did.
		refused := 0
		for _, ev := range e.gov.all() {
			if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused || !metaIs(ev.Metadata, "operation", "deprecate") {
				t.Errorf("unexpected event: %+v", ev)
			}
			refused++
		}
		if refused != 8 {
			t.Errorf("recorded %d refused attempts, want 8 (every case that reached the hosted registry)", refused)
		}

		// A real change is audited as a deprecation.
		e.gov.reset()
		requireStatus(t, put("kurra_test", path, `{"reasons":["Other"],"message":"m"}`), http.StatusOK)
		ev := e.gov.only(t)
		if ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedDeprecate || ev.Outcome != hosted.OutcomeSuccess || ev.Name != "acme.widgets" ||
			!metaIs(ev.Metadata, "changed", true) || ev.Registry.ID != e.hosted {
			t.Errorf("event = %+v", ev)
		}
		e.gov.reset()
		requireStatus(t, put("kurra_test", path, `{"reasons":["Other"],"message":"m"}`), http.StatusOK)
		if ev := e.gov.only(t); !metaIs(ev.Metadata, "changed", false) {
			t.Errorf("a repeat is not recorded as a no-op: %+v", ev)
		}
	})
}

// A deprecation body past the JSON limit is refused with 413, audited as a
// refusal, and changes nothing.
func TestDeprecation_OversizedBodyIsRefusedAndAudited(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		path := e.deprecationPath(e.hosted, "acme.widgets", "1.0.0")
		e.gov.reset()

		rec := e.adminDo(router, http.MethodPut, path, "kurra_test", `{"reasons":["Legacy"],"message":"`+strings.Repeat("a", api.DefaultJSONBodyLimit)+`"}`)
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		var got api.ErrorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Error.Code != api.CodeBadRequest {
			t.Fatalf("error = %+v (%v), want code %q", got.Error, err, api.CodeBadRequest)
		}
		ev := e.gov.only(t)
		if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused || !metaIs(ev.Metadata, "status", http.StatusRequestEntityTooLarge) {
			t.Errorf("event = %+v, want a refusal with status=413", ev)
		}
		if v := mustVersion(t, e, "acme.widgets", "1.0.0"); v.Deprecation != nil {
			t.Fatalf("a refused request set a deprecation: %+v", v.Deprecation)
		}
	})
}

// mustVersion reads a version straight from the store.
func mustVersion(t *testing.T, e *env, id, version string) nugetpackage.Version {
	t.Helper()
	_, v, err := e.packages.GetVersion(context.Background(), e.tenant, e.hosted, id, version)
	if err != nil {
		t.Fatalf("GetVersion(%s %s): %v", id, version, err)
	}
	return v
}

// The .nupkg has the package's sha256 as its strong ETag, the publish time as
// Last-Modified and Accept-Ranges; HEAD and conditional requests are answered
// without the content; ranges and If-Range are served.
func TestPackageFile_ValidatorsHeadAndRange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		nupkg := simple(t, "Acme.Widgets", "1.0.0")
		mustPush(t, router, nupkg)
		path := hostedURL + "/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg"
		sum := sha256.Sum256(nupkg)
		wantTag := `"` + hex.EncodeToString(sum[:]) + `"`

		rec := get(router, path)
		etag, lastModified := validators(t, rec)
		if etag != wantTag || lastModified == "" || rec.Header().Get("Accept-Ranges") != "bytes" || rec.Header().Get("Cache-Control") != "private" {
			t.Fatalf("ETag %q (want %q), Last-Modified %q, Accept-Ranges %q, Cache-Control %q", etag, wantTag, lastModified, rec.Header().Get("Accept-Ranges"), rec.Header().Get("Cache-Control"))
		}
		if !bytes.Equal(rec.Body.Bytes(), nupkg) {
			t.Fatal("the body differs from the pushed bytes")
		}

		for name, h := range map[string]map[string]string{
			"If-None-Match":     {"If-None-Match": etag},
			"If-Modified-Since": {"If-Modified-Since": lastModified},
		} {
			requireNotModified(t, conditional(router, http.MethodGet, path, h), etag)
			_ = name
		}

		head := conditional(router, http.MethodHead, path, nil)
		if tag, _ := validators(t, head); tag != etag || head.Body.Len() != 0 || head.Header().Get("Content-Length") != fmt.Sprint(len(nupkg)) || head.Header().Get("Accept-Ranges") != "bytes" {
			t.Errorf("HEAD: ETag %q, %d body bytes, Content-Length %q", tag, head.Body.Len(), head.Header().Get("Content-Length"))
		}

		part := conditional(router, http.MethodGet, path, map[string]string{"Range": "bytes=2-9"})
		requireStatus(t, part, http.StatusPartialContent)
		if !bytes.Equal(part.Body.Bytes(), nupkg[2:10]) || part.Header().Get("Content-Range") != fmt.Sprintf("bytes 2-9/%d", len(nupkg)) {
			t.Errorf("range: %q, Content-Range %q", part.Body.Bytes(), part.Header().Get("Content-Range"))
		}
		suffix := conditional(router, http.MethodGet, path, map[string]string{"Range": "bytes=-5"})
		requireStatus(t, suffix, http.StatusPartialContent)
		if !bytes.Equal(suffix.Body.Bytes(), nupkg[len(nupkg)-5:]) {
			t.Errorf("suffix range: %q", suffix.Body.Bytes())
		}
		// If-Range with the current tag honours the range; a stale one sends the whole file.
		ifRange := conditional(router, http.MethodGet, path, map[string]string{"Range": "bytes=0-3", "If-Range": etag})
		requireStatus(t, ifRange, http.StatusPartialContent)
		stale := conditional(router, http.MethodGet, path, map[string]string{"Range": "bytes=0-3", "If-Range": `"stale"`})
		requireStatus(t, stale, http.StatusOK)
		if !bytes.Equal(stale.Body.Bytes(), nupkg) {
			t.Error("a stale If-Range did not return the whole file")
		}
		requireStatus(t, conditional(router, http.MethodGet, path, map[string]string{"Range": "bytes=999999-"}), http.StatusRequestedRangeNotSatisfiable)

		// An unlisted version is served like any other, with the same tag.
		unlist(t, router, "acme.widgets", "1.0.0")
		if tag, _ := validators(t, get(router, path)); tag != etag {
			t.Errorf("unlisting moved the .nupkg's ETag: %q", tag)
		}

		// The .nuspec has validators of its own.
		spec := hostedURL + "/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.nuspec"
		rec = get(router, spec)
		specTag, _ := validators(t, rec)
		if specTag == etag || rec.Header().Get("Last-Modified") == "" {
			t.Errorf("nuspec ETag %q, Last-Modified %q", specTag, rec.Header().Get("Last-Modified"))
		}
		requireNotModified(t, conditional(router, http.MethodGet, spec, map[string]string{"If-None-Match": specTag}), specTag)

		// Two versions with different bytes have different tags.
		mustPush(t, router, buildNupkg(t, pkgOpts{id: "Acme.Widgets", version: "1.1.0", description: "another"}))
		other, _ := validators(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.1.0/acme.widgets.1.1.0.nupkg"))
		if other == etag {
			t.Error("different packages share an ETag")
		}
	})
}

// Downloads are metered through the governance seam with the bytes served; a
// HEAD, a 304 and a miss are not downloads, and a Range counts what it served.
func TestReadsAreMetered(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		nupkg := simple(t, "Acme.Widgets", "1.0.0")
		mustPush(t, router, nupkg)
		path := hostedURL + "/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg"
		e.gov.reset()

		rec := get(router, path)
		requireStatus(t, rec, http.StatusOK)
		reads := e.gov.reads()
		if len(reads) != 1 || reads[0].Bytes != int64(len(nupkg)) || reads[0].Registry.ID != e.hosted || reads[0].Name != "acme.widgets" || reads[0].Version != "1.0.0" {
			t.Fatalf("reads = %+v, want one of %d bytes", reads, len(nupkg))
		}

		etag := rec.Header().Get("ETag")
		conditional(router, http.MethodHead, path, nil)
		conditional(router, http.MethodGet, path, map[string]string{"If-None-Match": etag})
		get(router, hostedURL+"/v3-flatcontainer/acme.widgets/9.9.9/acme.widgets.9.9.9.nupkg")
		if n := len(e.gov.reads()); n != 1 {
			t.Fatalf("a HEAD, a 304 and a miss were metered: %d reads", n)
		}

		conditional(router, http.MethodGet, path, map[string]string{"Range": "bytes=0-9"})
		reads = e.gov.reads()
		if len(reads) != 2 || reads[1].Bytes != 10 {
			t.Fatalf("a range of 10 bytes was metered as %+v", reads)
		}

		get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.nuspec")
		if reads = e.gov.reads(); len(reads) != 3 || reads[2].Bytes <= 0 {
			t.Fatalf("the nuspec was not metered: %+v", reads)
		}
		for _, ev := range e.gov.all() {
			if ev.Kind != hosted.EventRead {
				t.Errorf("a read produced a %s event: %+v", ev.Kind, ev)
			}
		}
	})
}

// Every push attempt is audited: the success with what was stored, and each
// refusal with the id and version it named when they could be read.
func TestAudit_PushOutcomes(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.handler.MaxPushBytes = 1 << 20

		nupkg := simple(t, "Acme.Widgets", "1.0.0")
		e.gov.reset()
		mustPush(t, router, nupkg)
		ev := e.gov.only(t)
		sum := sha256.Sum256(nupkg)
		if ev.Kind != hosted.EventPublish || ev.Outcome != hosted.OutcomeSuccess || ev.Name != "Acme.Widgets" || ev.Version != "1.0.0" || ev.Bytes != int64(len(nupkg)) ||
			ev.Registry.ID != e.hosted || ev.Actor == "" || ev.OrganizationID == "" || !metaIs(ev.Metadata, "sha256", hex.EncodeToString(sum[:])) {
			t.Fatalf("publish event = %+v", ev)
		}

		refused := func(name string, rec *httptest.ResponseRecorder, status int, outcome, wantName, wantVersion string) {
			t.Helper()
			if rec.Code != status {
				t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, status, rec.Body.String())
			}
			ev := e.gov.only(t)
			e.gov.reset()
			if ev.Kind != hosted.EventRefused || ev.Outcome != outcome || ev.Name != wantName || ev.Version != wantVersion ||
				!metaIs(ev.Metadata, "status", status) || !metaIs(ev.Metadata, "operation", "push") {
				t.Errorf("%s: event = %+v", name, ev)
			}
		}
		e.gov.reset()
		refused("duplicate", push(router, hostedURL, nupkg, t), http.StatusConflict, hosted.OutcomeConflict, "Acme.Widgets", "1.0.0")
		refused("unsupported id", push(router, hostedURL, simple(t, "Ünicode.Pkg", "1.0.0"), t), http.StatusUnprocessableEntity, hosted.OutcomeRefused, "Ünicode.Pkg", "1.0.0")
		refused("bad nuspec", push(router, hostedURL, buildNupkg(t, pkgOpts{id: "Acme.NoAuthors", omitAuthors: true}), t), http.StatusBadRequest, hosted.OutcomeRefused, "", "")
		refused("not a package", push(router, hostedURL, []byte("not a zip"), t), http.StatusBadRequest, hosted.OutcomeRefused, "", "")

		big := buildNupkg(t, pkgOpts{id: "Acme.Big", version: "1.0.0", description: strings.Repeat("x", 4096)})
		e.handler.MaxPushBytes = int64(len(big)) - 1
		refused("too large", push(router, hostedURL, big, t), http.StatusRequestEntityTooLarge, hosted.OutcomeRefused, "", "")
		e.handler.MaxPushBytes = 1 << 20

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, newPush(t, hostedURL, tokenReader, simple(t, "Acme.Other", "1.0.0")))
		refused("no permission", rec, http.StatusForbidden, hosted.OutcomeRefused, "", "")

		e.tombstone("acme.removed", "1.0.0")
		refused("removed earlier", push(router, hostedURL, simple(t, "Acme.Removed", "1.0.0"), t), http.StatusForbidden, hosted.OutcomeRefused, "Acme.Removed", "1.0.0")

		// A refused push left no trace in the registry.
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.other/index.json"), http.StatusNotFound)
	})
}

// A symbol package is refused with 501 and nothing is stored, not stored as a
// package that would collide with the .nupkg of the same id and version.
func TestPush_SymbolPackageIsRefused(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		symbols := buildNupkg(t, pkgOpts{id: "Acme.Widgets", version: "1.0.0", packageTypes: `<packageType name="SymbolsPackage" />`})
		e.gov.reset()
		rec := push(router, hostedURL, symbols, t)
		requireStatus(t, rec, http.StatusNotImplemented)
		if !strings.Contains(rec.Body.String(), "symbol") {
			t.Errorf("body = %q, want a message naming symbol packages", rec.Body.String())
		}
		ev := e.gov.only(t)
		if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeUnsupported || ev.Name != "Acme.Widgets" || !metaIs(ev.Metadata, "operation", "push symbols") {
			t.Errorf("event = %+v", ev)
		}
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json"), http.StatusNotFound)
		// The package itself can still be pushed afterwards.
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
	})
}

// Unlist, relist and their refusals are audited, with whether they changed
// anything; a reader token is refused with 403 and audited.
func TestAudit_UnlistAndRelist(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		path := hostedURL + "/v3/push/Acme.Widgets/1.0"

		check := func(name string, method string, status int, action, outcome string, changed bool) {
			t.Helper()
			e.gov.reset()
			rec := request(router, method, path, tokenAdmin, nil, nil)
			if rec.Code != status {
				t.Fatalf("%s: status = %d, want %d", name, rec.Code, status)
			}
			ev := e.gov.only(t)
			if ev.Action != action || ev.Outcome != outcome || ev.Name != "Acme.Widgets" || ev.Version != "1.0" || !metaIs(ev.Metadata, "changed", changed) || ev.Registry.ID != e.hosted {
				t.Errorf("%s: event = %+v", name, ev)
			}
		}
		check("unlist", http.MethodDelete, http.StatusNoContent, audit.ActionHostedUnlist, hosted.OutcomeSuccess, true)
		check("unlist again", http.MethodDelete, http.StatusNoContent, audit.ActionHostedUnlist, hosted.OutcomeSuccess, false)
		check("relist", http.MethodPost, http.StatusOK, audit.ActionHostedRelist, hosted.OutcomeSuccess, true)
		check("relist again", http.MethodPost, http.StatusOK, audit.ActionHostedRelist, hosted.OutcomeSuccess, false)

		e.gov.reset()
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/Acme.Widgets/9.9.9", tokenAdmin, nil, nil), http.StatusNotFound)
		ev := e.gov.only(t)
		if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused || ev.Name != "Acme.Widgets" || ev.Version != "9.9.9" || !metaIs(ev.Metadata, "operation", "unlist") {
			t.Errorf("unknown version: event = %+v", ev)
		}

		e.gov.reset()
		requireStatus(t, request(router, http.MethodDelete, path, tokenReader, nil, nil), http.StatusForbidden)
		ev = e.gov.only(t)
		if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused || !metaHas(ev.Metadata, "reason", string(rbac.PermissionNuGetDelete)) {
			t.Errorf("reader token: event = %+v", ev)
		}
		// The refusal changed nothing.
		if v := mustVersion(t, e, "acme.widgets", "1.0.0"); !v.Listed {
			t.Error("a refused unlist unlisted the version")
		}
	})
}

// The documents are read-only: a write method on one is a 405 that names what
// is allowed, nothing changes, and the attempt is audited on a hosted registry.
func TestUnsupportedMethods(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		before := get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json").Header().Get("ETag")

		docs := []string{
			"/v3/index.json",
			"/v3-flatcontainer/acme.widgets/index.json",
			"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg",
			"/v3/registration/acme.widgets/index.json",
			"/v3/registration-semver2/acme.widgets/1.0.0.json",
			"/v3/search",
			"/v3/autocomplete",
		}
		for _, doc := range docs {
			for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
				e.gov.reset()
				rec := request(router, method, hostedURL+doc, "kurra_test", nil, nil)
				if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
					t.Errorf("%s %s: status %d, Allow %q; want 405, GET, HEAD", method, doc, rec.Code, rec.Header().Get("Allow"))
					continue
				}
				ev := e.gov.only(t)
				if ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeUnsupported || !metaIs(ev.Metadata, "status", http.StatusMethodNotAllowed) {
					t.Errorf("%s %s: event = %+v", method, doc, ev)
				}
			}
		}

		// The push resource takes PUT, a version takes DELETE and POST.
		for _, tc := range []struct{ method, path, allow string }{
			{http.MethodPost, "/v3/push", "PUT"},
			{http.MethodPost, "/v3/push/", "PUT"},
			{http.MethodDelete, "/v3/push", "PUT"},
			{http.MethodPut, "/v3/push/acme.widgets/1.0.0", "DELETE, POST"},
			{http.MethodPatch, "/v3/push/acme.widgets/1.0.0", "DELETE, POST"},
		} {
			rec := request(router, tc.method, hostedURL+tc.path, "kurra_test", nil, nil)
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != tc.allow {
				t.Errorf("%s %s: status %d, Allow %q; want 405, %q", tc.method, tc.path, rec.Code, rec.Header().Get("Allow"), tc.allow)
			}
		}

		// A mirror answers the same 405 and audits nothing.
		e.gov.reset()
		mirror := "/nuget/" + mirrorSlug
		for _, tc := range []struct{ method, path string }{
			{http.MethodPost, "/v3/search"},
			{http.MethodDelete, "/v3-flatcontainer/acme.widgets/index.json"},
			{http.MethodPut, "/v3/index.json"},
		} {
			rec := request(router, tc.method, mirror+tc.path, "kurra_test", nil, nil)
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("mirror %s %s: status %d, Allow %q", tc.method, tc.path, rec.Code, rec.Header().Get("Allow"))
			}
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, newPush(t, mirror, "kurra_test", simple(t, "Acme.Other", "1.0.0")))
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") == "" {
			t.Errorf("mirror push: status %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
		}
		// The permission still decides between 403 and 405 on a mirror.
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, newPush(t, mirror, tokenReader, simple(t, "Acme.Other", "1.0.0")))
		requireStatus(t, rec, http.StatusForbidden)
		if n := len(e.gov.all()); n != 0 {
			t.Errorf("a mirror's refusals were audited: %+v", e.gov.all())
		}

		if after := get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json").Header().Get("ETag"); after != before {
			t.Error("a refused write moved the package")
		}
	})
}
