package githubauth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestResolveUserID(t *testing.T) {
	var calls atomic.Int32
	var gotUser, gotPass string
	var gotPath string
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		gotPath = r.URL.Path
		gotUser, gotPass, _ = r.BasicAuth()
		switch r.URL.Path {
		case "/users/octocat":
			_, _ = w.Write([]byte(`{"id": 583231, "login": "octocat"}`))
		case "/users/ghost":
			http.NotFound(w, r)
		case "/users/rate-limited":
			w.WriteHeader(http.StatusForbidden)
		case "/users/no-id":
			_, _ = w.Write([]byte(`{"login": "no-id"}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer github.Close()
	h := &Handler{Config: Config{ClientID: "app-id", ClientSecret: "app-secret"}}
	h.httpClient = githubTestClient(github.URL)
	ctx := context.Background()

	id, err := h.ResolveUserID(ctx, "octocat")
	if err != nil || id != "583231" {
		t.Fatalf("octocat = %q, %v; want its numeric id", id, err)
	}
	if gotPath != "/users/octocat" || gotUser != "app-id" || gotPass != "app-secret" {
		t.Fatalf("asked %q as %q/%q; want the OAuth app's credentials", gotPath, gotUser, gotPass)
	}

	if _, err := h.ResolveUserID(ctx, "ghost"); !errors.Is(err, ErrGitHubUserNotFound) {
		t.Fatalf("a login no account has: %v, want ErrGitHubUserNotFound", err)
	}
	for _, login := range []string{"rate-limited", "no-id"} {
		if _, err := h.ResolveUserID(ctx, login); err == nil || errors.Is(err, ErrGitHubUserNotFound) {
			t.Fatalf("%s: %v, want an error that is not 'no such account'", login, err)
		}
	}

	// What can never be a login is refused without asking GitHub, so it cannot
	// shape the request path.
	before := calls.Load()
	for _, login := range []string{"", "a/b", "../orgs/x", "a b", "-lead", "trail-", "dou--ble", "octo\ncat", "a?b=c", "x" + string(make([]byte, 40))} {
		if _, err := h.ResolveUserID(ctx, login); !errors.Is(err, ErrGitHubUserNotFound) {
			t.Errorf("ResolveUserID(%q) = %v, want ErrGitHubUserNotFound", login, err)
		}
	}
	if calls.Load() != before {
		t.Fatalf("a malformed login reached GitHub (%d requests)", calls.Load()-before)
	}
}
