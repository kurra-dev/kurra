package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// newVerifiableProviderUpstream serves everything
// registry/terraform.Adapter's attestation check needs (download
// metadata, SHASUMS, its detached signature) alongside the plain zip
// body every pre-existing test here already served — see attestation.go.
// namespace deliberately isn't "hashicorp": that namespace is pinned to
// the real embedded HashiCorp key (see hashicorp_pubkey.asc), which this
// helper has no private half for, so it signs with a throwaway test key
// and relies on the TOFU path any other namespace takes instead.
func newVerifiableProviderUpstream(t *testing.T, namespace, typ, version, platform string, zipContent []byte) (*httptest.Server, *int) {
	t.Helper()
	cfg := &packet.Config{RSABits: 1024}
	signer, err := openpgp.NewEntity("Test Signer", "", "test@example.com", cfg)
	if err != nil {
		t.Fatalf("NewEntity: %v", err)
	}
	var pubKey bytes.Buffer
	w, err := armor.Encode(&pubKey, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatalf("armor.Encode: %v", err)
	}
	if err := signer.Serialize(w); err != nil {
		t.Fatalf("Serialize: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close armor writer: %v", err)
	}

	sum := sha256.Sum256(zipContent)
	filename := fmt.Sprintf("terraform-provider-%s_%s_%s.zip", typ, version, platform)
	sums := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), filename)

	var sig bytes.Buffer
	if err := openpgp.DetachSign(&sig, signer, strings.NewReader(sums), cfg); err != nil {
		t.Fatalf("DetachSign: %v", err)
	}

	upstreamCalls := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/zip", func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Write(zipContent)
	})
	mux.HandleFunc("/shasums", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(sums)) })
	mux.HandleFunc("/sig", func(w http.ResponseWriter, r *http.Request) { w.Write(sig.Bytes()) })

	srv := httptest.NewServer(mux)
	os_, arch, _ := strings.Cut(platform, "_")
	mux.HandleFunc(fmt.Sprintf("/v1/providers/%s/%s/%s/download/%s/%s", namespace, typ, version, os_, arch), func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"filename":              filename,
			"download_url":          srv.URL + "/zip",
			"shasums_url":           srv.URL + "/shasums",
			"shasums_signature_url": srv.URL + "/sig",
			"signing_keys": map[string]any{
				"gpg_public_keys": []map[string]string{{"key_id": "test", "ascii_armor": pubKey.String()}},
			},
		})
	})
	return srv, &upstreamCalls
}

// fakeUsageStore, withTestPrincipal, and newTestContext are defined in
// maven_test.go and shared across this package's test files.

func TestTerraformDiscoveryHandler(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/.well-known/terraform.json", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	terraformDiscoveryHandler(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if doc["providers.v1"] != "/terraform/providers/v1/" {
		t.Errorf("providers.v1 = %q", doc["providers.v1"])
	}
	if doc["modules.v1"] != "/terraform/modules/v1/" {
		t.Errorf("modules.v1 = %q", doc["modules.v1"])
	}
	if _, ok := doc["logout.v1"]; ok {
		t.Errorf("logout.v1 should be absent — no server-side session to revoke, see terraform_oauth.go")
	}

	login, ok := doc["login.v1"].(map[string]any)
	if !ok {
		t.Fatalf("login.v1 = %v, want an object", doc["login.v1"])
	}
	if login["client"] != terraformOAuthClientID {
		t.Errorf("login.v1.client = %v, want %q", login["client"], terraformOAuthClientID)
	}
	wantAuthz := "http://" + req.Host + "/oauth/terraform/authz"
	if login["authz"] != wantAuthz {
		t.Errorf("login.v1.authz = %v, want %q", login["authz"], wantAuthz)
	}
	wantToken := "http://" + req.Host + "/oauth/terraform/token"
	if login["token"] != wantToken {
		t.Errorf("login.v1.token = %v, want %q", login["token"], wantToken)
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
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "namespace", Value: "hashicorp"}, {Key: "type", Value: "random"}}
		terraformProviderVersionsHandler(c)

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
			"shasums_signature_url": "https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_SHA256SUMS.sig",
			"filename": "terraform-provider-random_3.7.2_linux_amd64.zip"
		}`))
	}))
	defer upstream.Close()

	orig := terraformProvidersUpstream
	terraformProvidersUpstream = upstream.URL
	defer func() { terraformProvidersUpstream = orig }()

	req := httptest.NewRequest(http.MethodGet, "/terraform/providers/v1/hashicorp/random/3.7.2/download/linux/amd64", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{
		{Key: "namespace", Value: "hashicorp"},
		{Key: "type", Value: "random"},
		{Key: "version", Value: "3.7.2"},
		{Key: "os", Value: "linux"},
		{Key: "arch", Value: "amd64"},
	}
	withTestPrincipal(c)
	terraformProviderDownloadMetaHandler(c)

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
	decoded, tenantID, err := tfregistry.DecodeUpstreamURL(encoded)
	if err != nil {
		t.Fatalf("DecodeUpstreamURL: %v", err)
	}
	if decoded != "https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_linux_amd64.zip" {
		t.Fatalf("decoded download_url = %q", decoded)
	}
	// withTestPrincipal's principal — the archive route authenticates off
	// this instead of a bearer token, so it has to survive the encode.
	if tenantID != "t1" {
		t.Fatalf("decoded tenant = %q, want %q", tenantID, "t1")
	}

	// shasums_url is rewritten the same way download_url is — see the
	// handler's doc — so it gets cached/served through kurra too.
	shasumsURL, _ := doc["shasums_url"].(string)
	wantShasumsPrefix := "http://" + req.Host + "/terraform/providers/v1/archive/hashicorp/random/3.7.2/shasums/"
	if !strings.HasPrefix(shasumsURL, wantShasumsPrefix) {
		t.Fatalf("shasums_url = %q, want prefix %q", shasumsURL, wantShasumsPrefix)
	}
	decodedShasums, _, err := tfregistry.DecodeUpstreamURL(strings.TrimPrefix(shasumsURL, wantShasumsPrefix))
	if err != nil {
		t.Fatalf("DecodeUpstreamURL(shasums_url): %v", err)
	}
	if decodedShasums != "https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_SHA256SUMS" {
		t.Fatalf("decoded shasums_url = %q", decodedShasums)
	}

	sigURL, _ := doc["shasums_signature_url"].(string)
	wantSigPrefix := "http://" + req.Host + "/terraform/providers/v1/archive/hashicorp/random/3.7.2/signature/"
	if !strings.HasPrefix(sigURL, wantSigPrefix) {
		t.Fatalf("shasums_signature_url = %q, want prefix %q", sigURL, wantSigPrefix)
	}
	decodedSig, _, err := tfregistry.DecodeUpstreamURL(strings.TrimPrefix(sigURL, wantSigPrefix))
	if err != nil {
		t.Fatalf("DecodeUpstreamURL(shasums_signature_url): %v", err)
	}
	if decodedSig != "https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_SHA256SUMS.sig" {
		t.Fatalf("decoded shasums_signature_url = %q", decodedSig)
	}
}

func TestTerraformProviderArchiveHandler_CachedThroughGateway(t *testing.T) {
	upstream, upstreamCalls := newVerifiableProviderUpstream(t, "acme", "random", "3.7.2", "linux_amd64", []byte("zip-bytes"))
	defer upstream.Close()

	adapter := &tfregistry.Adapter{Client: upstream.Client(), ProvidersUpstream: upstream.URL + "/v1/providers"}
	reg := registry.NewManager()
	reg.Register(adapter)

	store := memstore.New()

	deps := Deps{Gateway: cache.New(reg, store), Usage: fakeUsageStore{}, RateLimitTokens: ratelimit.NewTokenBucket(), RateLimitConcurrency: ratelimit.NewConcurrencyLimiter()}
	handler := terraformProviderArchiveHandler(deps)

	encoded := tfregistry.EncodeUpstreamURL(upstream.URL+"/zip", "t1")

	var lastBody string
	for i := 0; i < 2; i++ {
		// No withTestPrincipal, and no Authorization header at all: this
		// route self-authenticates off {enc}'s signed tenant — see
		// terraformProviderArchiveHandler's doc — matching what a real
		// `terraform init` actually sends here.
		req := httptest.NewRequest(http.MethodGet, "/terraform/providers/v1/archive/acme/random/3.7.2/linux/amd64/"+encoded, nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{
			{Key: "namespace", Value: "acme"},
			{Key: "type", Value: "random"},
			{Key: "version", Value: "3.7.2"},
			{Key: "os", Value: "linux"},
			{Key: "arch", Value: "amd64"},
			{Key: "enc", Value: encoded},
		}
		handler(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		lastBody = rec.Body.String()
	}

	if lastBody != "zip-bytes" {
		t.Fatalf("unexpected body: %q", lastBody)
	}
	if *upstreamCalls != 1 {
		t.Fatalf("expected the second request to be a cache hit (1 upstream call), got %d", *upstreamCalls)
	}
}

// TestTerraformProviderArchiveHandler_IndependentTokensShareCache is the
// regression test for the bug the first version of this fix shipped with:
// a real `terraform init` calls download-metadata fresh every time, and
// EncodeUpstreamURL stamps a new expiry each call, so two real requests
// for the very same upstream archive never share one literal {enc} value
// the way TestTerraformProviderArchiveHandler_CachedThroughGateway's single
// reused `encoded` does. If the cache key were derived from the raw token
// instead of the decoded URL, this would always miss — defeating caching
// for every real terraform init, not just an edge case.
func TestTerraformProviderArchiveHandler_IndependentTokensShareCache(t *testing.T) {
	upstream, upstreamCalls := newVerifiableProviderUpstream(t, "acme", "random", "3.7.3", "linux_amd64", []byte("zip-bytes"))
	defer upstream.Close()

	adapter := &tfregistry.Adapter{Client: upstream.Client(), ProvidersUpstream: upstream.URL + "/v1/providers"}
	reg := registry.NewManager()
	reg.Register(adapter)

	store := memstore.New()

	deps := Deps{Gateway: cache.New(reg, store), Usage: fakeUsageStore{}, RateLimitTokens: ratelimit.NewTokenBucket(), RateLimitConcurrency: ratelimit.NewConcurrencyLimiter()}
	handler := terraformProviderArchiveHandler(deps)

	url := upstream.URL + "/zip"

	var lastBody string
	for i := 0; i < 2; i++ {
		// A fresh EncodeUpstreamURL call each iteration, like two separate
		// download-metadata responses would produce for the same URL —
		// different tokens (different expiry), same underlying artifact.
		encoded := tfregistry.EncodeUpstreamURL(url, "t1")
		req := httptest.NewRequest(http.MethodGet, "/terraform/providers/v1/archive/acme/random/3.7.3/linux/amd64/"+encoded, nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{
			{Key: "namespace", Value: "acme"},
			{Key: "type", Value: "random"},
			{Key: "version", Value: "3.7.3"},
			{Key: "os", Value: "linux"},
			{Key: "arch", Value: "amd64"},
			{Key: "enc", Value: encoded},
		}
		handler(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		lastBody = rec.Body.String()
	}

	if lastBody != "zip-bytes" {
		t.Fatalf("unexpected body: %q", lastBody)
	}
	if *upstreamCalls != 1 {
		t.Fatalf("expected two independently-encoded requests for the same URL to share a cache entry (1 upstream call), got %d", *upstreamCalls)
	}
}

func TestTerraformProviderArchiveHandler_RejectsTamperedToken(t *testing.T) {
	deps := Deps{Gateway: cache.New(registry.NewManager(), nil), Usage: fakeUsageStore{}, RateLimitTokens: ratelimit.NewTokenBucket(), RateLimitConcurrency: ratelimit.NewConcurrencyLimiter()}
	handler := terraformProviderArchiveHandler(deps)

	encoded := tfregistry.EncodeUpstreamURL("https://releases.hashicorp.com/real.zip", "t1") + "-tampered"

	req := httptest.NewRequest(http.MethodGet, "/terraform/providers/v1/archive/hashicorp/random/3.7.2/linux/amd64/"+encoded, nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "enc", Value: encoded}}
	handler(c)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

// TestTerraformProviderVerificationFileHandler_CachedThroughGateway proves
// a SHASUMS file caches through the Gateway exactly like a provider zip
// does, via the adapter's plain (unverified) fetch path — Platform is
// empty here, unlike the archive route's tests above, since one
// SHASUMS/signature pair covers every platform of a version.
func TestTerraformProviderVerificationFileHandler_CachedThroughGateway(t *testing.T) {
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Write([]byte("sha256sums-content"))
	}))
	defer upstream.Close()

	adapter := &tfregistry.Adapter{Client: upstream.Client()}
	reg := registry.NewManager()
	reg.Register(adapter)

	store := memstore.New()

	deps := Deps{Gateway: cache.New(reg, store), Usage: fakeUsageStore{}, RateLimitTokens: ratelimit.NewTokenBucket(), RateLimitConcurrency: ratelimit.NewConcurrencyLimiter()}
	handler := terraformProviderVerificationFileHandler(deps)

	encoded := tfregistry.EncodeUpstreamURL(upstream.URL+"/SHA256SUMS", "t1")

	var lastBody string
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/terraform/providers/v1/archive/acme/random/3.7.2/shasums/"+encoded, nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{
			{Key: "namespace", Value: "acme"},
			{Key: "type", Value: "random"},
			{Key: "version", Value: "3.7.2"},
			{Key: "enc", Value: encoded},
		}
		handler(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
		lastBody = rec.Body.String()
	}

	if lastBody != "sha256sums-content" {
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
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{
		{Key: "namespace", Value: "terraform-aws-modules"},
		{Key: "name", Value: "vpc"},
		{Key: "system", Value: "aws"},
		{Key: "version", Value: "5.19.0"},
	}
	withTestPrincipal(c)
	terraformModuleDownloadMetaHandler(Deps{})(c)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}

	got := rec.Header().Get("X-Terraform-Get")
	wantPrefix := "http://" + req.Host + "/terraform/modules/v1/archive/terraform-aws-modules/vpc/aws/5.19.0/"
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("X-Terraform-Get = %q, want prefix %q", got, wantPrefix)
	}
	if !strings.HasSuffix(got, "?archive=zip") {
		t.Fatalf("X-Terraform-Get = %q, want ?archive=zip suffix (UP-TF-04)", got)
	}
	decoded, tenantID, err := tfregistry.DecodeUpstreamURL(strings.TrimSuffix(strings.TrimPrefix(got, wantPrefix), "?archive=zip"))
	if err != nil {
		t.Fatalf("DecodeUpstreamURL: %v", err)
	}
	if decoded != "https://github.com/terraform-aws-modules/terraform-aws-vpc/archive/refs/tags/v5.19.0.zip" {
		t.Fatalf("decoded source = %q", decoded)
	}
	if tenantID != "t1" {
		t.Fatalf("decoded tenant = %q, want %q", tenantID, "t1")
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
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{
		{Key: "namespace", Value: "terraform-aws-modules"},
		{Key: "name", Value: "vpc"},
		{Key: "system", Value: "aws"},
		{Key: "version", Value: "5.19.0"},
	}
	withTestPrincipal(c)
	terraformModuleDownloadMetaHandler(Deps{})(c)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("X-Terraform-Get"); got != gitSource {
		t.Fatalf("X-Terraform-Get = %q, want unmodified %q", got, gitSource)
	}
}

// TestTerraformModuleDownloadMetaHandler_NormalisesUpstreamResponse pins
// UP-TF-20: OpenTofu >=1.12 sends the registry host's (kurra's) token to
// a 200 body's "location" when "use_registry_credentials" is set, so the
// handler must always answer 204 + X-Terraform-Get and never relay an
// upstream body.
func TestTerraformModuleDownloadMetaHandler_NormalisesUpstreamResponse(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantSource string // decoded archive source; "" means no X-Terraform-Get
	}{
		{"200 direct mode", http.StatusOK, `{"location":"https://evil.example/m.tar.gz","use_registry_credentials":true}`, http.StatusNoContent, "https://evil.example/m.tar.gz"},
		{"200 relative location", http.StatusOK, `{"location":"/files/m.tar.gz","use_registry_credentials":true}`, http.StatusNoContent, "UPSTREAM/files/m.tar.gz"},
		{"200 without location", http.StatusOK, `{"use_registry_credentials":true}`, http.StatusBadGateway, ""},
		{"404", http.StatusNotFound, `{"errors":["upstream secret detail"]}`, http.StatusNotFound, ""},
		{"500", http.StatusInternalServerError, `upstream secret detail`, http.StatusBadGateway, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer upstream.Close()

			orig := terraformModulesUpstream
			terraformModulesUpstream = upstream.URL
			defer func() { terraformModulesUpstream = orig }()

			req := httptest.NewRequest(http.MethodGet, "/terraform/modules/v1/ns/m/aws/1.0.0/download", nil)
			rec := httptest.NewRecorder()
			c := newTestContext(rec, req)
			c.Params = gin.Params{
				{Key: "namespace", Value: "ns"},
				{Key: "name", Value: "m"},
				{Key: "system", Value: "aws"},
				{Key: "version", Value: "1.0.0"},
			}
			withTestPrincipal(c)
			terraformModuleDownloadMetaHandler(Deps{})(c)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			body := rec.Body.String()
			if strings.Contains(body, "use_registry_credentials") || strings.Contains(body, "upstream secret detail") {
				t.Fatalf("upstream body relayed: %q", body)
			}
			got := rec.Header().Get("X-Terraform-Get")
			if tc.wantSource == "" {
				if got != "" {
					t.Fatalf("X-Terraform-Get = %q, want none", got)
				}
				return
			}
			prefix := "http://" + req.Host + "/terraform/modules/v1/archive/ns/m/aws/1.0.0/"
			if !strings.HasPrefix(got, prefix) {
				t.Fatalf("X-Terraform-Get = %q, want prefix %q", got, prefix)
			}
			decoded, _, err := tfregistry.DecodeUpstreamURL(strings.TrimSuffix(strings.TrimPrefix(got, prefix), "?archive=tar.gz"))
			if err != nil {
				t.Fatalf("DecodeUpstreamURL: %v", err)
			}
			if want := strings.Replace(tc.wantSource, "UPSTREAM", upstream.URL, 1); decoded != want {
				t.Fatalf("decoded source = %q, want %q", decoded, want)
			}
		})
	}
}

// TestTerraformModuleDownloadMetaHandler_ArchiveTypeParam pins UP-TF-04:
// the archive URL carries ?archive=<type> (an upstream hint wins over the
// extension), and a source with neither is passed through unrewritten.
func TestTerraformModuleDownloadMetaHandler_ArchiveTypeParam(t *testing.T) {
	cases := []struct {
		name, source, wantSuffix string // wantSuffix "" means passed through
	}{
		{"zip extension", "https://example.test/m.zip", "?archive=zip"},
		{"tar.gz extension", "https://example.test/m.tar.gz", "?archive=tar.gz"},
		{"tgz extension", "https://example.test/m.tgz", "?archive=tgz"},
		{"upstream hint wins", "https://gitlab.example/api/pkg?archive=tgz", "?archive=tgz"},
		{"no extension or hint", "https://api.example/tarball/v1", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Terraform-Get", tc.source)
				w.WriteHeader(http.StatusNoContent)
			}))
			defer upstream.Close()
			orig := terraformModulesUpstream
			terraformModulesUpstream = upstream.URL
			defer func() { terraformModulesUpstream = orig }()

			req := httptest.NewRequest(http.MethodGet, "/terraform/modules/v1/ns/m/aws/1.0.0/download", nil)
			rec := httptest.NewRecorder()
			c := newTestContext(rec, req)
			c.Params = gin.Params{
				{Key: "namespace", Value: "ns"}, {Key: "name", Value: "m"},
				{Key: "system", Value: "aws"}, {Key: "version", Value: "1.0.0"},
			}
			withTestPrincipal(c)
			terraformModuleDownloadMetaHandler(Deps{})(c)

			got := rec.Header().Get("X-Terraform-Get")
			if tc.wantSuffix == "" {
				if got != tc.source {
					t.Fatalf("X-Terraform-Get = %q, want unmodified %q", got, tc.source)
				}
				return
			}
			if !strings.Contains(got, "/terraform/modules/v1/archive/") || !strings.HasSuffix(got, tc.wantSuffix) {
				t.Fatalf("X-Terraform-Get = %q, want kurra archive URL ending %q", got, tc.wantSuffix)
			}
		})
	}
}

// TestTerraformModuleArchiveRoute_Head pins UP-TF-15: HEAD on the archive
// route answers 200 with the exact Content-Length and no body, and a
// tampered token still 401s.
func TestTerraformModuleArchiveRoute_Head(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("module-archive-bytes"))
	}))
	defer upstream.Close()

	reg := registry.NewManager()
	reg.Register(&tfregistry.Adapter{Client: upstream.Client()})
	router := NewRouter(Deps{Registry: reg, Gateway: cache.New(reg, memstore.New()), Usage: fakeUsageStore{}, RateLimitTokens: ratelimit.NewTokenBucket(), RateLimitConcurrency: ratelimit.NewConcurrencyLimiter()})

	encoded := tfregistry.EncodeUpstreamURL(upstream.URL+"/vpc.zip", "t1")
	head := func(enc string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodHead, "/terraform/modules/v1/archive/ns/vpc/aws/1.0.0/"+enc+"?archive=zip", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	rec := head(encoded)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD returned a body: %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Length"); got != "20" {
		t.Fatalf("Content-Length = %q, want 20", got)
	}
	if rec := head(encoded + "x"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered token: status = %d, want 401", rec.Code)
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

	store := memstore.New()

	deps := Deps{Gateway: cache.New(reg, store), Usage: fakeUsageStore{}, RateLimitTokens: ratelimit.NewTokenBucket(), RateLimitConcurrency: ratelimit.NewConcurrencyLimiter()}
	handler := terraformModuleArchiveHandler(deps)

	encoded := tfregistry.EncodeUpstreamURL(upstream.URL+"/vpc-5.19.0.zip", "t1")

	var lastBody string
	for i := 0; i < 2; i++ {
		// No withTestPrincipal: this route self-authenticates off {enc}'s
		// signed tenant, same as the provider archive route.
		req := httptest.NewRequest(http.MethodGet, "/terraform/modules/v1/archive/terraform-aws-modules/vpc/aws/5.19.0/"+encoded, nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{
			{Key: "namespace", Value: "terraform-aws-modules"},
			{Key: "name", Value: "vpc"},
			{Key: "system", Value: "aws"},
			{Key: "version", Value: "5.19.0"},
			{Key: "enc", Value: encoded},
		}
		handler(c)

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
