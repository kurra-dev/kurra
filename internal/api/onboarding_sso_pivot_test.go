package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// A user an organization's IdP can sign in as must not carry their GitHub
// identity into a new organization: the new owner has no SSO identity, so
// canMatchAcrossOrgs accepts it and it reaches the same person's accounts in
// every other organization.
func TestOnboardingToken_SSOLinkedUserCarriesNoGitHubIdentity(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{users: map[string]tenancy.User{
		"u1": {ID: "u1", OrganizationID: "org1", Email: "victim@example.com"},
	}}
	identityStore := &fakeGithubIdentityStore{identities: []githubauth.Identity{
		{ExternalSubject: "42", TenancyUserID: "u1", ExternalLogin: "victim"},
	}}
	deps := Deps{
		Tenancy:    tenancyStore,
		GitHubAuth: &githubauth.Handler{Store: identityStore, Config: githubauth.Config{AllowSignup: true}},
		SSOProfile: staticProfiles{"u1": true},
	}
	c, rec := newMyOrgTokenRequest(auth.Principal{UserID: "u1"})

	createMyOrganizationOnboardingTokenHandler(deps)(c)

	if rec.Code != http.StatusOK {
		return
	}
	var got struct {
		OnboardingToken string `json:"onboarding_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	decoded, err := githubauth.PeekOnboardingToken(got.OnboardingToken)
	if err != nil {
		t.Fatalf("PeekOnboardingToken: %v", err)
	}
	if decoded.Subject != "" {
		t.Fatalf("onboarding token carries GitHub subject %q for an SSO-linked user", decoded.Subject)
	}
}
