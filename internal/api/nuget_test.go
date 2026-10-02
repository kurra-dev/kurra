package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/registry"
	nugetreg "github.com/kurra-dev/kurra/internal/registry/nuget"
)

func TestNugetIndexHandler_LiveProxiedAndRewritten(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Write([]byte(`{"resources":[{"@id":"https://api.nuget.org/v3-flatcontainer/","@type":"PackageBaseAddress/3.0.0"}]}`))
	}))
	defer upstream.Close()

	adapter := &nugetreg.Adapter{IndexUpstream: upstream.URL, Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)

	deps := Deps{Registry: reg, Gateway: cache.New(reg, nil), Usage: fakeUsageStore{}}
	handler := nugetIndexHandler(deps)

	for i := range 2 {
		req := httptest.NewRequest(http.MethodGet, "/nuget/v3/index.json", nil)
		req.Host = "kurra.example"
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		withTestPrincipal(c)
		callHandler(c, handler)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"@id":"http://kurra.example/nuget/v3-flatcontainer/"`) {
			t.Fatalf("request %d: PackageBaseAddress not rewritten: %s", i, rec.Body.String())
		}
	}

	if upstreamCalls != 2 {
		t.Fatalf("expected the service index to be live-proxied on every request, got %d upstream calls", upstreamCalls)
	}
}

// TestNugetIndexHandler_RewriteFailureIs502 checks that a service index
// kurra can't rewrite is a 502, never the raw upstream body
// (UP-NUGET-06): its resource @ids would send dotnet straight upstream.
func TestNugetIndexHandler_RewriteFailureIs502(t *testing.T) {
	for name, body := range map[string]string{
		"html":          `<html><a href="https://api.nuget.org/v3-flatcontainer/">nuget</a></html>`,
		"truncated":     `{"resources":[{"@id":"https://api.nuget.org/v3-flatcontainer/","@type":"PackageBaseAddress/3.0.0"}`,
		"no resources":  `{"version":"3.0.0","@id":"https://api.nuget.org/v3/index.json"}`,
		"resources map": `{"resources":{"@id":"https://api.nuget.org/v3-flatcontainer/"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(body))
			}))
			defer upstream.Close()

			adapter := &nugetreg.Adapter{IndexUpstream: upstream.URL, Client: upstream.Client()}
			reg := registry.NewManager()
			reg.Register(adapter)
			deps := Deps{Registry: reg, Gateway: cache.New(reg, nil), Usage: fakeUsageStore{}}

			rec := httptest.NewRecorder()
			c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/nuget/v3/index.json", nil))
			withTestPrincipal(c)
			callHandler(c, nugetIndexHandler(deps))

			if rec.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502; body = %q", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "api.nuget.org") {
				t.Fatalf("response leaked the upstream URL: %s", rec.Body.String())
			}
		})
	}
}

// TestNugetIndexHandler_PublishResources pins UP-NUGET-02: dotnet sends
// X-NuGet-ApiKey (the kurra token) to whatever PackagePublish/
// SymbolPackagePublish @id the index advertises, so neither may name
// nuget.org.
func TestNugetIndexHandler_PublishResources(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"resources":[` +
			`{"@id":"https://api.nuget.org/v3-flatcontainer/","@type":"PackageBaseAddress/3.0.0"},` +
			`{"@id":"https://www.nuget.org/api/v2/package","@type":"PackagePublish/2.0.0"},` +
			`{"@id":"https://www.nuget.org/api/v2/symbolpackage","@type":"SymbolPackagePublish/4.9.0"}]}`))
	}))
	defer upstream.Close()

	adapter := &nugetreg.Adapter{IndexUpstream: upstream.URL, Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)

	for _, tc := range []struct {
		name        string
		publish     NuGetPublishExtension
		wantPublish bool
	}{
		{"mirror only", nil, false},
		{"publish configured", fakeNuGetPublishExtension{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := Deps{Registry: reg, Gateway: cache.New(reg, nil), Usage: fakeUsageStore{}, NuGetPublish: tc.publish}
			req := httptest.NewRequest(http.MethodGet, "/nuget/v3/index.json", nil)
			req.Host = "kurra.example"
			rec := httptest.NewRecorder()
			c := newTestContext(rec, req)
			withTestPrincipal(c)
			callHandler(c, nugetIndexHandler(deps))

			body := rec.Body.String()
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %q", rec.Code, body)
			}
			if strings.Contains(body, "nuget.org") {
				t.Fatalf("index still advertises a nuget.org endpoint: %s", body)
			}
			if strings.Contains(body, "SymbolPackagePublish") {
				t.Fatalf("SymbolPackagePublish should be dropped: %s", body)
			}
			hasPublish := strings.Contains(body, `"@id":"http://kurra.example/nuget/v3/push"`)
			if hasPublish != tc.wantPublish {
				t.Fatalf("kurra push resource present = %v, want %v: %s", hasPublish, tc.wantPublish, body)
			}
		})
	}
}

// TestNugetIndexHandler_DropsRepositorySignatures pins UP-NUGET-05: the
// RepositorySignatures resources make .NET treat every package as
// repository-signed and fail restore with NU3004.
func TestNugetIndexHandler_DropsRepositorySignatures(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"resources":[` +
			`{"@id":"https://api.nuget.org/v3-flatcontainer/","@type":"PackageBaseAddress/3.0.0"},` +
			`{"@id":"https://api.nuget.org/v3-index/repository-signatures/4.7.0/index.json","@type":"RepositorySignatures/4.7.0"},` +
			`{"@id":"https://api.nuget.org/v3-index/repository-signatures/5.0.0/index.json","@type":"RepositorySignatures/5.0.0"}]}`))
	}))
	defer upstream.Close()

	reg := registry.NewManager()
	reg.Register(&nugetreg.Adapter{IndexUpstream: upstream.URL, Client: upstream.Client()})
	deps := Deps{Registry: reg, Gateway: cache.New(reg, nil), Usage: fakeUsageStore{}}
	req := httptest.NewRequest(http.MethodGet, "/nuget/v3/index.json", nil)
	req.Host = "kurra.example"
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	withTestPrincipal(c)
	callHandler(c, nugetIndexHandler(deps))

	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", rec.Code, body)
	}
	if strings.Contains(body, "RepositorySignatures") {
		t.Fatalf("RepositorySignatures should be dropped: %s", body)
	}
	if !strings.Contains(body, "PackageBaseAddress/3.0.0") {
		t.Fatalf("PackageBaseAddress was dropped too: %s", body)
	}
}

type fakeNuGetPublishExtension struct{}

func (fakeNuGetPublishExtension) ServeVersions(*gin.Context, auth.Principal, string) bool {
	return false
}
func (fakeNuGetPublishExtension) ServePackageFile(*gin.Context, auth.Principal, string, string, string) bool {
	return false
}
func (fakeNuGetPublishExtension) HandlePush(*gin.Context)   {}
func (fakeNuGetPublishExtension) HandleDelete(*gin.Context) {}

func TestNugetVersionsHandler_LiveProxiedAndLowercased(t *testing.T) {
	var upstreamCalls int
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		gotPath = r.URL.Path
		w.Write([]byte(`{"versions":["13.0.3"]}`))
	}))
	defer upstream.Close()

	adapter := &nugetreg.Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)

	deps := Deps{Registry: reg, Gateway: cache.New(reg, nil), Usage: fakeUsageStore{}}
	handler := nugetVersionsHandler(deps)

	for i := range 2 {
		req := httptest.NewRequest(http.MethodGet, "/nuget/v3-flatcontainer/Newtonsoft.Json/index.json", nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "id", Value: "Newtonsoft.Json"}}
		withTestPrincipal(c)
		callHandler(c, handler)

		if rec.Code != http.StatusOK || rec.Body.String() != `{"versions":["13.0.3"]}` {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
	}

	if gotPath != "/newtonsoft.json/index.json" {
		t.Fatalf("upstream path = %q, want lowercased /newtonsoft.json/index.json", gotPath)
	}
	if upstreamCalls != 2 {
		t.Fatalf("expected the version list to be live-proxied on every request, got %d upstream calls", upstreamCalls)
	}
}

func TestNugetVersionsHandler_UsesConfiguredCredential(t *testing.T) {
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte(`{"versions":[]}`))
	}))
	defer upstream.Close()

	adapter := &nugetreg.Adapter{Upstream: upstream.URL, Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := cache.New(reg, nil)
	creds := newFakeCredentialStore()
	creds.set("t1", "nuget", "", credential.Resolved{Credential: credential.Credential{Scheme: "bearer"}, Secret: "nuget-token"})
	gw.Credentials = creds

	deps := Deps{Registry: reg, Gateway: gw, Usage: fakeUsageStore{}}
	handler := nugetVersionsHandler(deps)

	req := httptest.NewRequest(http.MethodGet, "/nuget/v3-flatcontainer/newtonsoft.json/index.json", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "id", Value: "newtonsoft.json"}}
	withTestPrincipal(c)
	callHandler(c, handler)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if gotAuth != "Bearer nuget-token" {
		t.Fatalf("expected the configured credential to be attached, got Authorization = %q", gotAuth)
	}
}
