package cargohosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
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

// last returns the most recent event and fails if there is none.
func (r *recorder) last(t *testing.T) hosted.Event {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.events) == 0 {
		t.Fatal("no event was reported")
	}
	return r.events[len(r.events)-1]
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

func request(router http.Handler, method, path, token string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func indexLines(t *testing.T, rec *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	requireStatus(t, rec, http.StatusOK)
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(rec.Body.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("index line %q: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}

func TestIndex_ETagFollowsEveryChange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		path := hostedURL + "/le/ft/left-pad"
		mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0"), crate: []byte("v1")})

		rec := get(router, path, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		etag := rec.Header().Get("ETag")
		if etag == "" || strings.HasPrefix(etag, "W/") || rec.Header().Get("Last-Modified") == "" {
			t.Fatalf("validators: ETag %q, Last-Modified %q", etag, rec.Header().Get("Last-Modified"))
		}
		if got := rec.Header().Get("Cache-Control"); got != "private, no-cache" {
			t.Fatalf("Cache-Control = %q", got)
		}

		cond := func(tag string) *httptest.ResponseRecorder {
			return request(router, http.MethodGet, path, "kurra_test", map[string]string{"If-None-Match": tag})
		}
		if rec := cond(etag); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Fatalf("matching If-None-Match: status %d, %d body bytes", rec.Code, rec.Body.Len())
		}
		if rec := cond(`"other"`); rec.Code != http.StatusOK {
			t.Fatalf("other tag: status %d", rec.Code)
		}
		lastMod := rec.Header().Get("Last-Modified")
		if rec := request(router, http.MethodGet, path, "kurra_test", map[string]string{"If-Modified-Since": lastMod}); rec.Code != http.StatusNotModified {
			t.Fatalf("If-Modified-Since: status %d", rec.Code)
		}

		changed := func(what string, do func()) string {
			t.Helper()
			do()
			rec := get(router, path, "kurra_test")
			requireStatus(t, rec, http.StatusOK)
			next := rec.Header().Get("ETag")
			if next == etag {
				t.Fatalf("%s did not change the ETag", what)
			}
			if cond(etag).Code != http.StatusOK {
				t.Fatalf("a stale ETag was answered 304 after %s", what)
			}
			return next
		}
		yank := func(method, op string) {
			requireStatus(t, doCargoRequest(router, method, hostedURL+"/api/v1/crates/left-pad/1.0.0/"+op, tokenAdmin, nil), http.StatusOK)
		}
		etag = changed("a publish", func() { mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.1.0"), crate: []byte("v2")}) })
		etag = changed("a yank", func() { yank(http.MethodDelete, "yank") })
		// Yanking what is yanked changes nothing, so the tag stays.
		yank(http.MethodDelete, "yank")
		if rec := cond(etag); rec.Code != http.StatusNotModified {
			t.Fatalf("a no-op yank changed the ETag: status %d", rec.Code)
		}
		changed("an unyank", func() { yank(http.MethodPut, "unyank") })

		// A refused duplicate leaves it alone too.
		etag = get(router, path, "kurra_test").Header().Get("ETag")
		requireStatus(t, publish(t, router, publishSpec{meta: meta("left-pad", "1.1.0"), crate: []byte("v2")}), http.StatusConflict)
		if cond(etag).Code != http.StatusNotModified {
			t.Fatal("a refused publish changed the ETag")
		}

		// HEAD answers the headers only.
		head := request(router, http.MethodHead, path, "kurra_test", nil)
		if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("ETag") != etag {
			t.Fatalf("HEAD: status %d, %d body bytes, ETag %q", head.Code, head.Body.Len(), head.Header().Get("ETag"))
		}
		// An unknown crate has no validators.
		miss := get(router, hostedURL+"/no/pe/nope", "kurra_test")
		requireCargoError(t, miss, http.StatusNotFound)
		if miss.Header().Get("ETag") != "" {
			t.Fatal("a 404 carries an ETag")
		}
	})
}

func TestIndexLine_PubtimeAndFeatureSyntax(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		m := meta("feat", "1.0.0")
		m["features"] = map[string]any{
			"default": []any{"std"},
			"std":     []any{},
			"serde":   []any{"dep:serde_dep"},
			"weak":    []any{"serde_dep?/derive"},
		}
		before := time.Now().UTC().Add(-2 * time.Second)
		mustPublish(t, router, publishSpec{meta: m, crate: []byte("f1")})
		mustPublish(t, router, publishSpec{meta: meta("feat", "1.1.0"), crate: []byte("f2")})

		lines := indexLines(t, get(router, hostedURL+"/fe/at/feat", "kurra_test"))
		first := lines[0]
		pub, err := time.Parse("2006-01-02T15:04:05Z", first["pubtime"].(string))
		if err != nil || pub.Before(before) || pub.After(time.Now().Add(time.Second)) {
			t.Fatalf("pubtime = %v, %v", first["pubtime"], err)
		}
		features, _ := first["features"].(map[string]any)
		features2, _ := first["features2"].(map[string]any)
		if len(features) != 2 || features["default"] == nil || features["std"] == nil {
			t.Fatalf("features = %v", features)
		}
		if len(features2) != 2 || features2["serde"] == nil || features2["weak"] == nil {
			t.Fatalf("features2 = %v", features2)
		}
		if first["v"] != float64(2) {
			t.Fatalf("v = %v, want 2 when features2 is used", first["v"])
		}
		if lines[1]["v"] != float64(1) || lines[1]["features2"] != nil {
			t.Fatalf("a crate without new-syntax features: v = %v, features2 = %v", lines[1]["v"], lines[1]["features2"])
		}

		// pubtime is the publish time and stays put on yank.
		requireStatus(t, doCargoRequest(router, http.MethodDelete, hostedURL+"/api/v1/crates/feat/1.0.0/yank", tokenAdmin, nil), http.StatusOK)
		again := indexLines(t, get(router, hostedURL+"/fe/at/feat", "kurra_test"))[0]
		if again["pubtime"] != first["pubtime"] || again["yanked"] != true {
			t.Fatalf("after yank: pubtime %v (was %v), yanked %v", again["pubtime"], first["pubtime"], again["yanked"])
		}
	})
}

func TestDownload_ValidatorsHeadAndRange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		crate := []byte("0123456789abcdef")
		mustPublish(t, router, publishSpec{meta: meta("dl", "1.0.0"), crate: crate})
		path := hostedURL + "/api/v1/crates/dl/1.0.0/download"
		cksum := indexLines(t, get(router, hostedURL+"/2/dl", "kurra_test"))[0]["cksum"].(string)

		rec := get(router, path, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if rec.Header().Get("ETag") != `"`+cksum+`"` || rec.Header().Get("Accept-Ranges") != "bytes" || rec.Header().Get("Last-Modified") == "" {
			t.Fatalf("headers: %v", rec.Header())
		}
		if rec := request(router, http.MethodGet, path, "kurra_test", map[string]string{"If-None-Match": `"` + cksum + `"`}); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Fatalf("conditional GET: status %d", rec.Code)
		}
		head := request(router, http.MethodHead, path, "kurra_test", nil)
		if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != "16" {
			t.Fatalf("HEAD: status %d, body %d, Content-Length %q", head.Code, head.Body.Len(), head.Header().Get("Content-Length"))
		}
		part := request(router, http.MethodGet, path, "kurra_test", map[string]string{"Range": "bytes=4-9"})
		if part.Code != http.StatusPartialContent || part.Body.String() != "456789" || part.Header().Get("Content-Range") != "bytes 4-9/16" {
			t.Fatalf("Range: status %d, body %q, Content-Range %q", part.Code, part.Body.String(), part.Header().Get("Content-Range"))
		}
		// A yanked version is still served with the same validators.
		requireStatus(t, doCargoRequest(router, http.MethodDelete, hostedURL+"/api/v1/crates/dl/1.0.0/yank", tokenAdmin, nil), http.StatusOK)
		if rec := get(router, path, "kurra_test"); rec.Code != http.StatusOK || rec.Header().Get("ETag") != `"`+cksum+`"` {
			t.Fatalf("yanked download: status %d", rec.Code)
		}
		requireCargoError(t, request(router, http.MethodGet, hostedURL+"/api/v1/crates/dl/9.9.9/download", "kurra_test", nil), http.StatusNotFound)
		if rec := request(router, http.MethodHead, hostedURL+"/api/v1/crates/dl/9.9.9/download", "kurra_test", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("HEAD of a missing version: status %d", rec.Code)
		}
	})
}

func TestGovernance_AuditsEveryWriteAndMetersReads(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		rec := &recorder{}
		e.handler.Governance = rec
		router := e.router()

		mustPublish(t, router, publishSpec{meta: meta("aud", "1.0.0"), crate: []byte("abc")})
		ev := rec.last(t)
		if ev.Kind != hosted.EventPublish || ev.Name != "aud" || ev.Version != "1.0.0" || ev.Outcome != hosted.OutcomeSuccess || ev.Bytes != 3 || ev.Actor == "" {
			t.Fatalf("publish event = %+v", ev)
		}

		requireStatus(t, publish(t, router, publishSpec{meta: meta("aud", "1.0.0"), crate: []byte("abc")}), http.StatusConflict)
		if ev := rec.last(t); ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeConflict || ev.Name != "aud" || ev.Version != "1.0.0" {
			t.Fatalf("duplicate event = %+v", ev)
		}
		requireStatus(t, publish(t, router, publishSpec{token: tokenReader, meta: meta("aud", "2.0.0")}), http.StatusForbidden)
		if ev := rec.last(t); ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused || !strings.Contains(ev.Detail, string(rbac.PermissionCargoPublish)) {
			t.Fatalf("forbidden publish event = %+v", ev)
		}
		requireStatus(t, publish(t, router, publishSpec{meta: meta("1bad", "1.0.0")}), http.StatusBadRequest)
		if ev := rec.last(t); ev.Kind != hosted.EventRefused || ev.Name != "1bad" {
			t.Fatalf("invalid publish event = %+v", ev)
		}
		e.ent.licensed.Store(false)
		requireStatus(t, publish(t, router, publishSpec{meta: meta("aud", "3.0.0")}), http.StatusForbidden)
		if ev := rec.last(t); ev.Kind != hosted.EventRefused || !strings.Contains(ev.Detail, "not licensed") {
			t.Fatalf("unlicensed publish event = %+v", ev)
		}
		e.ent.licensed.Store(true)

		yankPath := hostedURL + "/api/v1/crates/aud/1.0.0/"
		requireStatus(t, doCargoRequest(router, http.MethodDelete, yankPath+"yank", tokenAdmin, nil), http.StatusOK)
		if ev := rec.last(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedYank || ev.Version != "1.0.0" || ev.Outcome != hosted.OutcomeSuccess || !strings.Contains(ev.Detail, "changed=true") {
			t.Fatalf("yank event = %+v", ev)
		}
		requireStatus(t, doCargoRequest(router, http.MethodDelete, yankPath+"yank", tokenAdmin, nil), http.StatusOK)
		if ev := rec.last(t); !strings.Contains(ev.Detail, "changed=false") {
			t.Fatalf("repeated yank event = %+v", ev)
		}
		requireStatus(t, doCargoRequest(router, http.MethodPut, yankPath+"unyank", tokenAdmin, nil), http.StatusOK)
		if ev := rec.last(t); ev.Action != audit.ActionHostedUnyank {
			t.Fatalf("unyank event = %+v", ev)
		}
		requireStatus(t, doCargoRequest(router, http.MethodDelete, hostedURL+"/api/v1/crates/aud/9.9.9/yank", tokenAdmin, nil), http.StatusNotFound)
		if ev := rec.last(t); ev.Kind != hosted.EventRefused || ev.Version != "9.9.9" {
			t.Fatalf("yank of a missing version event = %+v", ev)
		}
		requireStatus(t, doCargoRequest(router, http.MethodDelete, yankPath+"yank", tokenReader, nil), http.StatusForbidden)
		if ev := rec.last(t); ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeRefused {
			t.Fatalf("forbidden yank event = %+v", ev)
		}
		requireStatus(t, doCargoRequest(router, http.MethodPut, hostedURL+"/api/v1/crates/aud/owners", "kurra_test", []byte(`{"users":["x"]}`)), http.StatusNotImplemented)
		if ev := rec.last(t); ev.Kind != hosted.EventRefused || ev.Outcome != hosted.OutcomeUnsupported {
			t.Fatalf("owner event = %+v", ev)
		}

		// Reads are metered, not audited as writes; a HEAD or 304 meters nothing.
		before := rec.count()
		requireStatus(t, get(router, hostedURL+"/api/v1/crates/aud/1.0.0/download", "kurra_test"), http.StatusOK)
		if rec.count() != before+1 {
			t.Fatalf("a download reported %d events", rec.count()-before)
		}
		if ev := rec.last(t); ev.Kind != hosted.EventRead || ev.Bytes != 3 || ev.Name != "aud" {
			t.Fatalf("read event = %+v", ev)
		}
		before = rec.count()
		request(router, http.MethodHead, hostedURL+"/api/v1/crates/aud/1.0.0/download", "kurra_test", nil)
		get(router, hostedURL+"/le/ft/left-pad", "kurra_test")
		if rec.count() != before {
			t.Fatalf("HEAD and index reads reported %d events", rec.count()-before)
		}
	})
}

func TestOwnersAndSearchAnswerClearly(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("own", "1.0.0")})
		owners := hostedURL + "/api/v1/crates/own/owners"

		var doc struct {
			Users []map[string]any `json:"users"`
		}
		rec := get(router, owners, "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || len(doc.Users) != 1 {
			t.Fatalf("owners = %s", rec.Body.String())
		}
		requireCargoError(t, get(router, hostedURL+"/api/v1/crates/nope/owners", "kurra_test"), http.StatusNotFound)
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			detail := requireCargoError(t, doCargoRequest(router, method, owners, "kurra_test", []byte(`{"users":["x"]}`)), http.StatusNotImplemented)
			if !strings.Contains(detail, "kurra") {
				t.Fatalf("detail = %q", detail)
			}
		}
		requireCargoError(t, doCargoRequest(router, http.MethodPut, owners, tokenReader, nil), http.StatusForbidden)

		requireCargoError(t, get(router, hostedURL+"/api/v1/crates?q=own&per_page=10", "kurra_test"), http.StatusNotImplemented)

		// A mirror's search is an empty result, not an error.
		rec = get(router, "/cargo/"+mirrorSlug+"/api/v1/crates?q=serde", "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if strings.ReplaceAll(rec.Body.String(), " ", "") != `{"crates":[],"meta":{"total":0}}` {
			t.Fatalf("mirror search = %s", rec.Body.String())
		}
	})
}

func TestUnauthorizedCarriesTheCargoChallenge(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	for _, token := range []string{"", "kurra_unknown"} {
		rec := request(router, http.MethodGet, hostedURL+"/config.json", token, nil)
		requireStatus(t, rec, http.StatusUnauthorized)
		if got, want := rec.Header().Get("WWW-Authenticate"), `Cargo login_url="`+publicBase+`/"`; got != want {
			t.Fatalf("WWW-Authenticate = %q, want %q", got, want)
		}
	}
}

func TestMirrorIndex_ConditionalAndNoHead(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	path := "/cargo/" + mirrorSlug + "/3/f/foo"

	rec := get(router, path, "kurra_test")
	requireStatus(t, rec, http.StatusOK)
	etag := rec.Header().Get("ETag")
	if etag == "" || rec.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("mirror index validators: ETag %q, Cache-Control %q", etag, rec.Header().Get("Cache-Control"))
	}
	if rec := request(router, http.MethodGet, path, "kurra_test", map[string]string{"If-None-Match": etag}); rec.Code != http.StatusNotModified {
		t.Fatalf("matching If-None-Match: status %d", rec.Code)
	}
	if rec := request(router, http.MethodHead, path, "kurra_test", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("HEAD on a mirror: status %d, want 405", rec.Code)
	}
}
