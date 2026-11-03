package oci

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// tokenRegistry is a registry that hands out a token per exchange, valid for
// expiresIn, and records every request it is sent.
type tokenRegistry struct {
	srv       *httptest.Server
	expiresIn int
	// digest is the Docker-Content-Digest of every manifest, "" for none.
	digest string

	mu       sync.Mutex
	requests []string
	issued   map[string]string // token to the user that asked for it
	revoked  map[string]bool
	accepts  []string
}

func newTokenRegistry(t *testing.T) *tokenRegistry {
	t.Helper()
	r := &tokenRegistry{expiresIn: 300, issued: map[string]string{}, revoked: map[string]bool{}}
	r.srv = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *tokenRegistry) serve(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, req.Method+" "+req.URL.Path)
	if req.URL.Path == "/token" {
		user, _, _ := req.BasicAuth()
		token := fmt.Sprintf("tok-%d", len(r.issued))
		r.issued[token] = user
		_, _ = fmt.Fprintf(w, `{"token":%q,"expires_in":%d}`, token, r.expiresIn)
		return
	}
	token := ""
	if h := req.Header.Get("Authorization"); len(h) > len("Bearer ") {
		token = h[len("Bearer "):]
	}
	if _, ok := r.issued[token]; !ok || r.revoked[token] {
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+r.srv.URL+`/token",service="test"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	r.accepts = append(r.accepts, req.Header.Get("Accept"))
	if r.digest != "" {
		w.Header().Set("Docker-Content-Digest", r.digest)
	}
	w.Header().Set("Content-Length", "123")
	w.WriteHeader(http.StatusOK)
}

// take returns and forgets the requests sent so far.
func (r *tokenRegistry) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.requests
	r.requests = nil
	return out
}

func (r *tokenRegistry) adapter(t *testing.T) *Adapter {
	return &Adapter{ecosystem: "docker", Upstream: testHost(t, r.srv), Scheme: "http", Client: r.srv.Client(), Tokens: NewTokenCache()}
}

func tagOf(cred string) registry.Artifact {
	return registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/latest", RegistryID: "reg", UpstreamCredentialID: cred}
}

// After the first request's challenge and exchange, a request to the same
// repository is sent once, with the token kept from the exchange.
func TestTokens_ARequestAfterTheFirstIsSentOnce(t *testing.T) {
	r := newTokenRegistry(t)
	r.digest = "sha256:" + fmt.Sprintf("%064x", 1)
	a := r.adapter(t)
	cred := &registry.Credential{Scheme: "basic", Username: "u", Password: "p"}

	for i, want := range []int{3, 1, 1} {
		if _, _, err := a.ResolveTag(context.Background(), tagOf("cred-1"), cred); err != nil {
			t.Fatal(err)
		}
		if got := r.take(); len(got) != want {
			t.Fatalf("request %d sent %v, want %d requests", i+1, got, want)
		}
	}
}

// A credential whose secret changed, under the same id, never sends a token
// minted for the old secret; nor does another credential, or none.
func TestTokens_ARotatedCredentialMintsItsOwn(t *testing.T) {
	r := newTokenRegistry(t)
	a := r.adapter(t)
	old := &registry.Credential{Scheme: "basic", Username: "u", Password: "old"}
	if _, _, err := a.ResolveTag(context.Background(), tagOf("cred-1"), old); err != nil {
		t.Fatal(err)
	}
	r.take()
	for name, c := range map[string]struct {
		id   string
		cred *registry.Credential
	}{
		"rotated":   {"cred-1", &registry.Credential{Scheme: "basic", Username: "u", Password: "new"}},
		"another":   {"cred-2", old},
		"anonymous": {"", nil},
	} {
		if _, _, err := a.ResolveTag(context.Background(), tagOf(c.id), c.cred); err != nil {
			t.Fatal(err)
		}
		if got := r.take(); len(got) != 3 || got[1] != "GET /token" {
			t.Fatalf("%s: sent %v, want the challenge, its own exchange and the retry", name, got)
		}
	}
}

// A kept token the registry refuses is dropped and exchanged again.
func TestTokens_ARefusedTokenIsExchangedAgain(t *testing.T) {
	r := newTokenRegistry(t)
	a := r.adapter(t)
	if _, _, err := a.ResolveTag(context.Background(), tagOf(""), nil); err != nil {
		t.Fatal(err)
	}
	r.take()
	r.mu.Lock()
	r.revoked["tok-0"] = true
	r.mu.Unlock()
	if _, _, err := a.ResolveTag(context.Background(), tagOf(""), nil); err != nil {
		t.Fatal(err)
	}
	if got := r.take(); len(got) != 3 {
		t.Fatalf("with the kept token refused: sent %v, want it refused, an exchange and the retry", got)
	}
	if _, _, err := a.ResolveTag(context.Background(), tagOf(""), nil); err != nil {
		t.Fatal(err)
	}
	if got := r.take(); len(got) != 1 {
		t.Fatalf("after the new exchange: sent %v, want one request", got)
	}
}

func TestTokenCache_HoldsATokenUntilShortlyBeforeItExpires(t *testing.T) {
	now := time.Now()
	c := NewTokenCache()
	c.now = func() time.Time { return now }
	c.put("k", "tok", 60*time.Second)
	if _, ok := c.get("k"); !ok {
		t.Fatal("a fresh token was not kept")
	}
	now = now.Add(30 * time.Second)
	if _, ok := c.get("k"); ok {
		t.Fatal("a token within 30s of its expiry was still used")
	}
	c.put("short", "tok", 20*time.Second)
	if _, ok := c.get("short"); ok {
		t.Fatal("a token valid for less than the margin was kept")
	}
	c.put("default", "tok", 0)
	now = now.Add(29 * time.Second)
	if _, ok := c.get("default"); !ok {
		t.Fatal("a token with no expires_in was not kept for the default 60s less the margin")
	}
}

func TestResolveTag(t *testing.T) {
	r := newTokenRegistry(t)
	digest := "sha256:" + fmt.Sprintf("%064x", 7)
	r.digest = digest
	a := r.adapter(t)
	got, size, err := a.ResolveTag(context.Background(), tagOf(""), nil)
	if err != nil || got != digest || size != 123 {
		t.Fatalf("ResolveTag = %q, %d, %v; want the digest and size", got, size, err)
	}
	r.mu.Lock()
	accept := r.accepts[len(r.accepts)-1]
	r.mu.Unlock()
	if accept != acceptManifests {
		t.Fatalf("Accept %q, want the GET's %q", accept, acceptManifests)
	}

	// Docker-Content-Digest on a HEAD is a SHOULD: without one the tag is fetched.
	r.digest = ""
	if got, _, err := a.ResolveTag(context.Background(), tagOf(""), nil); err != nil || got != "" {
		t.Fatalf("with no digest header: %q, %v; want none and no error", got, err)
	}
}

func TestResolveTag_AThrottleIsAnUpstreamStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	a := &Adapter{ecosystem: "docker", Upstream: testHost(t, srv), Scheme: "http", Client: srv.Client(), Tokens: NewTokenCache()}
	_, _, err := a.ResolveTag(context.Background(), tagOf(""), nil)
	var st *registry.ErrUpstreamStatus
	if !errors.As(err, &st) || st.StatusCode != http.StatusTooManyRequests || st.RetryAfter != 30*time.Second {
		t.Fatalf("err = %v, want the 429 with its Retry-After", err)
	}
}

func TestIsTag(t *testing.T) {
	a := &Adapter{}
	for path, want := range map[string]bool{
		"manifests/latest": true, "manifests/sha256:" + fmt.Sprintf("%064x", 1): false,
		"blobs/sha256:aa": false, "tags/list": false, "manifests/": false,
	} {
		if got := a.IsTag(registry.Artifact{Path: path}); got != want {
			t.Errorf("IsTag(%q) = %v, want %v", path, got, want)
		}
	}
	if got := a.ByDigest(registry.Artifact{Path: "manifests/latest", Version: "latest"}, "sha256:x"); got.Path != "manifests/sha256:x" || got.Version != "" {
		t.Errorf("ByDigest = %+v", got)
	}
}
