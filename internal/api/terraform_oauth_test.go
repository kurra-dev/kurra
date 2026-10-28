package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/oauthcode"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeTokenStore is a minimal in-memory auth.TokenStore for exercising
// the token-exchange step without a database — CreateToken is what
// terraformTokenHandler calls to mint the CLI's final token;
// VerifyToken lets a test round-trip-check what came out of it.
type fakeTokenStore struct {
	tokens map[string]auth.Principal // plaintext -> principal
	// scoped are the tokens minted through CreateScopedToken, in order.
	scoped []auth.Token
}

func newFakeTokenStore() *fakeTokenStore {
	return &fakeTokenStore{tokens: map[string]auth.Principal{}}
}

func (f *fakeTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	plaintext := "kurra_minted_" + tenantID + "_" + name
	f.tokens[plaintext] = auth.Principal{TenantID: tenantID, Role: role, UserID: createdBy}
	return auth.Token{ID: "tok_1", TenantID: tenantID, Name: name, Role: role, Plaintext: plaintext, CreatedAt: time.Now()}, nil
}

// CreateScopedToken records the scope on the principal VerifyToken returns, so
// a test can read back what a login minted.
func (f *fakeTokenStore) CreateScopedToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt *time.Time, scope auth.TokenScope) (auth.Token, error) {
	plaintext := "kurra_minted_" + tenantID + "_" + name
	ids := map[string]struct{}{}
	for _, id := range scope.RegistryIDs {
		ids[id] = struct{}{}
	}
	perms := map[string]struct{}{}
	for _, p := range scope.Permissions {
		perms[p] = struct{}{}
	}
	f.tokens[plaintext] = auth.Principal{TenantID: tenantID, Role: role, UserID: createdBy, TokenPermissions: perms, RegistryScope: scope.RegistryScope, RegistryIDs: ids}
	tok := auth.Token{ID: "tok_1", TenantID: tenantID, Name: name, Role: role, Plaintext: plaintext, CreatedAt: time.Now(), ExpiresAt: expiresAt, Scope: scope}
	f.scoped = append(f.scoped, tok)
	return tok, nil
}

func (f *fakeTokenStore) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	p, ok := f.tokens[plaintext]
	if !ok {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return p, nil
}

func (f *fakeTokenStore) RevokeToken(ctx context.Context, tenantID, id string) error {
	return nil
}

func (f *fakeTokenStore) ListTokens(ctx context.Context, tenantID string, filter auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{}, nil
}

// terraformOAuthPKCE returns a fresh (verifier, S256 challenge) pair, the
// same shape a real Terraform/OpenTofu CLI generates per RFC 7636.
func terraformOAuthPKCE() (verifier, challenge string) {
	verifier = "test-code-verifier-that-is-long-enough-1234567890"
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

func terraformOAuthAuthzQuery(challenge string) url.Values {
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {terraformOAuthClientID},
		"redirect_uri":          {"http://localhost:10000/callback"},
		"state":                 {"xyz-state"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
}

func TestTerraformAuthzHandler_RedirectsIntoWebConsole(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	req := httptest.NewRequest(http.MethodGet, "/oauth/terraform/authz?"+terraformOAuthAuthzQuery(challenge).Encode(), nil)
	rec := httptest.NewRecorder()
	callHandler(newTestContext(rec, req), terraformAuthzHandler)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302 (redirect into the web console)", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse Location: %v", err)
	}
	if loc.Path != "/dashboard/terraform-authorize" {
		t.Fatalf("redirect path = %q, want /dashboard/terraform-authorize", loc.Path)
	}
	q := loc.Query()
	if q.Get("state") != "xyz-state" {
		t.Errorf("redirect did not echo state: %q", q.Get("state"))
	}
	if q.Get("client_id") != terraformOAuthClientID {
		t.Errorf("redirect did not echo client_id: %q", q.Get("client_id"))
	}
	if q.Get("redirect_uri") != "http://localhost:10000/callback" {
		t.Errorf("redirect did not echo redirect_uri: %q", q.Get("redirect_uri"))
	}
	if q.Get("code_challenge") != challenge || q.Get("code_challenge_method") != "S256" {
		t.Errorf("redirect did not echo PKCE fields: %q / %q", q.Get("code_challenge"), q.Get("code_challenge_method"))
	}
}

// The approval page lives in the web console at /dashboard/terraform-authorize
// and a bad request is refused with 400 and never redirected.
func TestTerraformAuthzHandler_BadRequestIsNeverRedirected(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	q := terraformOAuthAuthzQuery(challenge)
	q.Set("redirect_uri", "http://evil.example.com:10000/callback")
	req := httptest.NewRequest(http.MethodGet, "/oauth/terraform/authz?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	callHandler(newTestContext(rec, req), terraformAuthzHandler)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Fatalf("a refused request was redirected to %q", loc)
	}
}

func TestTerraformAuthzHandler_RejectsMissingPKCE(t *testing.T) {
	q := terraformOAuthAuthzQuery("")
	q.Del("code_challenge")
	req := httptest.NewRequest(http.MethodGet, "/oauth/terraform/authz?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	terraformAuthzHandler(newTestContext(rec, req))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (PKCE is mandatory)", rec.Code)
	}
}

func TestTerraformAuthzHandler_RejectsNonLoopbackRedirect(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	q := terraformOAuthAuthzQuery(challenge)
	q.Set("redirect_uri", "http://evil.example.com:10000/callback")
	req := httptest.NewRequest(http.MethodGet, "/oauth/terraform/authz?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	terraformAuthzHandler(newTestContext(rec, req))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (redirect_uri must be loopback)", rec.Code)
	}
}

func TestTerraformAuthzHandler_RejectsOutOfRangePort(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	q := terraformOAuthAuthzQuery(challenge)
	q.Set("redirect_uri", "http://localhost:9999/callback") // below terraformOAuthPortLow
	req := httptest.NewRequest(http.MethodGet, "/oauth/terraform/authz?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	terraformAuthzHandler(newTestContext(rec, req))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (port outside advertised range)", rec.Code)
	}
}

// terraformAuthorizeMintCode drives terraformAuthorizeHandler directly —
// principal set on the context the same way withAdminAuth would have,
// same convention every other handler test in this package uses (see
// e.g. admin_test.go's TestRevokeUserSessionsHandler: the session-
// cookie/CSRF-header resolution withAdminAuth performs ahead of the
// handler in production isn't re-tested here). Returns the authorization
// code minted for the redirect — the shared setup every token-exchange
// test in this file builds on.
func terraformAuthorizeMintCode(t *testing.T, principal auth.Principal, challenge string) (code, redirectURI string) {
	t.Helper()
	rec := terraformAuthorizeRaw(t, Deps{}, principal, challenge, nil)
	return terraformCodeFrom(t, rec)
}

// terraformAuthorizeRaw posts an approval for the CLI's own client with extra
// body fields and returns the response. A principal with no permissions set
// gets the terraform pull and tokens self permissions, as a signed-in publisher holds.
func terraformAuthorizeRaw(t *testing.T, deps Deps, principal auth.Principal, challenge string, extra map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	if principal.Permissions == nil {
		principal.Permissions = keys(rbac.PermissionTerraformPull, rbac.PermissionTokensSelf)
	}
	fields := map[string]any{
		"redirect_uri":          "http://localhost:10000/callback",
		"state":                 "xyz-state",
		"client_id":             terraformOAuthClientID,
		"code_challenge":        challenge,
		"code_challenge_method": "S256",
	}
	maps.Copy(fields, extra)
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal request body: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/authorize", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Set(principalContextKey, principal)
	callHandler(c, terraformAuthorizeHandler(deps))
	return rec
}

func terraformCodeFrom(t *testing.T, rec *httptest.ResponseRecorder) (code, redirectURI string) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("authorize status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		RedirectURI string `json:"redirect_uri"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal authorize response: %v", err)
	}
	loc, err := url.Parse(resp.RedirectURI)
	if err != nil {
		t.Fatalf("parse redirect_uri: %v", err)
	}
	if loc.Query().Get("state") != "xyz-state" {
		t.Fatalf("redirect state = %q, want echoed xyz-state", loc.Query().Get("state"))
	}
	return loc.Query().Get("code"), "http://localhost:10000/callback"
}

func TestTerraformAuthorizeHandler_MintsCodeForCallerPrincipal(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	principal := auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, UserID: "u1"}

	code, _ := terraformAuthorizeMintCode(t, principal, challenge)

	decoded, err := parseTerraformOAuthCode(code)
	if err != nil {
		t.Fatalf("parse issued code: %v", err)
	}
	if decoded.TenantID != "t1" || decoded.UserID != "u1" || decoded.Role != string(tenancy.RoleAdmin) {
		t.Fatalf("code principal = %+v, want the caller's tenant/role/user", decoded)
	}
}

func TestTerraformAuthorizeHandler_RejectsInvalidPKCE(t *testing.T) {
	body, _ := json.Marshal(map[string]string{
		"redirect_uri":          "http://localhost:10000/callback",
		"state":                 "xyz-state",
		"client_id":             terraformOAuthClientID,
		"code_challenge":        "too-short",
		"code_challenge_method": "S256",
	})
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/authorize", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})
	callHandler(c, terraformAuthorizeHandler(Deps{}))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (PKCE is mandatory)", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), CodeValidationError) {
		t.Errorf("body did not surface %s: %s", CodeValidationError, rec.Body.String())
	}
}

func TestTerraformAuthorizeHandler_RejectsMalformedJSON(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/authorize", strings.NewReader("not json"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})
	callHandler(c, terraformAuthorizeHandler(Deps{}))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (malformed body)", rec.Code)
	}
}

func TestTerraformAuthorizeHandler_RefusesAnOversizedBody(t *testing.T) {
	body := `{"redirect_uri":"` + strings.Repeat("a", DefaultJSONBodyLimit) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/authorize", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})
	callHandler(c, terraformAuthorizeHandler(Deps{}))

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %.200s)", rec.Code, rec.Body.String())
	}
}

// The token endpoint speaks RFC 6749, which has no 413: an oversized form is
// the same invalid_request as any other unreadable form.
func TestTerraformTokenHandler_RefusesAnOversizedForm(t *testing.T) {
	form := "grant_type=authorization_code&code=" + strings.Repeat("a", 64<<10)
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/token", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	terraformTokenHandler(Deps{Tokens: newFakeTokenStore()})(newTestContext(rec, req))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body: %.200s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"error":"invalid_request"`) {
		t.Fatalf("body = %.200s, want the RFC 6749 invalid_request error", rec.Body.String())
	}
}

func TestTerraformOAuthExchange_EndToEnd(t *testing.T) {
	tokens := newFakeTokenStore()

	verifier, challenge := terraformOAuthPKCE()
	principal := auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin, UserID: "u1"}
	code, redirectURI := terraformAuthorizeMintCode(t, principal, challenge)

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {terraformOAuthClientID},
		"code_verifier": {verifier},
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	terraformTokenHandler(Deps{Tokens: tokens})(newTestContext(rec, req))

	if rec.Code != http.StatusOK {
		t.Fatalf("token status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if resp["token_type"] != "bearer" {
		t.Errorf("token_type = %q, want bearer", resp["token_type"])
	}
	if resp["access_token"] == "" {
		t.Fatal("access_token empty")
	}

	// The minted token is real: it verifies to the same tenant/role
	// as the principal that authorized it.
	minted, err := tokens.VerifyToken(context.Background(), resp["access_token"])
	if err != nil {
		t.Fatalf("VerifyToken(minted): %v", err)
	}
	if minted.TenantID != "t1" || minted.Role != tenancy.RoleAdmin {
		t.Fatalf("minted principal = %+v, want tenant=t1 role=admin", minted)
	}
}

func TestTerraformTokenHandler_RejectsReplayedCode(t *testing.T) {
	tokens := newFakeTokenStore()

	verifier, challenge := terraformOAuthPKCE()
	principal := auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, UserID: "u1"}
	code, redirectURI := terraformAuthorizeMintCode(t, principal, challenge)

	exchange := func() int {
		form := url.Values{
			"grant_type":    {"authorization_code"},
			"code":          {code},
			"redirect_uri":  {redirectURI},
			"client_id":     {terraformOAuthClientID},
			"code_verifier": {verifier},
		}
		req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		terraformTokenHandler(Deps{Tokens: tokens})(newTestContext(rec, req))
		return rec.Code
	}

	if got := exchange(); got != http.StatusOK {
		t.Fatalf("first exchange status = %d, want 200", got)
	}
	if got := exchange(); got != http.StatusBadRequest {
		t.Fatalf("replayed exchange status = %d, want 400", got)
	}
}

type failingCodeStore struct{}

func (failingCodeStore) Consume(context.Context, string, time.Time) (bool, error) {
	return false, errors.New("store down")
}

func terraformExchangeStatus(deps Deps, code, redirectURI, verifier string) int {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {terraformOAuthClientID},
		"code_verifier": {verifier},
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	terraformTokenHandler(deps)(newTestContext(rec, req))
	return rec.Code
}

func TestTerraformTokenHandler_CodeRedeemsOnceAcrossReplicas(t *testing.T) {
	shared := oauthcode.NewMemory()
	replicaA := Deps{Tokens: newFakeTokenStore(), OAuthCodes: shared}
	replicaB := Deps{Tokens: newFakeTokenStore(), OAuthCodes: shared}

	verifier, challenge := terraformOAuthPKCE()
	principal := auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, UserID: "u1"}
	code, redirectURI := terraformAuthorizeMintCode(t, principal, challenge)

	if got := terraformExchangeStatus(replicaA, code, redirectURI, verifier); got != http.StatusOK {
		t.Fatalf("first replica status = %d, want 200", got)
	}
	if got := terraformExchangeStatus(replicaB, code, redirectURI, verifier); got != http.StatusBadRequest {
		t.Fatalf("second replica status = %d, want 400", got)
	}
}

func TestTerraformTokenHandler_FailsClosedWhenCodeStoreErrors(t *testing.T) {
	verifier, challenge := terraformOAuthPKCE()
	principal := auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, UserID: "u1"}
	code, redirectURI := terraformAuthorizeMintCode(t, principal, challenge)

	deps := Deps{Tokens: newFakeTokenStore(), OAuthCodes: failingCodeStore{}}
	if got := terraformExchangeStatus(deps, code, redirectURI, verifier); got != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", got)
	}
}

func TestTerraformTokenHandler_RejectsWrongVerifier(t *testing.T) {
	tokens := newFakeTokenStore()

	_, challenge := terraformOAuthPKCE()
	principal := auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, UserID: "u1"}
	code, redirectURI := terraformAuthorizeMintCode(t, principal, challenge)

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {terraformOAuthClientID},
		"code_verifier": {"totally-the-wrong-verifier"},
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	terraformTokenHandler(Deps{Tokens: tokens})(newTestContext(rec, req))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (PKCE verifier mismatch)", rec.Code)
	}
}

func TestTerraformTokenHandler_RejectsRedirectURIMismatch(t *testing.T) {
	tokens := newFakeTokenStore()

	verifier, challenge := terraformOAuthPKCE()
	principal := auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, UserID: "u1"}
	code, _ := terraformAuthorizeMintCode(t, principal, challenge)

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {"http://localhost:10001/callback"}, // different port than the authz request used
		"client_id":     {terraformOAuthClientID},
		"code_verifier": {verifier},
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	terraformTokenHandler(Deps{Tokens: tokens})(newTestContext(rec, req))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (redirect_uri mismatch)", rec.Code)
	}
}

func TestTerraformTokenHandler_RejectsTamperedCode(t *testing.T) {
	tokens := newFakeTokenStore()
	verifier, _ := terraformOAuthPKCE()

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {"not-a-real-signed-code"},
		"redirect_uri":  {"http://localhost:10000/callback"},
		"client_id":     {terraformOAuthClientID},
		"code_verifier": {verifier},
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	terraformTokenHandler(Deps{Tokens: tokens})(newTestContext(rec, req))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (forged code)", rec.Code)
	}
}

func TestTerraformTokenHandler_RejectsUnsupportedGrantType(t *testing.T) {
	tokens := newFakeTokenStore()
	form := url.Values{"grant_type": {"password"}}
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	terraformTokenHandler(Deps{Tokens: tokens})(newTestContext(rec, req))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp["error"] != "unsupported_grant_type" {
		t.Errorf("error = %q, want unsupported_grant_type", resp["error"])
	}
}

func TestParseTerraformOAuthCode_RejectsExpired(t *testing.T) {
	code := signTerraformOAuthCode(terraformOAuthCode{
		TenantID:      "t1",
		RedirectURI:   "http://localhost:10000/callback",
		ClientID:      terraformOAuthClientID,
		CodeChallenge: "abc",
		ExpiresAt:     time.Now().Add(-time.Minute),
	})
	if _, err := parseTerraformOAuthCode(code); err == nil {
		t.Fatal("expected expired code to be rejected")
	}
}

func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}
