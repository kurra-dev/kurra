package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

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
