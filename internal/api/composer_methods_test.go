package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The repository protocol is read-only: a mirror answers a write method, and
// HEAD, with a 405 that names GET, and nothing reaches the upstream. Only the
// advisory API takes a POST.
func TestComposerMirror_WriteMethodsAndHeadAreMethodNotAllowed(t *testing.T) {
	env := newComposerMirrorEnv(t)
	before := len(env.a.paths)

	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead} {
		rec := env.do(method, "/composer/mirror-a/p2/psr/log.json", nil)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
			t.Fatalf("%s: status = %d, Allow %q, want 405 naming GET", method, rec.Code, rec.Header().Get("Allow"))
		}
	}
	for _, path := range []string{"/composer/mirror-a/p2/psr/log.json", "/composer/mirror-a/packages.json", "/composer/mirror-a/notify-batch"} {
		rec := env.do(http.MethodPost, path, strings.NewReader("x=1"))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST %s: status = %d, want 405", path, rec.Code)
		}
	}
	env.a.mu.Lock()
	reached := len(env.a.paths) - before
	env.a.mu.Unlock()
	if reached != 0 {
		t.Fatalf("a refused method reached the upstream %d times", reached)
	}
}

// Every 401 carries the Basic challenge, and a token is accepted as the Basic
// password (any username) or as a bearer token, the two credential types
// Composer sends.
func TestComposerAuth_ChallengeAndCredentialStyles(t *testing.T) {
	env := newComposerMirrorEnv(t)
	router := NewRouter(env.deps)
	path := "/composer/mirror-a/packages.json"

	for name, setup := range map[string]func(*http.Request){
		"none":         func(*http.Request) {},
		"wrong basic":  func(r *http.Request) { r.SetBasicAuth("token", "wrong") },
		"wrong bearer": func(r *http.Request) { r.Header.Set("Authorization", "Bearer wrong") },
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		setup(req)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != `Basic realm="kurra"` {
			t.Fatalf("%s: status = %d, WWW-Authenticate %q", name, rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
	}
	for name, setup := range map[string]func(*http.Request){
		"basic":  func(r *http.Request) { r.SetBasicAuth("anything", "kurra_test") },
		"bearer": func(r *http.Request) { r.Header.Set("Authorization", "Bearer kurra_test") },
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		setup(req)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, body %s", name, rec.Code, rec.Body.String())
		}
	}
}
