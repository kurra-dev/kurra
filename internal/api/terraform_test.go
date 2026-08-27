package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/registry"
	tfregistry "github.com/therealgambo/cachegate/internal/registry/terraform"
	"github.com/therealgambo/cachegate/internal/storage/localfs"
)

// fakeUsageStore and withTestPrincipal are defined in maven_test.go and
// shared across this package's test files.

func TestTerraformDiscoveryHandler(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/.well-known/terraform.json", nil)
	rec := httptest.NewRecorder()
	terraformDiscoveryHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var doc map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if doc["providers.v1"] != "/terraform/providers/v1/" {
		t.Errorf("providers.v1 = %q", doc["providers.v1"])
	}
	if doc["modules.v1"] != "/terraform/modules/v1/" {
		t.Errorf("modules.v1 = %q", doc["modules.v1"])
	}
}

func TestTerraformProviderVersionsHandler_LiveProxied(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		if r.URL.Path != "/hashicorp/random/versions" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"versions":[{"version":"3.7.2","protocols":["5.0"],"platforms":[]}]}`))
	}))
	defer upstream.Close()

	orig := terraformProvidersUpstream
	terraformProvidersUpstream = upstream.URL
	defer func() { terraformProvidersUpstream = orig }()

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/terraform/providers/v1/hashicorp/random/versions", nil)
		req.SetPathValue("namespace", "hashicorp")
		req.SetPathValue("type", "random")
		rec := httptest.NewRecorder()
		terraformProviderVersionsHandler(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d", i, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"3.7.2"`) {
			t.Fatalf("request %d: unexpected body %q", i, rec.Body.String())
		}
	}
	if upstreamCalls != 2 {
		t.Fatalf("expected versions to be live-proxied every request, got %d upstream calls", upstreamCalls)
	}
}

func TestTerraformProviderDownloadMetaHandler_RewritesDownloadURL(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"download_url": "https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_linux_amd64.zip",
			"shasums_url": "https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_SHA256SUMS",
			"filename": "terraform-provider-random_3.7.2_linux_amd64.zip"
		}`))
	}))
	defer upstream.Close()

	orig := terraformProvidersUpstream
	terraformProvidersUpstream = upstream.URL
	defer func() { terraformProvidersUpstream = orig }()

	req := httptest.NewRequest(http.MethodGet, "/terraform/providers/v1/hashicorp/random/3.7.2/download/linux/amd64", nil)
	req.SetPathValue("namespace", "hashicorp")
	req.SetPathValue("type", "random")
	req.SetPathValue("version", "3.7.2")
	req.SetPathValue("os", "linux")
	req.SetPathValue("arch", "amd64")
	rec := httptest.NewRecorder()
	terraformProviderDownloadMetaHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	downloadURL, _ := doc["download_url"].(string)
	wantPrefix := "http://" + req.Host + "/terraform/providers/v1/archive/hashicorp/random/3.7.2/linux/amd64/"
	if !strings.HasPrefix(downloadURL, wantPrefix) {
		t.Fatalf("download_url = %q, want prefix %q", downloadURL, wantPrefix)
	}
	encoded := strings.TrimPrefix(downloadURL, wantPrefix)
	decoded, err := tfregistry.DecodeUpstreamURL(encoded)
	if err != nil {
		t.Fatalf("DecodeUpstreamURL: %v", err)
	}
	if decoded != "https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_linux_amd64.zip" {
		t.Fatalf("decoded download_url = %q", decoded)
	}

	// shasums_url is deliberately left untouched — see the handler's doc.
	if doc["shasums_url"] != "https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_SHA256SUMS" {
		t.Fatalf("shasums_url was unexpectedly modified: %v", doc["shasums_url"])
	}
}

func TestTerraformProviderArchiveHandler_CachedThroughGateway(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Write([]byte("zip-bytes"))
	}))
	defer upstream.Close()

	adapter := &tfregistry.Adapter{Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)

	store, err := localfs.New(t.TempDir())
	if err != nil {
		t.Fatalf("localfs.New: %v", err)
	}

	deps := Deps{Gateway: cache.New(reg, store), Usage: fakeUsageStore{}}
	handler := terraformProviderArchiveHandler(deps)

	encoded := tfregistry.EncodeUpstreamURL(upstream.URL + "/terraform-provider-random_3.7.2_linux_amd64.zip")

	var lastBody string
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/terraform/providers/v1/archive/hashicorp/random/3.7.2/linux/amd64/"+encoded, nil)
		req.SetPathValue("namespace", "hashicorp")
		req.SetPathValue("type", "random")
		req.SetPathValue("version", "3.7.2")
		req.SetPathValue("enc", encoded)
		req = withTestPrincipal(req)
		rec := httptest.NewRecorder()
		handler(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		lastBody = rec.Body.String()
	}

	if lastBody != "zip-bytes" {
		t.Fatalf("unexpected body: %q", lastBody)
	}
	if upstreamCalls != 1 {
		t.Fatalf("expected the second request to be a cache hit (1 upstream call), got %d", upstreamCalls)
	}
}

func TestTerraformIsCacheableModuleSource(t *testing.T) {
	cases := []struct {
		source string
		want   bool
	}{
		{"https://github.com/terraform-aws-modules/terraform-aws-vpc/archive/refs/tags/v5.19.0.zip", true},
		{"http://example.com/module.zip", true},
		{"git::https://github.com/terraform-aws-modules/terraform-aws-vpc?ref=v5.19.0", false},
		{"github.com/hashicorp/example", false}, // no scheme -> not a plain http(s) URL
		{"https://example.com/archive.zip//subdir", false},
		{"", false},
	}
	for _, c := range cases {
		if got := terraformIsCacheableModuleSource(c.source); got != c.want {
			t.Errorf("terraformIsCacheableModuleSource(%q) = %v, want %v", c.source, got, c.want)
		}
	}
}

func TestTerraformModuleDownloadMetaHandler_RewritesCacheableSource(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Terraform-Get", "https://github.com/terraform-aws-modules/terraform-aws-vpc/archive/refs/tags/v5.19.0.zip")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()

	orig := terraformModulesUpstream
	terraformModulesUpstream = upstream.URL
	defer func() { terraformModulesUpstream = orig }()

	req := httptest.NewRequest(http.MethodGet, "/terraform/modules/v1/terraform-aws-modules/vpc/aws/5.19.0/download", nil)
	req.SetPathValue("namespace", "terraform-aws-modules")
	req.SetPathValue("name", "vpc")
	req.SetPathValue("system", "aws")
	req.SetPathValue("version", "5.19.0")
	rec := httptest.NewRecorder()
	terraformModuleDownloadMetaHandler(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}

	got := rec.Header().Get("X-Terraform-Get")
	wantPrefix := "http://" + req.Host + "/terraform/modules/v1/archive/terraform-aws-modules/vpc/aws/5.19.0/"
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("X-Terraform-Get = %q, want prefix %q", got, wantPrefix)
	}
	decoded, err := tfregistry.DecodeUpstreamURL(strings.TrimPrefix(got, wantPrefix))
	if err != nil {
		t.Fatalf("DecodeUpstreamURL: %v", err)
	}
	if decoded != "https://github.com/terraform-aws-modules/terraform-aws-vpc/archive/refs/tags/v5.19.0.zip" {
		t.Fatalf("decoded source = %q", decoded)
	}
}

func TestTerraformModuleDownloadMetaHandler_PassesThroughNonCacheableSource(t *testing.T) {
	const gitSource = "git::https://github.com/terraform-aws-modules/terraform-aws-vpc?ref=v5.19.0"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Terraform-Get", gitSource)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()

	orig := terraformModulesUpstream
	terraformModulesUpstream = upstream.URL
	defer func() { terraformModulesUpstream = orig }()

	req := httptest.NewRequest(http.MethodGet, "/terraform/modules/v1/terraform-aws-modules/vpc/aws/5.19.0/download", nil)
	req.SetPathValue("namespace", "terraform-aws-modules")
	req.SetPathValue("name", "vpc")
	req.SetPathValue("system", "aws")
	req.SetPathValue("version", "5.19.0")
	rec := httptest.NewRecorder()
	terraformModuleDownloadMetaHandler(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("X-Terraform-Get"); got != gitSource {
		t.Fatalf("X-Terraform-Get = %q, want unmodified %q", got, gitSource)
	}
}

func TestTerraformModuleArchiveHandler_CachedThroughGateway(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Write([]byte("module-archive-bytes"))
	}))
	defer upstream.Close()

	adapter := &tfregistry.Adapter{Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)

	store, err := localfs.New(t.TempDir())
	if err != nil {
		t.Fatalf("localfs.New: %v", err)
	}

	deps := Deps{Gateway: cache.New(reg, store), Usage: fakeUsageStore{}}
	handler := terraformModuleArchiveHandler(deps)

	encoded := tfregistry.EncodeUpstreamURL(upstream.URL + "/vpc-5.19.0.zip")

	var lastBody string
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/terraform/modules/v1/archive/terraform-aws-modules/vpc/aws/5.19.0/"+encoded, nil)
		req.SetPathValue("namespace", "terraform-aws-modules")
		req.SetPathValue("name", "vpc")
		req.SetPathValue("system", "aws")
		req.SetPathValue("version", "5.19.0")
		req.SetPathValue("enc", encoded)
		req = withTestPrincipal(req)
		rec := httptest.NewRecorder()
		handler(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		lastBody = rec.Body.String()
	}

	if lastBody != "module-archive-bytes" {
		t.Fatalf("unexpected body: %q", lastBody)
	}
	if upstreamCalls != 1 {
		t.Fatalf("expected the second request to be a cache hit (1 upstream call), got %d", upstreamCalls)
	}
}
