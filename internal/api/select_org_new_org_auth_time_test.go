package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/githubauth"
)

// Choosing "create a new organization" from the select-organization screen
// must keep the GitHub sign-in's time, as choosing an existing organization
// does. Otherwise the new session is dated at redemption, so a "log out
// everywhere" issued between the two does not fence it.
func TestSelectOrganizationNewOrg_KeepsTheSignInTime(t *testing.T) {
	gh, _, _, sessions, _ := newOnboardingTestHandler()
	deps := onboardingTestDeps(gh)

	token := githubauth.SignSelectOrganizationToken(githubauth.SelectOrganizationToken{
		Subject: "42", Login: "octocat", Email: "octocat@example.com",
	})
	signedIn, err := githubauth.PeekSelectOrganizationToken(token)
	if err != nil {
		t.Fatal(err)
	}

	rec := doJSONRequest(githubSelectOrganizationNewOrgHandler(deps), http.MethodPost,
		"/oauth/github/select-organization/new-organization", selectOrganizationNewOrgBody{Token: token})
	var got struct {
		OnboardingToken string `json:"onboarding_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("new-organization: status %d, %v (body: %s)", rec.Code, err, rec.Body.String())
	}

	rec = doJSONRequest(githubCompleteOnboardingHandler(deps), http.MethodPost, "/oauth/github/onboarding",
		completeOnboardingBody{Token: got.OnboardingToken, OrgName: "Widget Co", TenantName: "Production"})
	if rec.Code != http.StatusOK || len(sessions.created) != 1 {
		t.Fatalf("onboarding: status %d, sessions %+v (body: %s)", rec.Code, sessions.created, rec.Body.String())
	}
	// Zero means "a fresh sign-in, now" to the session store. Onboarding tokens
	// carry whole seconds, so compare at that precision.
	if at := sessions.created[0].AuthTime; at.IsZero() || at.After(signedIn.IssuedAt.Add(time.Second)) {
		t.Fatalf("auth_time = %v, want the GitHub sign-in time %v", at, signedIn.IssuedAt)
	}
}
