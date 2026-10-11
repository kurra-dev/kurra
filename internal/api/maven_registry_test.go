package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	mavenreg "github.com/kurra-dev/kurra/internal/registry/maven"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// mavenRouterEnv is tenant t1 with a Maven mirror "central" and a hosted Maven
// registry "hosted" but no hosted implementation wired, and a fake
// repo1.maven.org that counts its requests.
type mavenRouterEnv struct {
	deps Deps
	hits atomic.Int32
}

func newMavenRouterEnv(t *testing.T) *mavenRouterEnv {
	t.Helper()
	env := &mavenRouterEnv{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.hits.Add(1)
		switch {
		case strings.HasSuffix(r.URL.Path, "maven-metadata.xml"):
			_, _ = w.Write([]byte("<metadata/>"))
		case strings.HasSuffix(r.URL.Path, ".jar"):
			_, _ = w.Write([]byte("jar-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)

	store := newFakeRegistryStore()
	for _, r := range []registries.Registry{
		{TenantID: "t1", Ecosystem: registries.Maven, Kind: registries.KindMirror, Slug: "central", DisplayName: "central", UpstreamURL: upstream.URL},
		{TenantID: "t1", Ecosystem: registries.Maven, Kind: registries.KindHosted, Slug: "hosted", DisplayName: "hosted"},
		{TenantID: "t2", Ecosystem: registries.Maven, Kind: registries.KindMirror, Slug: "theirs", DisplayName: "theirs", UpstreamURL: upstream.URL},
	} {
		if _, err := store.Create(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	reg := registry.NewManager()
	reg.Register(&mavenreg.Adapter{Upstream: upstream.URL, Client: upstream.Client()})
	env.deps = Deps{
		Registry: reg,
		Gateway:  cache.New(reg, storagetest.Shared{Store: memstore.New()}),
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RegistryResolver:     registries.NewResolver(store, registries.WithResolverTTL(time.Hour)),
	}
	return env
}

func (e *mavenRouterEnv) do(method, path string, authenticated bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if authenticated {
		req.SetBasicAuth("ci", "kurra_test")
	}
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	return rec
}

// A mirror serves under its slug: the existing mirror behaviour, with the
// prefix stripped before the upstream is asked.
func TestMavenMirror_ServesUnderThePrefix(t *testing.T) {
	env := newMavenRouterEnv(t)
	rec := env.do(http.MethodGet, "/maven/central/org/acme/lib/1.0/lib-1.0.jar", true)
	if rec.Code != http.StatusOK || rec.Body.String() != "jar-bytes" {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = env.do(http.MethodGet, "/maven/central/org/acme/lib/maven-metadata.xml", true)
	if rec.Code != http.StatusOK || rec.Body.String() != "<metadata/>" {
		t.Fatalf("metadata: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// The unprefixed routes of earlier versions are gone: the first segment is read
// as a slug, and no such registry exists.
func TestMaven_UnprefixedRoutesAreNotServed(t *testing.T) {
	env := newMavenRouterEnv(t)
	for _, path := range []string{"/maven/org/acme/lib/1.0/lib-1.0.jar", "/maven/org/acme/lib/maven-metadata.xml"} {
		if rec := env.do(http.MethodGet, path, true); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if n := env.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the upstream", n)
	}
	if rec := env.do(http.MethodPut, "/maven/org/acme/lib/1.0/lib-1.0.jar", true); rec.Code != http.StatusNotFound {
		t.Fatalf("PUT status = %d, want 404", rec.Code)
	}
}

// An unknown slug and another tenant's slug are the same plain-text 404, and an
// unauthenticated request gets the Basic challenge before any lookup.
func TestMaven_ResolutionErrorsArePlainText(t *testing.T) {
	env := newMavenRouterEnv(t)
	for _, slug := range []string{"nope", "theirs"} {
		rec := env.do(http.MethodGet, "/maven/"+slug+"/org/acme/lib/1.0/lib-1.0.jar", true)
		if rec.Code != http.StatusNotFound || rec.Body.String() != "registry not found" {
			t.Errorf("%s: status = %d, body = %q", slug, rec.Code, rec.Body.String())
		}
	}
	rec := env.do(http.MethodGet, "/maven/central/org/acme/lib/1.0/lib-1.0.jar", false)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != `Basic realm="kurra"` {
		t.Fatalf("status = %d, challenge = %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
}

// Without a hosted implementation wired a hosted registry reads as 404 and
// takes no writes; a mirror takes none either, answers HEAD as it did before
// (not found) and names what it allows. Nothing reaches the upstream.
func TestMaven_NoHostedHandler(t *testing.T) {
	env := newMavenRouterEnv(t)
	for _, tc := range []struct {
		method, path string
		want         int
		allow        string
	}{
		{http.MethodGet, "/maven/hosted/org/acme/lib/1.0/lib-1.0.jar", http.StatusNotFound, ""},
		{http.MethodGet, "/maven/hosted/org/acme/lib/maven-metadata.xml", http.StatusNotFound, ""},
		{http.MethodHead, "/maven/hosted/org/acme/lib/1.0/lib-1.0.jar", http.StatusNotFound, ""},
		{http.MethodPut, "/maven/hosted/org/acme/lib/1.0/lib-1.0.jar", http.StatusMethodNotAllowed, "GET"},
		{http.MethodPut, "/maven/central/org/acme/lib/1.0/lib-1.0.jar", http.StatusMethodNotAllowed, "GET"},
		{http.MethodHead, "/maven/central/org/acme/lib/1.0/lib-1.0.jar", http.StatusNotFound, ""},
		{http.MethodDelete, "/maven/central/org/acme/lib/1.0/lib-1.0.jar", http.StatusMethodNotAllowed, "GET"},
		{http.MethodPost, "/maven/hosted/org/acme/lib/1.0/lib-1.0.jar", http.StatusMethodNotAllowed, "GET"},
	} {
		rec := env.do(tc.method, tc.path, true)
		if rec.Code != tc.want || rec.Header().Get("Allow") != tc.allow {
			t.Errorf("%s %s: status = %d, Allow = %q; want %d, %q", tc.method, tc.path, rec.Code, rec.Header().Get("Allow"), tc.want, tc.allow)
		}
	}
	if n := env.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the upstream", n)
	}
}

// Without a registry resolver no Maven route is registered.
func TestMaven_NoRoutesWithoutResolver(t *testing.T) {
	router := NewRouter(Deps{Registry: registry.NewManager()})
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodHead} {
		req := httptest.NewRequest(method, "/maven/central/org/acme/lib/1.0/lib-1.0.jar", nil)
		req.SetBasicAuth("ci", "kurra_sometoken")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", method, rec.Code)
		}
	}
}
