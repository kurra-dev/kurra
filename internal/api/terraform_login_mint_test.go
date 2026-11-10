package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// terraformApprove posts a login approval as principal with the audit logger on
// the request, as the router's engine-level middleware puts it.
func terraformApprove(t *testing.T, deps Deps, principal auth.Principal, challenge string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"redirect_uri":          "http://localhost:10000/callback",
		"state":                 "xyz-state",
		"client_id":             terraformOAuthClientID,
		"code_challenge":        challenge,
		"code_challenge_method": "S256",
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/authorize", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Set(principalContextKey, principal)
	if deps.Audit != nil {
		c.Set(auditLoggerContextKey, deps.Audit)
	}
	callHandler(c, terraformAuthorizeHandler(deps))
	return rec
}

// A narrow token, such as a CI pull token, cannot approve a login: the token it
// would mint could outlive it.
func TestTerraformLogin_BearerWithoutTokensWriteCannotApprove(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	logger, store := newRecordingAudit()
	tokens := newFakeTokenStore()
	deps := lifetimeDeps(tokens, nil, nil)
	deps.Audit = logger

	ci := terraformMember()
	ci.TokenID = "tok-ci"
	ci.Permissions = keys(rbac.PermissionTerraformPull, rbac.PermissionTokensSelf)

	rec := terraformApprove(t, deps, ci, challenge)
	if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodeForbidden {
		t.Fatalf("status = %d body %s, want 403 forbidden", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "code=") {
		t.Fatal("a code was minted")
	}
	if len(tokens.scoped) != 0 {
		t.Fatalf("minted %d tokens", len(tokens.scoped))
	}
	events := eventsOf(store, audit.ActionTokenCreateRefused)
	if len(events) != 1 || events[0].Metadata["reason"] != "tokens_write_required" || events[0].Metadata["token_id"] != "tok-ci" {
		t.Fatalf("events = %+v, want one refusal naming tokens_write_required and the token", events)
	}

	// The same token holding the tokens write permission may approve.
	ci.Permissions = keys(rbac.PermissionTerraformPull, rbac.PermissionTokensSelf, rbac.PermissionTokensWrite)
	if rec := terraformApprove(t, deps, ci, challenge); rec.Code != http.StatusOK {
		t.Fatalf("with %s: status = %d body %s, want 200", rbac.PermissionTokensWrite, rec.Code, rec.Body)
	}
}

// A principal with no user is refused, as it is on POST /me/tokens.
func TestTerraformLogin_UnattributedPrincipalCannotApprove(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	logger, store := newRecordingAudit()
	deps := lifetimeDeps(newFakeTokenStore(), nil, nil)
	deps.Audit = logger

	p := terraformMember()
	p.UserID = ""
	rec := terraformApprove(t, deps, p, challenge)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d body %s, want 403", rec.Code, rec.Body)
	}
	events := eventsOf(store, audit.ActionTokenCreateRefused)
	if len(events) != 1 || events[0].Metadata["reason"] != "unattributed_principal" {
		t.Fatalf("events = %+v, want one refusal naming unattributed_principal", events)
	}
}

// A session user approves, and the exchange that mints the token is audited.
func TestTerraformLogin_MintIsAudited(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	logger, store := newRecordingAudit()
	tokens := newFakeTokenStore()
	deps := lifetimeDeps(tokens, nil, nil)
	deps.Audit = logger

	rec := terraformApprove(t, deps, terraformMember(), challenge)
	code, _ := terraformCodeFrom(t, rec)
	if ex := terraformExchange(t, deps, code, terraformOAuthClientID); ex.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body %s", ex.Code, ex.Body)
	}
	if len(tokens.scoped) != 1 {
		t.Fatalf("minted %d tokens, want 1", len(tokens.scoped))
	}
	if got := len(eventsOf(store, audit.ActionTokenCreateRefused)); got != 0 {
		t.Fatalf("a successful login recorded %d refusals", got)
	}
	events := eventsOf(store, audit.ActionTokenCreate)
	if len(events) != 1 {
		t.Fatalf("recorded %d token.create events, want 1", len(events))
	}
	e := events[0]
	if e.Actor != "u1" || e.TenantID != "t1" {
		t.Fatalf("event actor/tenant = %q/%q, want u1/t1", e.Actor, e.TenantID)
	}
	m := e.Metadata
	if m["name"] != "terraform login" || m["via"] != "terraform_login" || m["registry_scope"] != "all" ||
		m["expires_at"] == nil || m["ip"] == nil || e.Detail != "" ||
		!reflect.DeepEqual(m["permissions"], []any{string(rbac.PermissionTerraformPull)}) {
		t.Errorf("metadata = %+v", m)
	}
	if _, ok := m["plaintext"]; ok {
		t.Error("metadata carries the token plaintext")
	}
}

// A ceiling tightened between approval and exchange caps the token instead of
// failing the exchange or exceeding the ceiling.
func TestTerraformLogin_ExchangeCapsToTheCurrentCeiling(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	ceiling := map[string]any{tenancy.TokenMaxLifetimeDaysKey: 30.0}

	for name, extra := range map[string]map[string]any{
		"a long lifetime": {"expires_in_days": 365},
		"never expires":   {"never_expires": true},
	} {
		t.Run(name, func(t *testing.T) {
			rec := terraformAuthorizeRaw(t, lifetimeDeps(newFakeTokenStore(), nil, nil), terraformMember(), challenge, extra)
			code, _ := terraformCodeFrom(t, rec)

			tokens := newFakeTokenStore()
			if ex := terraformExchange(t, lifetimeDeps(tokens, ceiling, nil), code, terraformOAuthClientID); ex.Code != http.StatusOK {
				t.Fatalf("exchange status = %d body %s", ex.Code, ex.Body)
			}
			got := tokens.scoped[0].ExpiresAt
			if got == nil || time.Until(*got) > 30*24*time.Hour {
				t.Fatalf("expires_at = %v, want within the 30 day ceiling", got)
			}
		})
	}
}

// A code for no user is not exchangeable.
func TestTerraformLogin_ExchangeRefusesAnUnattributedCode(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	tokens := newFakeTokenStore()
	code := signTerraformOAuthCode(terraformOAuthCode{
		TenantID: "t1", Role: string(tenancy.RolePublisher),
		RedirectURI: "http://localhost:10000/callback", ClientID: terraformOAuthClientID,
		CodeChallenge: challenge, ExpiresAt: time.Now().Add(time.Minute),
	})
	if ex := terraformExchange(t, lifetimeDeps(tokens, nil, nil), code, terraformOAuthClientID); ex.Code != http.StatusBadRequest {
		t.Fatalf("exchange status = %d body %s, want 400", ex.Code, ex.Body)
	}
	if len(tokens.scoped) != 0 {
		t.Fatal("a token was minted")
	}
}
