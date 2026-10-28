package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func newMyOrgTokenRequest(principal auth.Principal) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/organizations/onboarding-token", nil)
	c.Set(principalContextKey, principal)
	return c, rec
}

func TestCreateMyOrganizationOnboardingTokenHandler(t *testing.T) {
	// createMyOrganizationOnboardingTokenHandler now looks up the caller's
	// email via deps.Tenancy.GetUser and their GitHub subject/login (if
	// any) via deps.GitHubAuth.Store.GetIdentityByUserID — it no longer
	// uses deps.Profile at all, and always mints IsAdditionalOrganization:
	// true (an "add another org" token carries no reusable user_id — see
	// tenancy.User's doc: a User is never shared across organizations).
	t.Run("mints a usable onboarding token carrying the caller's own identity", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{
			"u1": {ID: "u1", OrganizationID: "org1", Email: "jchen@example.com"},
		}}
		identityStore := &fakeGithubIdentityStore{identities: []githubauth.Identity{
			{ExternalSubject: "42", TenancyUserID: "u1", ExternalLogin: "jchen"},
		}}
		deps := Deps{Tenancy: tenancyStore, GitHubAuth: &githubauth.Handler{Store: identityStore, Config: githubauth.Config{AllowSignup: true}}}
		c, rec := newMyOrgTokenRequest(auth.Principal{UserID: "u1"})

		createMyOrganizationOnboardingTokenHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store on a response carrying a token", cc)
		}
		var got struct {
			OnboardingToken string `json:"onboarding_token"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.OnboardingToken == "" {
			t.Fatal("expected a non-empty onboarding_token")
		}

		decoded, err := githubauth.PeekOnboardingToken(got.OnboardingToken)
		if err != nil {
			t.Fatalf("PeekOnboardingToken: %v", err)
		}
		if !decoded.IsAdditionalOrganization {
			t.Fatalf("IsAdditionalOrganization = %v, want true", decoded.IsAdditionalOrganization)
		}
		if decoded.Subject != "42" {
			t.Fatalf("Subject = %q, want 42", decoded.Subject)
		}
		if decoded.Email != "jchen@example.com" {
			t.Fatalf("Email = %q, want jchen@example.com", decoded.Email)
		}
		if decoded.Login != "jchen" {
			t.Fatalf("Login = %q, want jchen", decoded.Login)
		}
	})

	// The session that redeems the token descends from the caller's sign-in, so
	// the token names the user whose revocation must end it.
	t.Run("carries the sign-in the caller's session descends from", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{
			"u1": {ID: "u1", OrganizationID: "org1", Email: "jchen@example.com"},
		}}
		deps := Deps{Tenancy: tenancyStore, GitHubAuth: &githubauth.Handler{Store: &fakeGithubIdentityStore{}, Config: githubauth.Config{AllowSignup: true}}}
		authTime := time.Now().Add(-time.Hour).Truncate(time.Second)

		for name, tc := range map[string]struct {
			principal auth.Principal
			wantRoot  string
		}{
			"a fresh sign-in is its own root":         {auth.Principal{UserID: "u1", SessionAuthTime: authTime, SessionRootUserID: "u1"}, "u1"},
			"a derived session keeps its root":        {auth.Principal{UserID: "u1", SessionAuthTime: authTime, SessionRootUserID: "root-user"}, "root-user"},
			"no recorded root falls back to the user": {auth.Principal{UserID: "u1", SessionAuthTime: authTime}, "u1"},
		} {
			c, rec := newMyOrgTokenRequest(tc.principal)
			createMyOrganizationOnboardingTokenHandler(deps)(c)
			var got struct {
				OnboardingToken string `json:"onboarding_token"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("%s: status %d, %v (body: %s)", name, rec.Code, err, rec.Body.String())
			}
			decoded, err := githubauth.PeekOnboardingToken(got.OnboardingToken)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if decoded.RootUserID != tc.wantRoot || !decoded.AuthTime.Equal(authTime) {
				t.Errorf("%s: root %q, auth time %v; want %q, %v", name, decoded.RootUserID, decoded.AuthTime, tc.wantRoot, authTime)
			}
		}
	})

	t.Run("still mints a valid token when there's no GitHub identity on file", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{
			"u1": {ID: "u1", OrganizationID: "org1", Email: "jchen@example.com"},
		}}
		// An SSO-only or token-provisioned account has no GitHub identity
		// to resolve.
		deps := Deps{Tenancy: tenancyStore, GitHubAuth: &githubauth.Handler{Store: &fakeGithubIdentityStore{}, Config: githubauth.Config{AllowSignup: true}}}
		c, rec := newMyOrgTokenRequest(auth.Principal{UserID: "u1"})

		createMyOrganizationOnboardingTokenHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "onboarding_token") {
			t.Fatalf("expected an onboarding_token in the response, got: %s", rec.Body.String())
		}
	})

	t.Run("refuses to mint when signup is disabled or GitHub login is not configured", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{
			"u1": {ID: "u1", OrganizationID: "org1", Email: "jchen@example.com"},
		}}
		for name, gh := range map[string]*githubauth.Handler{
			"signup disabled": {Store: &fakeGithubIdentityStore{}},
			"no github auth":  nil,
		} {
			t.Run(name, func(t *testing.T) {
				c, rec := newMyOrgTokenRequest(auth.Principal{UserID: "u1"})

				createMyOrganizationOnboardingTokenHandler(Deps{Tenancy: tenancyStore, GitHubAuth: gh})(c)

				if rec.Code != http.StatusForbidden {
					t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
				}
				if strings.Contains(rec.Body.String(), "onboarding_token") {
					t.Fatalf("a refused request returned a token: %s", rec.Body.String())
				}
			})
		}
	})

	t.Run("rejects an unattributed principal", func(t *testing.T) {
		deps := Deps{}
		c, rec := newMyOrgTokenRequest(auth.Principal{})

		createMyOrganizationOnboardingTokenHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}
