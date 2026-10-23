package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// terraformExchange trades code for a token the way the CLI does.
func terraformExchange(t *testing.T, deps Deps, code, clientID string) *httptest.ResponseRecorder {
	t.Helper()
	verifier, _ := terraformOAuthPKCE()
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {"http://localhost:10000/callback"},
		"client_id":     {clientID},
		"code_verifier": {verifier},
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/terraform/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	terraformTokenHandler(deps)(newTestContext(rec, req))
	return rec
}

func terraformMember() auth.Principal {
	return auth.Principal{TenantID: "t1", OrganizationID: "o1", UserID: "u1", Role: tenancy.RolePublisher, Permissions: keys(rbac.PermissionTerraformPull, rbac.PermissionOCIPull, rbac.PermissionTokensSelf)}
}

// A Terraform login holds the terraform pull permission and nothing the user may also hold.
func TestTerraformLogin_MintsAPullOnlyToken(t *testing.T) {
	tokens := newFakeTokenStore()
	deps := lifetimeDeps(tokens, nil, nil)
	_, challenge := terraformOAuthPKCE()

	rec := terraformAuthorizeRaw(t, deps, terraformMember(), challenge, nil)
	code, _ := terraformCodeFrom(t, rec)
	if rec := terraformExchange(t, deps, code, terraformOAuthClientID); rec.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body %s", rec.Code, rec.Body)
	}

	if len(tokens.scoped) != 1 {
		t.Fatalf("minted %d scoped tokens, want 1", len(tokens.scoped))
	}
	got := tokens.scoped[0]
	if len(got.Scope.Permissions) != 1 || got.Scope.Permissions[0] != string(rbac.PermissionTerraformPull) {
		t.Fatalf("permissions = %v, want only %s (the user also holds %s)", got.Scope.Permissions, rbac.PermissionTerraformPull, rbac.PermissionOCIPull)
	}
	if got.Scope.RegistryScope != auth.RegistryScopeAll {
		t.Fatalf("registry scope = %q, want all for a console login", got.Scope.RegistryScope)
	}
	if got.ExpiresAt == nil || time.Until(*got.ExpiresAt) < 89*24*time.Hour || time.Until(*got.ExpiresAt) > 90*24*time.Hour {
		t.Fatalf("expires_at = %v, want about 90 days out", got.ExpiresAt)
	}
}

func TestTerraformLogin_RefusedWithoutTheTerraformPullPermission(t *testing.T) {
	tokens := newFakeTokenStore()
	_, challenge := terraformOAuthPKCE()
	noPull := auth.Principal{TenantID: "t1", UserID: "u1", Permissions: keys(rbac.PermissionOCIPull, rbac.PermissionTokensSelf)}

	rec := terraformAuthorizeRaw(t, lifetimeDeps(tokens, nil, nil), noPull, challenge, nil)
	if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodePermissionEscalation {
		t.Fatalf("status = %d body %s, want 403 permission_escalation", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "code=") {
		t.Fatal("a code was minted")
	}
}

func TestTerraformLogin_Lifetime(t *testing.T) {
	_, challenge := terraformOAuthPKCE()
	ceiling := func(days float64) map[string]any { return map[string]any{tenancy.TokenMaxLifetimeDaysKey: days} }

	mint := func(deps Deps, tokens *fakeTokenStore, extra map[string]any) (auth.Token, *httptest.ResponseRecorder) {
		rec := terraformAuthorizeRaw(t, deps, terraformMember(), challenge, extra)
		if rec.Code != http.StatusOK {
			return auth.Token{}, rec
		}
		code, _ := terraformCodeFrom(t, rec)
		if ex := terraformExchange(t, deps, code, terraformOAuthClientID); ex.Code != http.StatusOK {
			t.Fatalf("exchange status = %d body %s", ex.Code, ex.Body)
		}
		return tokens.scoped[len(tokens.scoped)-1], rec
	}
	daysOut := func(tok auth.Token) int {
		if tok.ExpiresAt == nil {
			return -1
		}
		return int(time.Until(*tok.ExpiresAt).Round(time.Hour) / (24 * time.Hour))
	}

	t.Run("a chosen lifetime", func(t *testing.T) {
		tokens := newFakeTokenStore()
		tok, _ := mint(lifetimeDeps(tokens, nil, nil), tokens, map[string]any{"expires_in_days": 7})
		if got := daysOut(tok); got != 7 {
			t.Fatalf("expires in %d days, want 7", got)
		}
	})
	t.Run("a ceiling below 90 is the default", func(t *testing.T) {
		tokens := newFakeTokenStore()
		tok, _ := mint(lifetimeDeps(tokens, nil, ceiling(14)), tokens, nil)
		if got := daysOut(tok); got != 14 {
			t.Fatalf("expires in %d days, want 14", got)
		}
	})
	t.Run("above the ceiling is refused at approval, with no code", func(t *testing.T) {
		tokens := newFakeTokenStore()
		_, rec := mint(lifetimeDeps(tokens, nil, ceiling(30)), tokens, map[string]any{"expires_in_days": 31})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d body %s, want 422", rec.Code, rec.Body)
		}
	})
	t.Run("never_expires with no ceiling", func(t *testing.T) {
		tokens := newFakeTokenStore()
		tok, _ := mint(lifetimeDeps(tokens, nil, nil), tokens, map[string]any{"never_expires": true})
		if tok.ExpiresAt != nil {
			t.Fatalf("expires_at = %v, want none", tok.ExpiresAt)
		}
	})
	t.Run("never_expires under a ceiling is refused", func(t *testing.T) {
		tokens := newFakeTokenStore()
		_, rec := mint(lifetimeDeps(tokens, nil, ceiling(30)), tokens, map[string]any{"never_expires": true})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d body %s, want 422", rec.Code, rec.Body)
		}
	})
}

// A login for a registry's own hostname yields a token for that registry only.
func TestTerraformLogin_RegistryHostIsLimitedToThatRegistry(t *testing.T) {
	store := newFakeRegistryStore()
	reg, err := store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Terraform, Kind: registries.KindHosted, Slug: "acme", DisplayName: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	tokens := newFakeTokenStore()
	deps := lifetimeDeps(tokens, nil, nil)
	deps.RegistryResolver = registries.NewResolver(store, registries.WithResolverTTL(0))
	clientID := terraformClientIDFor(reg.Hostname)
	_, challenge := terraformOAuthPKCE()
	login := func(extra map[string]any) *httptest.ResponseRecorder {
		extra["client_id"] = clientID
		return terraformAuthorizeRaw(t, deps, terraformMember(), challenge, extra)
	}

	rec := login(map[string]any{})
	code, _ := terraformCodeFrom(t, rec)
	if ex := terraformExchange(t, deps, code, clientID); ex.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body %s", ex.Code, ex.Body)
	}
	got := tokens.scoped[0].Scope
	if got.RegistryScope != auth.RegistryScopeSelected || len(got.RegistryIDs) != 1 || got.RegistryIDs[0] != reg.ID {
		t.Fatalf("scope = %+v, want limited to %s", got, reg.ID)
	}

	if rec := login(map[string]any{"registry_ids": []string{reg.ID}}); rec.Code != http.StatusOK {
		t.Fatalf("naming the same registry: status = %d body %s", rec.Code, rec.Body)
	}
	if rec := login(map[string]any{"registry_ids": []string{"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("naming another registry: status = %d body %s, want 422", rec.Code, rec.Body)
	}

	limited := terraformMember()
	limited.RegistryScope = auth.RegistryScopeSelected
	limited.RegistryIDs = idSet("some-other-registry")
	if rec := terraformAuthorizeRaw(t, deps, limited, challenge, map[string]any{"client_id": clientID}); rec.Code != http.StatusForbidden {
		t.Fatalf("a caller limited to other registries: status = %d body %s, want 403", rec.Code, rec.Body)
	}
}

// A login that names no registry host may still choose registries.
func TestTerraformLogin_ConsoleLoginMayChooseRegistries(t *testing.T) {
	tokens := newFakeTokenStore()
	deps := lifetimeDeps(tokens, nil, nil)
	deps.Registries = tokenRegistryStore{owned: map[string]string{regA: "t1", regOther: "t2"}}
	_, challenge := terraformOAuthPKCE()

	rec := terraformAuthorizeRaw(t, deps, terraformMember(), challenge, map[string]any{"registry_ids": []string{regA}})
	code, _ := terraformCodeFrom(t, rec)
	if ex := terraformExchange(t, deps, code, terraformOAuthClientID); ex.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body %s", ex.Code, ex.Body)
	}
	if got := tokens.scoped[0].Scope; got.RegistryScope != auth.RegistryScopeSelected || len(got.RegistryIDs) != 1 || got.RegistryIDs[0] != regA {
		t.Fatalf("scope = %+v, want limited to %s", got, regA)
	}

	if rec := terraformAuthorizeRaw(t, deps, terraformMember(), challenge, map[string]any{"registry_ids": []string{regOther}}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("another tenant's registry: status = %d body %s, want 422", rec.Code, rec.Body)
	}
}

func TestTerraformOAuthCode_CarriesScopeAndLifetime(t *testing.T) {
	signed := signTerraformOAuthCode(terraformOAuthCode{
		TenantID: "t1", ExpiresAt: time.Now().Add(time.Minute),
		RegistryIDs: []string{regA, regB}, Lifetime: tokenLifetime{Days: 12},
	})
	got, err := parseTerraformOAuthCode(signed)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.RegistryIDs) != 2 || got.RegistryIDs[0] != regA || got.RegistryIDs[1] != regB || got.Lifetime.Days != 12 || got.Lifetime.Never {
		t.Fatalf("decoded = %+v", got)
	}

	never, err := parseTerraformOAuthCode(signTerraformOAuthCode(terraformOAuthCode{ExpiresAt: time.Now().Add(time.Minute), Lifetime: tokenLifetime{Never: true}}))
	if err != nil || !never.Lifetime.Never || len(never.RegistryIDs) != 0 {
		t.Fatalf("decoded = %+v, err %v", never, err)
	}
}
