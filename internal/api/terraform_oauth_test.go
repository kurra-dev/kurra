package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeTokenStore is a minimal in-memory auth.TokenStore for exercising the
// login flow without a database — VerifyToken only ever needs to resolve
// the one fixture token these tests paste into the authz form.
type fakeTokenStore struct {
	tokens map[string]auth.Principal // plaintext -> principal
}

func newFakeTokenStore() *fakeTokenStore {
	return &fakeTokenStore{tokens: map[string]auth.Principal{}}
}

func (f *fakeTokenStore) CreateToken(ctx context.Context, tenantID, projectID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	plaintext := "cg_minted_" + tenantID + "_" + name
	f.tokens[plaintext] = auth.Principal{TenantID: tenantID, ProjectID: projectID, Role: role, UserID: createdBy}
	return auth.Token{ID: "tok_1", TenantID: tenantID, ProjectID: projectID, Name: name, Role: role, Plaintext: plaintext, CreatedAt: time.Now()}, nil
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

func (f *fakeTokenStore) ListTokens(ctx context.Context, tenantID string) ([]auth.Token, error) {
	return nil, nil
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

func TestTerraformAuthzHandler_RendersFormForValidRequest(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	req := httptest.NewRequest(http.MethodGet, "/oauth/terraform/authz?"+terraformOAuthAuthzQuery(challenge).Encode(), nil)
	rec := httptest.NewRecorder()
	terraformAuthzHandler(newTestContext(rec, req))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `name="token"`) {
		t.Errorf("form missing token input: %s", body)
	}
	if !strings.Contains(body, `value="xyz-state"`) {
		t.Errorf("form did not echo state: %s", body)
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

// terraformOAuthFixtureToken is the existing kurra token every test
// below pastes into the authz form to stand in for the human-auth step —
// see terraformOAuthApprove.
const terraformOAuthFixtureToken = "cg_existing_admin_token" //nolint:gosec // test fixture, not a real credential

// terraformOAuthApprove drives the authz-approve step and returns the
// authorization code minted for the redirect — the shared setup every
// token-endpoint test in this file builds on. tokens must already know
// terraformOAuthFixtureToken (see this file's tests for the principal each
// one assigns it).
func terraformOAuthApprove(t *testing.T, tokens *fakeTokenStore, challenge string) (code, redirectURI string) {
	t.Helper()
	form := terraformOAuthAuthzQuery(challenge)
	form.Set("token", terraformOAuthFixtureToken)

	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/authz", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	callHandler(newTestContext(rec, req), terraformAuthzApproveHandler(Deps{Tokens: tokens}))

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("approve status = %d, body = %s", rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse Location: %v", err)
	}
	if loc.Query().Get("state") != "xyz-state" {
		t.Fatalf("redirect state = %q, want echoed xyz-state", loc.Query().Get("state"))
	}
	return loc.Query().Get("code"), "http://localhost:10000/callback"
}

func TestTerraformAuthzApproveHandler_RejectsUnknownToken(t *testing.T) {
	tokens := newFakeTokenStore()
	_, challenge := terraformOAuthPKCE()
	form := terraformOAuthAuthzQuery(challenge)
	form.Set("token", "cg_not_a_real_token")

	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/authz", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	callHandler(newTestContext(rec, req), terraformAuthzApproveHandler(Deps{Tokens: tokens}))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (re-render form with an error)", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "wasn&#39;t recognized") && !strings.Contains(rec.Body.String(), "wasn't recognized") {
		t.Errorf("form did not surface an error for a bad token: %s", rec.Body.String())
	}
}

func TestTerraformOAuthExchange_EndToEnd(t *testing.T) {
	tokens := newFakeTokenStore()
	tokens.tokens[terraformOAuthFixtureToken] = auth.Principal{TenantID: "t1", ProjectID: "p1", Role: tenancy.RoleAdmin, UserID: "u1"}

	verifier, challenge := terraformOAuthPKCE()
	code, redirectURI := terraformOAuthApprove(t, tokens, challenge)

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
	if resp["token_type"] != "bearer" {
		t.Errorf("token_type = %q, want bearer", resp["token_type"])
	}
	if resp["access_token"] == "" {
		t.Fatal("access_token empty")
	}

	// The minted token is real: it verifies to the same tenant/project/role
	// as the token pasted into the authz form.
	minted, err := tokens.VerifyToken(context.Background(), resp["access_token"])
	if err != nil {
		t.Fatalf("VerifyToken(minted): %v", err)
	}
	if minted.TenantID != "t1" || minted.ProjectID != "p1" || minted.Role != tenancy.RoleAdmin {
		t.Fatalf("minted principal = %+v, want tenant=t1 project=p1 role=admin", minted)
	}
}

func TestTerraformTokenHandler_RejectsReplayedCode(t *testing.T) {
	tokens := newFakeTokenStore()
	tokens.tokens[terraformOAuthFixtureToken] = auth.Principal{TenantID: "t1", ProjectID: "p1", Role: tenancy.RoleMember, UserID: "u1"}

	verifier, challenge := terraformOAuthPKCE()
	code, redirectURI := terraformOAuthApprove(t, tokens, challenge)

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

func TestTerraformTokenHandler_RejectsWrongVerifier(t *testing.T) {
	tokens := newFakeTokenStore()
	tokens.tokens[terraformOAuthFixtureToken] = auth.Principal{TenantID: "t1", ProjectID: "p1", Role: tenancy.RoleMember, UserID: "u1"}

	_, challenge := terraformOAuthPKCE()
	code, redirectURI := terraformOAuthApprove(t, tokens, challenge)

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
	tokens.tokens[terraformOAuthFixtureToken] = auth.Principal{TenantID: "t1", ProjectID: "p1", Role: tenancy.RoleMember, UserID: "u1"}

	verifier, challenge := terraformOAuthPKCE()
	code, _ := terraformOAuthApprove(t, tokens, challenge)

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
