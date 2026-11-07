package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// spyHosted records which hosted method a request reached and with what.
type spyHosted struct {
	mu    sync.Mutex
	calls []string
	reg   registries.Registry
	tok   tfregistry.HostedToken
}

func (s *spyHosted) record(c *gin.Context, reg registries.Registry, call string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call)
	s.reg = reg
	c.String(http.StatusOK, call)
}

func (s *spyHosted) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) == 0 {
		return ""
	}
	return s.calls[len(s.calls)-1]
}

func (s *spyHosted) ModuleVersions(c *gin.Context, reg registries.Registry, ns, name, system string) {
	s.record(c, reg, "module-versions "+ns+"/"+name+"/"+system)
}
func (s *spyHosted) ModuleDownload(c *gin.Context, reg registries.Registry, ns, name, system, version string) {
	s.record(c, reg, "module-download "+ns+"/"+name+"/"+system+"@"+version)
}
func (s *spyHosted) ModuleArchive(c *gin.Context, reg registries.Registry, tok tfregistry.HostedToken) {
	s.tok = tok
	s.record(c, reg, "module-archive")
}
func (s *spyHosted) ProviderVersions(c *gin.Context, reg registries.Registry, ns, typ string) {
	s.record(c, reg, "provider-versions "+ns+"/"+typ)
}
func (s *spyHosted) ProviderDownload(c *gin.Context, reg registries.Registry, ns, typ, version, os, arch string) {
	s.record(c, reg, "provider-download "+ns+"/"+typ+"@"+version+" "+os+"_"+arch)
}
func (s *spyHosted) ProviderArchive(c *gin.Context, reg registries.Registry, tok tfregistry.HostedToken) {
	s.tok = tok
	s.record(c, reg, "provider-archive")
}
func (s *spyHosted) ProviderFile(c *gin.Context, reg registries.Registry, tok tfregistry.HostedToken) {
	s.tok = tok
	s.record(c, reg, "provider-file "+tok.Kind)
}
func (s *spyHosted) ServeUnsupported(c *gin.Context, reg registries.Registry) {
	c.Header("Allow", "GET, HEAD")
	s.mu.Lock()
	s.calls = append(s.calls, "unsupported "+c.Request.Method)
	s.reg = reg
	s.mu.Unlock()
	c.AbortWithStatusJSON(http.StatusMethodNotAllowed, gin.H{"errors": []string{"read-only"}})
}

const (
	tfHostTenant  = "t1"
	tfOtherTenant = "t2"
	tfHostName    = "acme.registry.example.com"
)

func tfHostedRegistry() registries.Registry {
	return registries.Registry{
		ID: "r-hosted", TenantID: tfHostTenant, Ecosystem: ecosystem.Terraform, Kind: registries.KindHosted,
		Addressing: registries.AddressingHostname, Slug: "acme", Hostname: tfHostName, State: registries.StateActive,
	}
}

func tfMirrorRegistry() registries.Registry {
	r := tfHostedRegistry()
	r.ID, r.Kind, r.Slug, r.Hostname = "r-mirror", registries.KindMirror, "mirror", "mirror.registry.example.com"
	return r
}

func tfHostDeps(hosted TerraformHosted) Deps {
	return Deps{
		Tokens: &fakeTokenStore{tokens: map[string]auth.Principal{
			"kurra_t1": {TenantID: tfHostTenant, OrganizationID: "org1", UserID: "u1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			"kurra_t2": {TenantID: tfOtherTenant, OrganizationID: "org2", UserID: "u2", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		}},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		TerraformHosted:      hosted,
		BaseURL:              "https://console.example.com",
	}
}

// tfHostGet sends a request to the host handler as the host listener would:
// with the resolved registry in the request context.
func tfHostGet(h http.Handler, reg *registries.Registry, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if reg != nil {
		req.Host = reg.Hostname
		req = req.WithContext(registries.NewContext(req.Context(), *reg))
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestTerraformHost_DiscoveryPerRegistry(t *testing.T) {
	h := NewTerraformHostHandler(tfHostDeps(&spyHosted{}))
	reg := tfHostedRegistry()
	rec := tfHostGet(h, &reg, http.MethodGet, "/.well-known/terraform.json", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["providers.v1"] != "/terraform/providers/v1/" || doc["modules.v1"] != "/terraform/modules/v1/" {
		t.Fatalf("service URLs = %v / %v, want root-relative", doc["providers.v1"], doc["modules.v1"])
	}
	if _, ok := doc["logout.v1"]; ok {
		t.Error("logout.v1 should be absent: there is no server-side session to revoke")
	}
	login, ok := doc["login.v1"].(map[string]any)
	if !ok {
		t.Fatalf("login.v1 = %v, want an object", doc["login.v1"])
	}
	if login["client"] != terraformOAuthClientID+":"+tfHostName {
		t.Errorf("login client = %v, want the client id naming the registry host", login["client"])
	}
	if login["authz"] != "https://console.example.com/oauth/terraform/authz" || login["token"] != "https://console.example.com/oauth/terraform/token" {
		t.Errorf("login URLs = %v / %v, want the console's, not the registry host's", login["authz"], login["token"])
	}
}

// A registry reached on one of its other hosts advertises that host, so
// `terraform login` round-trips on the name the CLI was given.
func TestTerraformHost_DiscoveryNamesTheHostAskedFor(t *testing.T) {
	h := NewTerraformHostHandler(tfHostDeps(&spyHosted{}))
	reg := tfHostedRegistry()

	req := httptest.NewRequest(http.MethodGet, "/.well-known/terraform.json", nil)
	req.Host = "Modules.Acme.test:8443"
	req = req.WithContext(registries.NewContext(req.Context(), reg))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	login, _ := doc["login.v1"].(map[string]any)
	if login["client"] != terraformOAuthClientID+":modules.acme.test" {
		t.Errorf("login client = %v, want the host asked for", login["client"])
	}
}

func TestTerraformHost_DiscoveryWithoutConsoleURLHasNoLogin(t *testing.T) {
	deps := tfHostDeps(&spyHosted{})
	deps.BaseURL = ""
	reg := tfHostedRegistry()
	rec := tfHostGet(NewTerraformHostHandler(deps), &reg, http.MethodGet, "/.well-known/terraform.json", "")
	var doc map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &doc)
	if _, ok := doc["login.v1"]; ok {
		t.Fatalf("login.v1 advertised without a console URL to log in on: %v", doc["login.v1"])
	}
}

func TestTerraformHost_NoRegistryOrWrongEcosystemIs404(t *testing.T) {
	h := NewTerraformHostHandler(tfHostDeps(&spyHosted{}))
	if rec := tfHostGet(h, nil, http.MethodGet, "/.well-known/terraform.json", ""); rec.Code != http.StatusNotFound {
		t.Errorf("no registry: status = %d, want 404", rec.Code)
	}
	npm := tfHostedRegistry()
	npm.Ecosystem = ecosystem.NPM
	if rec := tfHostGet(h, &npm, http.MethodGet, "/.well-known/terraform.json", ""); rec.Code != http.StatusNotFound {
		t.Errorf("npm registry: status = %d, want 404", rec.Code)
	}
}

func TestTerraformHost_AuthAndTenant(t *testing.T) {
	spy := &spyHosted{}
	h := NewTerraformHostHandler(tfHostDeps(spy))
	reg := tfHostedRegistry()
	path := "/terraform/modules/v1/acme/vpc/aws/versions"

	if rec := tfHostGet(h, &reg, http.MethodGet, path, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: status = %d, want 401", rec.Code)
	}
	if rec := tfHostGet(h, &reg, http.MethodGet, path, "kurra_wrong"); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong token: status = %d, want 401", rec.Code)
	}
	rec := tfHostGet(h, &reg, http.MethodGet, path, "kurra_t2")
	if rec.Code != http.StatusForbidden {
		t.Errorf("token of another tenant: status = %d, want 403 (body %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"errors"`) {
		t.Errorf("403 body = %s, want the registry protocols' errors shape", rec.Body.String())
	}
	if spy.last() != "" {
		t.Fatalf("a refused request reached the hosted handler: %q", spy.last())
	}
	if rec := tfHostGet(h, &reg, http.MethodGet, path, "kurra_t1"); rec.Code != http.StatusOK || spy.last() != "module-versions acme/vpc/aws" {
		t.Errorf("owner token: status = %d, call = %q", rec.Code, spy.last())
	}
}

func TestTerraformHost_HostedRoutesReachHostedHandler(t *testing.T) {
	spy := &spyHosted{}
	h := NewTerraformHostHandler(tfHostDeps(spy))
	reg := tfHostedRegistry()
	cases := []struct{ path, want string }{
		{"/terraform/modules/v1/Acme/VPC/AWS/versions", "module-versions acme/vpc/aws"},
		{"/terraform/modules/v1/acme/vpc/aws/1.2.3/download", "module-download acme/vpc/aws@1.2.3"},
		{"/terraform/providers/v1/acme/random/versions", "provider-versions acme/random"},
		{"/terraform/providers/v1/acme/random/1.0.0/download/linux/amd64", "provider-download acme/random@1.0.0 linux_amd64"},
	}
	for _, tc := range cases {
		rec := tfHostGet(h, &reg, http.MethodGet, tc.path, "kurra_t1")
		if rec.Code != http.StatusOK || rec.Body.String() != tc.want {
			t.Errorf("%s: status = %d, body = %q, want %q", tc.path, rec.Code, rec.Body.String(), tc.want)
		}
	}
}

func TestTerraformHost_HostedWithoutHandlerIs404(t *testing.T) {
	h := NewTerraformHostHandler(tfHostDeps(nil))
	reg := tfHostedRegistry()
	for _, path := range []string{
		"/terraform/modules/v1/acme/vpc/aws/versions",
		"/terraform/providers/v1/acme/random/versions",
	} {
		if rec := tfHostGet(h, &reg, http.MethodGet, path, "kurra_t1"); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404 and no fall-through to an upstream", path, rec.Code)
		}
	}
}

// A hosted registry never reaches the registry.terraform.io mirror: a miss in
// the hosted handler is the answer.
func TestTerraformHost_HostedNeverReachesUpstream(t *testing.T) {
	var upstreamHits int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits++
		_, _ = w.Write([]byte(`{"modules":[]}`))
	}))
	defer upstream.Close()

	h := NewTerraformHostHandler(tfHostDeps(&missingHosted{}))
	reg := tfHostedRegistry()
	// Even a hosted registry that somehow carries an upstream URL never uses it.
	reg.UpstreamURL = upstream.URL
	for _, path := range []string{
		"/terraform/modules/v1/hashicorp/consul/aws/versions",
		"/terraform/modules/v1/hashicorp/consul/aws/1.0.0/download",
		"/terraform/providers/v1/hashicorp/random/versions",
		"/terraform/providers/v1/hashicorp/random/1.0.0/download/linux/amd64",
	} {
		if rec := tfHostGet(h, &reg, http.MethodGet, path, "kurra_t1"); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", path, rec.Code)
		}
	}
	if upstreamHits != 0 {
		t.Fatalf("a hosted registry made %d upstream requests, want none", upstreamHits)
	}
}

// missingHosted is a hosted handler with nothing published.
type missingHosted struct{ spyHosted }

func (m *missingHosted) ModuleVersions(c *gin.Context, _ registries.Registry, _, _, _ string) {
	c.AbortWithStatus(http.StatusNotFound)
}
func (m *missingHosted) ModuleDownload(c *gin.Context, _ registries.Registry, _, _, _, _ string) {
	c.AbortWithStatus(http.StatusNotFound)
}
func (m *missingHosted) ProviderVersions(c *gin.Context, _ registries.Registry, _, _ string) {
	c.AbortWithStatus(http.StatusNotFound)
}
func (m *missingHosted) ProviderDownload(c *gin.Context, _ registries.Registry, _, _, _, _, _ string) {
	c.AbortWithStatus(http.StatusNotFound)
}

// The tenant rule applies to a mirror as it does to a hosted registry, before
// anything is fetched.
func TestTerraformHost_MirrorNeedsTheOwnersToken(t *testing.T) {
	spy := &spyHosted{}
	h := NewTerraformHostHandler(tfHostDeps(spy))
	mirror := tfMirrorRegistry()
	for _, path := range []string{
		"/terraform/modules/v1/hashicorp/consul/aws/versions",
		"/terraform/providers/v1/hashicorp/random/versions",
	} {
		if rec := tfHostGet(h, &mirror, http.MethodGet, path, "kurra_t2"); rec.Code != http.StatusForbidden {
			t.Errorf("%s with another tenant's token: status = %d, want 403", path, rec.Code)
		}
		if rec := tfHostGet(h, &mirror, http.MethodGet, path, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with no token: status = %d, want 401", path, rec.Code)
		}
	}
	if spy.last() != "" {
		t.Fatalf("a mirror request reached the hosted handler: %q", spy.last())
	}
}

func hostedTokenFor(reg registries.Registry, tenant string, mutate func(*tfregistry.HostedToken)) string {
	tok := tfregistry.HostedToken{
		Kind: tfregistry.HostedModule, RegistryID: reg.ID, Namespace: "acme", Name: "vpc", System: "aws", VersionKey: "1.0.0",
	}
	if mutate != nil {
		mutate(&tok)
	}
	return tfregistry.EncodeHostedToken(tok, tenant, "org1")
}

func TestTerraformHost_HostedArchiveTokenChecks(t *testing.T) {
	spy := &spyHosted{}
	h := NewTerraformHostHandler(tfHostDeps(spy))
	reg := tfHostedRegistry()
	other := tfHostedRegistry()
	other.ID = "r-other"
	archive := func(tok string) string { return "/terraform/modules/v1/archive/acme/vpc/aws/1.0.0/" + tok }

	// The token is the whole authentication: no Authorization header.
	if rec := tfHostGet(h, &reg, http.MethodGet, archive(hostedTokenFor(reg, tfHostTenant, nil)), ""); rec.Code != http.StatusOK || spy.last() != "module-archive" {
		t.Fatalf("valid token: status = %d, call = %q", rec.Code, spy.last())
	}
	if spy.tok.Namespace != "acme" || spy.tok.VersionKey != "1.0.0" {
		t.Fatalf("hosted handler got token %+v, want the decoded one", spy.tok)
	}
	if rec := tfHostGet(h, &reg, http.MethodHead, archive(hostedTokenFor(reg, tfHostTenant, nil)), ""); rec.Code != http.StatusOK {
		t.Errorf("HEAD with a valid token: status = %d, want 200", rec.Code)
	}

	spy.calls = nil
	bad := map[string]string{
		"garbage":                   archive("not-a-token"),
		"issued for another host":   archive(hostedTokenFor(other, tfHostTenant, nil)),
		"issued for another tenant": archive(hostedTokenFor(reg, tfOtherTenant, nil)),
		"mirror token": archive(tfregistry.EncodeMirrorURL(tfregistry.MirrorTarget{
			Kind: tfregistry.MirrorModule, RegistryID: reg.ID, Namespace: "acme", Name: "vpc", System: "aws", Version: "1.0.0",
		}, "https://example.com/m.tar.gz", tfHostTenant, "org1")),
		"wrong kind":             archive(hostedTokenFor(reg, tfHostTenant, func(t *tfregistry.HostedToken) { t.Kind = tfregistry.HostedProviderZip })),
		"other namespace in URL": "/terraform/modules/v1/archive/evil/vpc/aws/1.0.0/" + hostedTokenFor(reg, tfHostTenant, nil),
		"other module in URL":    "/terraform/modules/v1/archive/acme/other/aws/1.0.0/" + hostedTokenFor(reg, tfHostTenant, nil),
		"other version in URL":   "/terraform/modules/v1/archive/acme/vpc/aws/2.0.0/" + hostedTokenFor(reg, tfHostTenant, nil),
	}
	for name, path := range bad {
		if rec := tfHostGet(h, &reg, http.MethodGet, path, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, rec.Code)
		}
	}
	if spy.last() != "" {
		t.Fatalf("a refused download reached the hosted handler: %q", spy.last())
	}
}

func TestTerraformHost_HostedProviderDownloadsNeedMatchingTokens(t *testing.T) {
	spy := &spyHosted{}
	h := NewTerraformHostHandler(tfHostDeps(spy))
	reg := tfHostedRegistry()
	tok := func(kind string) string {
		return hostedTokenFor(reg, tfHostTenant, func(t *tfregistry.HostedToken) {
			t.Kind, t.Name, t.System, t.OS, t.Arch = kind, "random", "", "", ""
			if kind == tfregistry.HostedProviderZip {
				t.OS, t.Arch = "linux", "amd64"
			}
		})
	}
	base := "/terraform/providers/v1/archive/acme/random/1.0.0"
	for path, want := range map[string]string{
		base + "/linux/amd64/" + tok(tfregistry.HostedProviderZip): "provider-archive",
		base + "/shasums/" + tok(tfregistry.HostedProviderShasum):  "provider-file " + tfregistry.HostedProviderShasum,
		base + "/signature/" + tok(tfregistry.HostedProviderSig):   "provider-file " + tfregistry.HostedProviderSig,
	} {
		if rec := tfHostGet(h, &reg, http.MethodGet, path, ""); rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("%s: status = %d, body = %q, want %q", path, rec.Code, rec.Body.String(), want)
		}
	}
	// A zip token does not unlock the SHA256SUMS route, nor another platform.
	spy.calls = nil
	for _, path := range []string{
		base + "/shasums/" + tok(tfregistry.HostedProviderZip),
		base + "/linux/arm64/" + tok(tfregistry.HostedProviderZip),
		base + "/windows/amd64/" + tok(tfregistry.HostedProviderZip),
		"/terraform/providers/v1/archive/acme/other/1.0.0/linux/amd64/" + tok(tfregistry.HostedProviderZip),
	} {
		if rec := tfHostGet(h, &reg, http.MethodGet, path, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", path, rec.Code)
		}
	}
	if spy.last() != "" {
		t.Fatalf("a refused download reached the hosted handler: %q", spy.last())
	}
}

func TestTerraformClientID(t *testing.T) {
	if got := terraformClientIDFor(""); got != terraformOAuthClientID {
		t.Errorf("no host: %q", got)
	}
	host, ok := terraformClientHost(terraformClientIDFor(tfHostName))
	if !ok || host != tfHostName {
		t.Errorf("round trip = %q, %v", host, ok)
	}
	if h, ok := terraformClientHost(terraformOAuthClientID); !ok || h != "" {
		t.Errorf("bare client id = %q, %v", h, ok)
	}
	for _, bad := range []string{"", "other", terraformOAuthClientID + ":", terraformOAuthClientID + ":UPPER.example.com", terraformOAuthClientID + ":a/b", terraformOAuthClientID + "x"} {
		if _, ok := terraformClientHost(bad); ok {
			t.Errorf("%q accepted as a client id", bad)
		}
	}
}

func TestTerraformAuthorize_RegistryLogin(t *testing.T) {
	store := newFakeRegistryStore()
	ctx := context.Background()
	hosted, err := store.Create(ctx, registries.Registry{TenantID: tfHostTenant, Ecosystem: ecosystem.Terraform, Kind: registries.KindHosted, Slug: "acme", DisplayName: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	npm, err := store.Create(ctx, registries.Registry{TenantID: tfHostTenant, Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, Slug: "corp", DisplayName: "corp"})
	if err != nil {
		t.Fatal(err)
	}
	deps := Deps{RegistryResolver: registries.NewResolver(store, registries.WithResolverTTL(0))}
	_, challenge := terraformOAuthPKCE()

	authorize := func(clientID string, principal auth.Principal) (int, string) {
		t.Helper()
		body := `{"redirect_uri":"http://localhost:10000/callback","state":"s","client_id":"` + clientID + `","code_challenge":"` + challenge + `","code_challenge_method":"S256"}`
		req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/authorize", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Set(principalContextKey, principal)
		callHandler(c, terraformAuthorizeHandler(deps))
		return rec.Code, rec.Body.String()
	}
	member := auth.Principal{TenantID: tfHostTenant, UserID: "u1", Role: tenancy.RolePublisher, Permissions: keys(rbac.PermissionTerraformPull, rbac.PermissionTokensSelf)}

	if code, body := authorize(terraformClientIDFor(hosted.Hostname), member); code != http.StatusOK {
		t.Errorf("member of the registry's tenant: status = %d, body = %s", code, body)
	}
	if code, _ := authorize(terraformClientIDFor(hosted.Hostname), auth.Principal{TenantID: tfOtherTenant, UserID: "u2", Role: tenancy.RolePublisher, Permissions: keys(rbac.PermissionTerraformPull, rbac.PermissionTokensSelf)}); code != http.StatusForbidden {
		t.Errorf("member of another tenant: status = %d, want 403", code)
	}
	if code, _ := authorize(terraformClientIDFor("nobody.registry.example.com"), member); code != http.StatusNotFound {
		t.Errorf("unknown registry host: status = %d, want 404", code)
	}
	if code, _ := authorize(terraformClientIDFor(npm.Slug+".registry.example.com"), member); code != http.StatusNotFound {
		t.Errorf("a host that is not a Terraform registry: status = %d, want 404", code)
	}
	if code, _ := authorize(terraformOAuthClientID, member); code != http.StatusOK {
		t.Errorf("the bare client id (console login) must keep working: status = %d", code)
	}
}

func TestTerraformToken_RegistryBoundCodeNeedsItsClientID(t *testing.T) {
	verifier, challenge := terraformOAuthPKCE()
	clientID := terraformClientIDFor(tfHostName)
	code := signTerraformOAuthCode(terraformOAuthCode{
		TenantID: tfHostTenant, Role: string(tenancy.RolePublisher), UserID: "u1",
		RedirectURI: "http://localhost:10000/callback", ClientID: clientID, CodeChallenge: challenge,
		ExpiresAt: time.Now().Add(time.Minute),
	})
	exchange := func(client string) int {
		form := "grant_type=authorization_code&code=" + code + "&redirect_uri=http%3A%2F%2Flocalhost%3A10000%2Fcallback&client_id=" + client + "&code_verifier=" + verifier
		req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/token", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		callHandler(c, terraformTokenHandler(Deps{Tokens: newFakeTokenStore()}))
		return rec.Code
	}
	if got := exchange(terraformOAuthClientID); got != http.StatusBadRequest {
		t.Errorf("exchange with the bare client id: status = %d, want 400", got)
	}
	if got := exchange(terraformClientIDFor("other.registry.example.com")); got != http.StatusBadRequest {
		t.Errorf("exchange with another registry's client id: status = %d, want 400", got)
	}
}
