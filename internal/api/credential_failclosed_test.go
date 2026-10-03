package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	npmreg "github.com/kurra-dev/kurra/internal/registry/npm"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// failingCredentialStore stands in for a credential store whose lookup
// fails (DB down, decrypt or KMS error).
type failingCredentialStore struct{ *fakeCredentialStore }

func (failingCredentialStore) GetCredential(ctx context.Context, tenantID, ecosystem, upstreamID string) (credential.Resolved, error) {
	return credential.Resolved{}, errors.New("credential: decrypt: cipher: message authentication failed")
}

// failingUpstreamCredentials is an upstream credential store whose lookup
// fails.
type failingUpstreamCredentials struct{}

func (failingUpstreamCredentials) Resolve(context.Context, string, string) (upstreamcred.Resolved, error) {
	return upstreamcred.Resolved{}, errors.New("upstreamcred: decrypt: cipher: message authentication failed")
}

// countingUpstream is a fake upstream that counts every request it gets.
func countingUpstream(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Write([]byte("{}"))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// mavenCredentialDeps is the deps of a Maven mirror whose upstream credential
// store fails every lookup.
func mavenCredentialDeps(client *http.Client) Deps {
	gw := cache.New(registry.NewManager(), memstore.New())
	gw.UpstreamCredentials = failingUpstreamCredentials{}
	return Deps{Gateway: gw, Usage: fakeUsageStore{}, UpstreamHTTPClient: client}
}

// serveMaven serves path from a mirror of upstreamURL that references the
// upstream credential credentialID (none when empty).
func serveMaven(deps Deps, upstreamURL, credentialID, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/maven/"+path, nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "path", Value: "/" + path}}
	withTestMavenMirror(c, upstreamURL, credentialID)
	callHandler(c, mavenHandler(deps))
	return rec
}

// TestCredentialLookupError_FailsClosed covers that a configured credential
// that can't be resolved fails the request with no upstream request.
func TestCredentialLookupError_FailsClosed(t *testing.T) {
	failing := failingCredentialStore{newFakeCredentialStore()}

	t.Run("maven artifact", func(t *testing.T) {
		srv, calls := countingUpstream(t)
		rec := serveMaven(mavenCredentialDeps(srv.Client()), srv.URL, "cred1", "com/acme/lib/1.0/lib-1.0.jar")
		assertCredentialFailure(t, rec, calls)
	})

	t.Run("maven metadata", func(t *testing.T) {
		srv, calls := countingUpstream(t)
		rec := serveMaven(mavenCredentialDeps(srv.Client()), srv.URL, "cred1", "com/acme/lib/maven-metadata.xml")
		assertCredentialFailure(t, rec, calls)
	})

	t.Run("npm security live proxy", func(t *testing.T) {
		srv, calls := countingUpstream(t)
		adapter := &npmreg.Adapter{Upstream: srv.URL, Client: srv.Client()}
		gw := cache.New(registry.NewManager(), nil)
		gw.UpstreamCredentials = failingUpstreamCredentials{}
		deps := Deps{Gateway: gw}
		reg := registries.Registry{ID: "r1", UpstreamCredentialID: "cred1"}

		rec := httptest.NewRecorder()
		c := newTestContext(rec, httptest.NewRequest(http.MethodPost, "/npm/-/npm/v1/security/advisories/bulk", nil))
		withTestPrincipal(c)
		proxyNpmSecurityLive(c, deps, PrincipalFrom(c), reg, adapter, "advisories/bulk", []byte("{}"))
		c.Writer.WriteHeaderNow()
		assertCredentialFailure(t, rec, calls)
	})

	t.Run("oci tag-addressed manifest", func(t *testing.T) {
		srv, calls := countingUpstream(t)
		u, _ := url.Parse(srv.URL)
		adapter := ociregistry.New("docker", u.Host)
		adapter.Scheme = "http"
		adapter.Client = srv.Client()
		gw := cache.New(registry.NewManager(), nil)
		gw.Credentials = failing
		deps := Deps{Gateway: gw}

		rec := httptest.NewRecorder()
		c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil))
		withTestPrincipal(c)
		ociProxyGetAuthenticated(c, deps, adapter, "docker", "up1", "library/alpine", "manifests/latest")
		c.Writer.WriteHeaderNow()
		assertCredentialFailure(t, rec, calls)
	})
}

func assertCredentialFailure(t *testing.T, rec *httptest.ResponseRecorder, calls *atomic.Int32) {
	t.Helper()
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body: %s)", rec.Code, rec.Body.String())
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("expected zero upstream requests, got %d", n)
	}
}

// TestCredentialAbsent_FetchesAnonymously checks that no configured
// credential is still an anonymous fetch, not an error.
func TestCredentialAbsent_FetchesAnonymously(t *testing.T) {
	var calls atomic.Int32
	var sawAuth atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "" {
			sawAuth.Store(true)
		}
		w.Write([]byte("jar-bytes"))
	}))
	defer srv.Close()

	rec := serveMaven(mavenCredentialDeps(srv.Client()), srv.URL, "", "com/acme/lib/1.0/lib-1.0.jar")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "jar-bytes") {
		t.Fatalf("status = %d, body = %q, want 200 jar-bytes", rec.Code, rec.Body.String())
	}
	if calls.Load() != 1 || sawAuth.Load() {
		t.Fatalf("upstream calls = %d, Authorization sent = %v; want 1 anonymous call", calls.Load(), sawAuth.Load())
	}
}
