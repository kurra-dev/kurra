package rpm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestNewForUpstream_IgnoresTrailingSlashes(t *testing.T) {
	a := NewForUpstream(" https://mirror.example/pub/ ", nil)
	if a.Upstream != "https://mirror.example/pub" {
		t.Fatalf("Upstream = %q", a.Upstream)
	}
	if a.Client == nil {
		t.Fatal("no client")
	}
}

func TestValidPath(t *testing.T) {
	for p, want := range map[string]bool{
		"repodata/repomd.xml":                         true,
		"Packages/b/bash-5.2-1.fc38.x86_64.rpm":       true,
		"Packages/g/gcc-c++-13.2.1-1.fc38.x86_64.rpm": true,
		"":                      false,
		"/repodata/repomd.xml":  false,
		"repodata/../secret":    false,
		"repodata//repomd.xml":  false,
		"./repodata/repomd.xml": false,
		"a\\b":                  false,
		"a?b=c":                 false,
		"a#b":                   false,
		"a%2e%2e/b":             false,
		"a b":                   false,
		"a\nb":                  false,
	} {
		if got := ValidPath(p); got != want {
			t.Errorf("ValidPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestAdapterFetch_RefusesAnInvalidPath(t *testing.T) {
	hit := false
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer upstream.Close()
	a := NewForUpstream(upstream.URL, upstream.Client())
	if _, err := a.Fetch(context.Background(), registry.Artifact{Path: "Packages/../../etc/passwd"}); err == nil {
		t.Fatal("an invalid path was fetched")
	}
	if hit {
		t.Fatal("the upstream was contacted")
	}
}

// A throttling answer is an error carrying Retry-After so the gateway can back
// off and serve a stale copy.
func TestAdapterFetchMetadata_ThrottleIsAnError(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(status)
		}))
		a := NewForUpstream(upstream.URL, upstream.Client())
		_, err := a.FetchMetadata(context.Background(), registry.Artifact{Ecosystem: "rpm", Path: "repodata/repomd.xml"}, nil, "")
		upstream.Close()
		var st *registry.ErrUpstreamStatus
		if !errors.As(err, &st) || st.StatusCode != status || st.RetryAfter.Seconds() != 7 {
			t.Fatalf("status %d: err = %v", status, err)
		}
	}
}

func TestAdapterFetchMetadata_BoundsTheBody(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, 4096))
	}))
	defer upstream.Close()
	a := NewForUpstream(upstream.URL, upstream.Client())
	a.MaxMetadataBytes = 1024
	_, err := a.FetchMetadata(context.Background(), registry.Artifact{Path: "repodata/repomd.xml"}, nil, "")
	if !errors.Is(err, registry.ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

// The credential belongs to the upstream's own origin: a redirect to another
// host (a mirror a redirector points at) is followed without it.
func TestAdapter_CredentialIsNotSentToARedirectTarget(t *testing.T) {
	var targetAuth string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("ok"))
	}))
	defer target.Close()
	var originAuth string
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originAuth = r.Header.Get("Authorization")
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer origin.Close()

	a := NewForUpstream(origin.URL, &http.Client{})
	cred := registry.Credential{Scheme: "bearer", Token: "secret"}
	art := registry.Artifact{Ecosystem: "rpm", Path: "repodata/repomd.xml"}
	if _, err := a.FetchMetadata(context.Background(), art, &cred, ""); err != nil {
		t.Fatal(err)
	}
	rc, err := a.FetchWithCredential(context.Background(), registry.Artifact{Ecosystem: "rpm", Path: "Packages/a/a-1-1.noarch.rpm"}, cred)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	if originAuth != "Bearer secret" {
		t.Fatalf("origin saw %q", originAuth)
	}
	if targetAuth != "" {
		t.Fatalf("redirect target saw %q", targetAuth)
	}
}
