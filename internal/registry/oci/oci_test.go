package oci

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/registry"
)

// TestMain opts every test in this package out of exchangeBearerToken's
// realm safety check (see oci.go): the challenge-response tests below
// stand a real registry in for httptest.NewServer, which is loopback —
// exactly what that check exists to reject from a real upstream's realm.
// This is a controlled, this-package-only test double, not the
// tenant-configurable-upstream scenario the check protects against.
func TestMain(m *testing.M) {
	netguard.SetAllowPrivate(true)
	m.Run()
}

// testHost strips the scheme off an httptest.Server URL so it can stand
// in for a configured mirror's Upstream host.
func testHost(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	host, ok := strings.CutPrefix(srv.URL, "http://")
	if !ok {
		t.Fatalf("unexpected httptest URL %q", srv.URL)
	}
	return host
}

func TestAdapterFetch_Blob(t *testing.T) {
	var gotPath, gotAccept string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAccept = r.Header.Get("Accept")
		w.Write([]byte("blob-bytes"))
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "docker",
		Name:      "library/alpine",
		Path:      "blobs/sha256:aaaa",
	}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != "blob-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/v2/library/alpine/blobs/sha256:aaaa"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
	// Blob requests shouldn't force a manifest Accept header.
	if gotAccept != "" {
		t.Fatalf("unexpected Accept header on a blob request: %q", gotAccept)
	}
}

func TestAdapterFetch_ManifestByDigest(t *testing.T) {
	var gotPath, gotAccept string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAccept = r.Header.Get("Accept")
		w.Write([]byte(`{"schemaVersion":2}`))
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "helm", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "helm",
		Name:      "myorg/mychart",
		Path:      "manifests/sha256:bbbb",
	}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()

	if string(body) != `{"schemaVersion":2}` {
		t.Fatalf("unexpected body: %q", body)
	}
	if want := "/v2/myorg/mychart/manifests/sha256:bbbb"; gotPath != want {
		t.Fatalf("upstream path = %q, want %q", gotPath, want)
	}
	if gotAccept == "" {
		t.Fatal("expected a manifest Accept header to be set")
	}
}

func TestAdapterFetchWithCredential_AttachesBasicAuth(t *testing.T) {
	var gotUser, gotPass string
	var gotOK bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotOK = r.BasicAuth()
		w.Write([]byte("blob-bytes"))
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaa"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "basic", Username: "robot", Password: "docker-token"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()

	if !gotOK || gotUser != "robot" || gotPass != "docker-token" {
		t.Fatalf("unexpected basic auth: user=%q pass=%q ok=%v", gotUser, gotPass, gotOK)
	}
}

// TestAdapterFetch_UpstreamUnauthorized_NoRealmUnreachable models a
// registry whose 401 challenge names a realm kurra can't reach —
// exchangeBearerToken fails, and fetch must surface the original 401
// rather than hang or panic.
func TestAdapterFetch_UpstreamUnauthorized_TokenEndpointUnreachable(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="http://127.0.0.1:1",service="example"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "docker",
		Name:      "library/alpine",
		Path:      "manifests/latest",
	}

	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error when the token realm can't be reached")
	}
}

// ociTokenTestServer stands in for a registry's whole distribution-spec
// pull path: the resource endpoint 401s with a Bearer challenge pointing
// at its own /token endpoint, which mints a fixed token; the resource
// endpoint then accepts only that exact bearer token. Mirrors the real
// Docker Hub shape (registry host serves the challenge, a *different*
// path — realistically a different host, auth.docker.io — serves the
// token) closely enough to exercise the full round trip.
func ociTokenTestServer(t *testing.T, wantToken string, checkAuth func(r *http.Request) bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if checkAuth != nil && !checkAuth(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if got := r.URL.Query().Get("scope"); got == "" {
			t.Errorf("token request missing scope query param")
		}
		if got := r.URL.Query().Get("service"); got != "example" {
			t.Errorf("token request service = %q, want %q", got, "example")
		}
		json.NewEncoder(w).Encode(map[string]string{"token": wantToken})
	})
	mux.HandleFunc("/v2/", func(w http.ResponseWriter, r *http.Request) {
		if auth := r.Header.Get("Authorization"); auth == "Bearer "+wantToken {
			w.Write([]byte("blob-bytes"))
			return
		}
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(
			`Bearer realm=%q,service="example",scope="repository:library/alpine:pull"`,
			srv.URL+"/token"))
		w.WriteHeader(http.StatusUnauthorized)
	})
	srv = httptest.NewServer(mux)
	return srv
}

// TestAdapterFetch_ChallengeResponse_Anonymous covers Fetch's (nil-cred)
// path: an anonymous resource request 401s, kurra exchanges an
// anonymous token at the challenge's realm, and retries — the flow that
// makes a public Docker Hub image resolve at all.
func TestAdapterFetch_ChallengeResponse_Anonymous(t *testing.T) {
	upstream := ociTokenTestServer(t, "anon-token-123", func(r *http.Request) bool {
		if _, _, ok := r.BasicAuth(); ok {
			t.Errorf("anonymous token request unexpectedly carried credentials")
			return false
		}
		return true
	})
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaa"}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "blob-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
}

// TestAdapterFetch_ChallengeResponse_RejectsUnsafeRealm is a regression
// test for the exchangeBearerToken SSRF fix
// (the 2026-09-22 security audit Finding 6): with the package-wide
// test override off, a challenge realm on loopback (indistinguishable,
// from kurra's own process, from a real registry's 401 redirecting the
// token fetch to an internal address) must be rejected, not followed.
// fetchResponse's existing, unrelated-to-this-fix behavior is to fall
// through to the original 401 on *any* failed token exchange rather than
// surfacing a distinct error (see its own comment), so the observable
// proof here is twofold: Fetch ultimately fails (never reaches
// blob-bytes), and — the part that actually matters — the token
// endpoint is never hit at all, meaning exchangeBearerToken rejected the
// realm before ever making the request.
func TestAdapterFetch_ChallengeResponse_RejectsUnsafeRealm(t *testing.T) {
	netguard.SetAllowPrivate(false)
	defer netguard.SetAllowPrivate(true) // restore TestMain's package-wide override

	tokenEndpointHit := false
	upstream := ociTokenTestServer(t, "anon-token-123", func(r *http.Request) bool {
		tokenEndpointHit = true
		return true
	})
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaa"}

	_, err := a.Fetch(context.Background(), art)
	if err == nil {
		t.Fatal("Fetch: expected an error (loopback token realm must not be followed), got nil")
	}
	if tokenEndpointHit {
		t.Error("exchangeBearerToken hit the loopback token endpoint — the realm safety check did not fire")
	}
}

// TestAdapterFetch_ChallengeResponse_WithCredential covers
// FetchWithCredential: the credential is presented to the challenge's
// token endpoint, not the resource request itself — matching how Docker
// Hub and other real registries expect the token-auth dance to run.
func TestAdapterFetch_ChallengeResponse_WithCredential(t *testing.T) {
	var gotUser, gotPass string
	upstream := ociTokenTestServer(t, "cred-token-456", func(r *http.Request) bool {
		var ok bool
		gotUser, gotPass, ok = r.BasicAuth()
		return ok
	})
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaa"}

	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "basic", Username: "robot", Password: "docker-pat"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "blob-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if gotUser != "robot" || gotPass != "docker-pat" {
		t.Fatalf("credential presented to token endpoint = %q/%q, want robot/docker-pat", gotUser, gotPass)
	}
}

// TestAdapterFetch_ChallengeResponse_ForeignRealmGetsNoCredential checks the
// stored credential is withheld from a token realm on another host.
func TestAdapterFetch_ChallengeResponse_ForeignRealmGetsNoCredential(t *testing.T) {
	var gotAuth string
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		json.NewEncoder(w).Encode(map[string]string{"token": "tok"})
	}))
	defer tokenSrv.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer tok" {
			w.Write([]byte("blob-bytes"))
			return
		}
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm=%q,service="example"`, tokenSrv.URL+"/token"))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaa"}
	rc, err := a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "basic", Username: "robot", Password: "secret"})
	if err != nil {
		t.Fatalf("FetchWithCredential: %v", err)
	}
	rc.Close()
	if gotAuth != "" {
		t.Fatalf("foreign realm received Authorization %q, want none", gotAuth)
	}
}

func TestRealmMayReceiveCredential(t *testing.T) {
	cases := []struct {
		name, scheme, upstream, realm string
		want                          bool
	}{
		{"same host https", "", "ghcr.io", "https://ghcr.io/token", true},
		{"same host with port", "", "reg.example:5000", "https://reg.example:5000/token", true},
		{"docker hub auth realm", "", "registry-1.docker.io", "https://auth.docker.io/token", true},
		{"docker hub auth realm, index host", "", "index.docker.io", "https://auth.docker.io/token", true},
		{"docker hub auth realm over http", "", "registry-1.docker.io", "http://auth.docker.io/token", false},
		{"docker auth realm for other upstream", "", "ghcr.io", "https://auth.docker.io/token", false},
		{"lookalike docker realm", "", "registry-1.docker.io", "https://auth.docker.io.attacker.com/token", false},
		{"lookalike docker subdomain", "", "registry-1.docker.io", "https://evil.docker.io.attacker.com/token", false},
		{"other host", "", "reg.example", "https://auth.example/token", false},
		{"other port", "", "reg.example:5000", "https://reg.example:6000/token", false},
		{"http realm on https upstream", "", "ghcr.io", "http://ghcr.io/token", false},
		{"http realm on http upstream", "http", "reg.local", "http://reg.local/token", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &Adapter{Upstream: tc.upstream, Scheme: tc.scheme}
			u, err := url.Parse(tc.realm)
			if err != nil {
				t.Fatal(err)
			}
			if got := a.realmMayReceiveCredential(u); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestAdapterFetch_ChallengeResponse_ScopeFallback covers a registry that
// challenges without echoing a scope back — fetch has to build one itself
// from the artifact, or the token request would be missing a required
// query param.
func TestAdapterFetch_ChallengeResponse_ScopeFallback(t *testing.T) {
	var gotScope string
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		gotScope = r.URL.Query().Get("scope")
		json.NewEncoder(w).Encode(map[string]string{"token": "tok"})
	})
	mux.HandleFunc("/v2/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer tok" {
			w.Write([]byte("blob-bytes"))
			return
		}
		// Deliberately no scope param in the challenge itself.
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm=%q,service="example"`, srv.URL+"/token"))
		w.WriteHeader(http.StatusUnauthorized)
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, srv), Scheme: "http", Client: srv.Client()}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaa"}

	if _, err := a.Fetch(context.Background(), art); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if want := "repository:library/alpine:pull"; gotScope != want {
		t.Fatalf("fallback scope = %q, want %q", gotScope, want)
	}
}

func TestParseBearerChallenge(t *testing.T) {
	// A scope with a comma-separated action list inside the quotes is the
	// case a naive top-level comma split would mishandle.
	header := `Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/alpine:pull,push"`
	c, ok := parseBearerChallenge(header)
	if !ok {
		t.Fatal("parseBearerChallenge returned ok=false for a valid challenge")
	}
	if c.realm != "https://auth.docker.io/token" || c.service != "registry.docker.io" || c.scope != "repository:library/alpine:pull,push" {
		t.Fatalf("parsed challenge = %+v", c)
	}

	if _, ok := parseBearerChallenge(`Basic realm="example"`); ok {
		t.Fatal("expected ok=false for a non-Bearer challenge")
	}
	if _, ok := parseBearerChallenge(""); ok {
		t.Fatal("expected ok=false for an empty header")
	}
}

type recordingQuotaObserver struct{ lastHeaders http.Header }

func (r *recordingQuotaObserver) ObserveQuota(headers http.Header) { r.lastHeaders = headers }

func TestAdapterFetch_ReportsQuotaHeadersOnSuccess(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("RateLimit-Limit", "100;w=21600")
		w.Header().Set("RateLimit-Remaining", "88;w=21600")
		w.Write([]byte("blob-bytes"))
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaa"}

	observer := &recordingQuotaObserver{}
	ctx := registry.WithQuotaObserver(context.Background(), observer)
	rc, err := a.Fetch(ctx, art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	rc.Close()

	if observer.lastHeaders == nil {
		t.Fatal("ObserveQuota was never called")
	}
	if got := observer.lastHeaders.Get("RateLimit-Remaining"); got != "88;w=21600" {
		t.Fatalf("RateLimit-Remaining reported to the observer = %q, want %q", got, "88;w=21600")
	}
}

func TestAdapterFetch_ReportsQuotaHeadersOnThrottledResponse(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("RateLimit-Remaining", "0;w=21600")
		w.Header().Set("Retry-After", "300")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaa"}

	observer := &recordingQuotaObserver{}
	ctx := registry.WithQuotaObserver(context.Background(), observer)
	// A 429 is still an error from Fetch's perspective (non-200) — the
	// point of this test is that the observer sees the headers anyway.
	if _, err := a.Fetch(ctx, art); err == nil {
		t.Fatal("expected an error for a 429 upstream response")
	}

	if observer.lastHeaders == nil {
		t.Fatal("ObserveQuota was never called for a 429 response — this is exactly the case quota tracking needs it for")
	}
	if got := observer.lastHeaders.Get("Retry-After"); got != "300" {
		t.Fatalf("Retry-After reported to the observer = %q, want %q", got, "300")
	}
}

func TestAdapterFetch_NoObserverInContextIsANoOp(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("blob-bytes"))
	}))
	defer upstream.Close()

	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, upstream), Scheme: "http", Client: upstream.Client()}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aaaa"}

	// No registry.WithQuotaObserver — must not panic just because nothing
	// is listening.
	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	rc.Close()
}

func TestNew_Name(t *testing.T) {
	a := New("dockerhub-mirror", "registry-1.docker.io")
	if got := a.Name(); got != "dockerhub-mirror" {
		t.Fatalf("Name() = %q, want dockerhub-mirror", got)
	}
	if a.Upstream != "registry-1.docker.io" {
		t.Fatalf("Upstream = %q", a.Upstream)
	}
}
