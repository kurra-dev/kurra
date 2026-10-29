package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// serveOCIHost hands req to NewOCIHostHandler the way the registry hostname
// listener does: with the registry the host resolved to in its context.
func serveOCIHost(deps Deps, reg registries.Registry, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	NewOCIHostHandler(deps).ServeHTTP(rec, req.WithContext(registries.NewContext(req.Context(), reg)))
	return rec
}

func ociMirrorRegistry() registries.Registry {
	return registries.Registry{
		ID: "11111111-1111-4111-8111-111111111111", TenantID: "t1", Ecosystem: ecosystem.Docker, Kind: registries.KindMirror,
		Slug: "hub", Hostname: "hub.registry.test", UpstreamURL: "https://registry-1.docker.io", UpstreamCredentialID: "cred-1",
	}
}

func ociGet(path, token string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "hub.registry.test"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func TestOCIHost_MirrorUsesTheRegistryRow(t *testing.T) {
	deps, _, usageStore := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	reg := ociMirrorRegistry()

	// No upstream credential store is configured, so a mirror that names a
	// credential must fail closed instead of fetching anonymously.
	rec := serveOCIHost(deps, reg, ociGet("/v2/library/alpine/manifests/latest", "kurra_test"))
	if rec.Code == http.StatusOK || adapter.calls != 0 {
		t.Fatalf("status = %d, upstream calls = %d: a configured credential that cannot be resolved must refuse the fetch", rec.Code, adapter.calls)
	}

	reg.UpstreamCredentialID = ""
	rec = serveOCIHost(deps, reg, ociGet("/v2/library/alpine/blobs/"+ociDigestOf("blob-bytes"), "kurra_test"))
	if rec.Code != http.StatusOK || rec.Body.String() != "blob-bytes" {
		t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
	}
	art := adapter.lastArt
	if art.RegistryID != reg.ID || art.UpstreamID != reg.ID {
		t.Fatalf("artifact scoped to registry %q / upstream %q, want %q for both", art.RegistryID, art.UpstreamID, reg.ID)
	}
	if got := art.CacheKey(); strings.Count(got, reg.ID) != 1 {
		t.Fatalf("cache key %q holds the registry id %d times, want once", got, strings.Count(got, reg.ID))
	}
	if len(usageStore.calls) != 1 || usageStore.calls[0] != "docker" {
		t.Fatalf("usage calls = %v", usageStore.calls)
	}
}

func TestOCIHost_TwoMirrorsOfOneUpstreamDoNotShareCacheEntries(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "blob-bytes"}
	stubOCIAdapterFactory(t, adapter)
	a, b := ociMirrorRegistry(), ociMirrorRegistry()
	a.UpstreamCredentialID, b.UpstreamCredentialID = "", ""
	b.ID, b.Slug, b.Hostname = "22222222-2222-4222-8222-222222222222", "hub2", "hub2.registry.test"
	path := "/v2/library/alpine/blobs/" + ociDigestOf("blob-bytes")

	for _, reg := range []registries.Registry{a, b, a, b} {
		if rec := serveOCIHost(deps, reg, ociGet(path, "kurra_test")); rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
	}
	if adapter.calls != 2 {
		t.Fatalf("%d upstream fetches for two mirrors read twice, want 2 (one per mirror)", adapter.calls)
	}
}

func TestOCIHost_MirrorRefusesWrites(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: "x"}
	stubOCIAdapterFactory(t, adapter)
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/v2/library/alpine/blobs/uploads/"},
		{http.MethodPut, "/v2/library/alpine/manifests/latest"},
		{http.MethodDelete, "/v2/library/alpine/manifests/latest"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader("x"))
		req.Host = "hub.registry.test"
		req.Header.Set("Authorization", "Bearer kurra_test")
		rec := serveOCIHost(deps, ociMirrorRegistry(), req)
		if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Body.String(), "UNSUPPORTED") {
			t.Errorf("%s %s = %d %s, want 405 UNSUPPORTED", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
	if adapter.calls != 0 {
		t.Fatalf("%d upstream calls for refused writes", adapter.calls)
	}
}

func TestOCIHost_Authentication(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	reg := ociMirrorRegistry()

	rec := serveOCIHost(deps, reg, ociGet("/v2/", ""))
	want := `Bearer realm="http://hub.registry.test/v2/token",service="hub.registry.test"`
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != want {
		t.Fatalf("unauthenticated = %d, challenge %q, want 401 %q", rec.Code, rec.Header().Get("WWW-Authenticate"), want)
	}
	if rec := serveOCIHost(deps, reg, ociGet("/v2/", "nope")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token = %d", rec.Code)
	}
	if rec := serveOCIHost(deps, reg, ociGet("/v2/", "kurra_test")); rec.Code != http.StatusOK {
		t.Fatalf("valid token = %d", rec.Code)
	}

	// docker login stores the token as the Basic password for the host.
	req := ociGet("/v2/token?service=hub.registry.test", "")
	req.SetBasicAuth("anyone", "kurra_test")
	rec = serveOCIHost(deps, reg, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"token":"kurra_test"`) {
		t.Fatalf("token endpoint = %d %s", rec.Code, rec.Body)
	}
}

func TestOCIHost_TokenOfAnotherTenantIsRefused(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	deps.Tokens = &fakeOCITokenStore{validToken: "kurra_test", principal: auth.Principal{TenantID: "t2", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)}}
	for _, path := range []string{"/v2/", "/v2/token", "/v2/library/alpine/manifests/latest"} {
		rec := serveOCIHost(deps, ociMirrorRegistry(), ociGet(path, "kurra_test"))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s = %d, want 403", path, rec.Code)
		}
	}
}

// Pulling needs oci:pull; the version probe and the token exchange do not, so
// a token that can only push can still log in.
func TestOCIHost_PullPermission(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	adapter := &fakeOCIAdapter{ecosystem: "docker", body: `{"schemaVersion":2}`}
	stubOCIAdapterFactory(t, adapter)
	deps.Tokens = &fakeOCITokenStore{validToken: "kurra_test", principal: auth.Principal{TenantID: "t1", Role: tenancy.RoleSecurityManager, RoleID: string(tenancy.RoleSecurityManager)}}
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""

	rec := serveOCIHost(deps, reg, ociGet("/v2/library/alpine/manifests/latest", "kurra_test"))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "DENIED") {
		t.Fatalf("pull without the OCI pull permission = %d %s", rec.Code, rec.Body)
	}
	if adapter.calls != 0 {
		t.Fatal("the upstream was contacted for a refused pull")
	}
	for _, path := range []string{"/v2/", "/v2/token"} {
		if rec := serveOCIHost(deps, reg, ociGet(path, "kurra_test")); rec.Code != http.StatusOK {
			t.Errorf("%s = %d, want 200", path, rec.Code)
		}
	}
}

type fakeOCIHosted struct {
	served []registries.Registry
}

func (f *fakeOCIHosted) Serve(c *gin.Context, reg registries.Registry) {
	f.served = append(f.served, reg)
	c.Status(http.StatusTeapot)
}

func TestOCIHost_DispatchByKind(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	hosted := ociMirrorRegistry()
	hosted.Kind, hosted.UpstreamURL, hosted.UpstreamCredentialID = registries.KindHosted, "", ""

	// Without a hosted implementation a hosted registry is a 404.
	if rec := serveOCIHost(deps, hosted, ociGet("/v2/library/alpine/manifests/latest", "kurra_test")); rec.Code != http.StatusNotFound {
		t.Fatalf("hosted without an engine = %d, want 404", rec.Code)
	}

	fake := &fakeOCIHosted{}
	deps.OCIHosted = fake
	if rec := serveOCIHost(deps, hosted, ociGet("/v2/library/alpine/manifests/latest", "kurra_test")); rec.Code != http.StatusTeapot {
		t.Fatalf("hosted = %d, want the hosted handler's answer", rec.Code)
	}
	// The token endpoint is the same for both kinds and never reaches the engine.
	if rec := serveOCIHost(deps, hosted, ociGet("/v2/token", "kurra_test")); rec.Code != http.StatusOK {
		t.Fatalf("token on a hosted registry = %d", rec.Code)
	}
	if len(fake.served) != 1 || fake.served[0].ID != hosted.ID {
		t.Fatalf("hosted handler served %v", fake.served)
	}
}

// A hosted registry's client IP ranges are applied as a mirror's are: a refused
// request never reaches the hosted engine, and an allowed one does.
func TestOCIHost_HostedUpstreamAccessApplied(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	hosted := ociMirrorRegistry()
	hosted.Kind, hosted.UpstreamURL, hosted.UpstreamCredentialID = registries.KindHosted, "", ""
	fake := &fakeOCIHosted{}
	deps.OCIHosted = fake
	path := "/v2/library/alpine/manifests/latest"

	access := &stubUpstreamAccess{allow: false}
	deps.UpstreamAccess = access
	if rec := serveOCIHost(deps, hosted, ociGet(path, "kurra_test")); rec.Code != http.StatusForbidden {
		t.Fatalf("denied = %d body %s, want 403", rec.Code, rec.Body)
	}
	if len(fake.served) != 0 {
		t.Fatalf("the hosted engine served %v although access was denied", fake.served)
	}
	if len(access.ids) != 1 || access.ids[0] != hosted.ID {
		t.Fatalf("access checked for %v, want the hosted registry %q", access.ids, hosted.ID)
	}

	deps.UpstreamAccess = &stubUpstreamAccess{allow: true}
	if rec := serveOCIHost(deps, hosted, ociGet(path, "kurra_test")); rec.Code != http.StatusTeapot {
		t.Fatalf("allowed = %d, want the hosted engine's answer", rec.Code)
	}
}

func TestOCIHost_OnlyDockerRegistriesAreServed(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	other := ociMirrorRegistry()
	other.Ecosystem = ecosystem.Terraform
	if rec := serveOCIHost(deps, other, ociGet("/v2/", "kurra_test")); rec.Code != http.StatusNotFound {
		t.Fatalf("terraform registry on the docker handler = %d, want 404", rec.Code)
	}
	rec := httptest.NewRecorder()
	NewOCIHostHandler(deps).ServeHTTP(rec, ociGet("/v2/", "kurra_test"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("no registry in the context = %d, want 404", rec.Code)
	}
}

func TestOCIHost_MirrorWithoutAUsableUpstreamIsAnError(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	reg := ociMirrorRegistry()
	reg.UpstreamURL = "not a url"
	if rec := serveOCIHost(deps, reg, ociGet("/v2/library/alpine/manifests/latest", "kurra_test")); rec.Code != http.StatusBadGateway {
		t.Fatalf("mirror without an upstream = %d, want 502", rec.Code)
	}
}

func TestOCIMirrorOfUsesTheUpstreamURL(t *testing.T) {
	m, ok := ociMirrorOf(registries.Registry{ID: "r1", UpstreamURL: "http://host.docker.internal:5001", UpstreamCredentialID: "c1"})
	if !ok || m.Host != "host.docker.internal:5001" || m.Scheme != "http" || m.RegistryID != "r1" || m.upstreamID != "r1" || m.CredentialID != "c1" {
		t.Fatalf("ociMirrorOf = %+v, %v", m, ok)
	}
	for _, bad := range []string{"", "registry-1.docker.io", "ftp://registry.example", "https://"} {
		if _, ok := ociMirrorOf(registries.Registry{UpstreamURL: bad}); ok {
			t.Errorf("ociMirrorOf(%q) accepted", bad)
		}
	}
}
