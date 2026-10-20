package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// A select-organization redemption creates a session whose auth_time is the
// token's signed issue time, not the moment of redemption, so a revocation
// written since the sign-in fences it.
func TestSelectOrgSessionAuthTimeIsTheTokenIssueTime(t *testing.T) {
	gh, orgStore, tenancyStore, sessions, identityStore := newOnboardingTestHandler()
	deps := onboardingTestDeps(gh)
	deps.Tenancy, deps.Org = tenancyStore, orgStore

	orgStore.organizations["org-a"] = org.Organization{ID: "org-a", Name: "Acme"}
	tenancyStore.tenants["t1"] = tenancy.Tenant{ID: "t1", OrganizationID: "org-a"}
	tenancyStore.users["u-a"] = tenancy.User{ID: "u-a", OrganizationID: "org-a", Email: "o@example.com"}
	tenancyStore.memberships = []tenancy.Membership{{UserID: "u-a", TenantID: "t1", Role: tenancy.RoleAdmin}}
	identityStore.identities = []githubauth.Identity{{ExternalSubject: "42", TenancyUserID: "u-a", OrganizationID: "org-a"}}

	token := githubauth.SignSelectOrganizationToken(githubauth.SelectOrganizationToken{Subject: "42", Login: "octocat"})
	issued, err := githubauth.PeekSelectOrganizationToken(token)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)

	r := doJSONRequest(githubCompleteSelectOrganizationHandler(deps), http.MethodPost, "/oauth/github/select-organization",
		completeSelectOrganizationBody{Token: token, OrganizationID: "org-a"})
	if r.Code != http.StatusOK || len(sessions.created) != 1 {
		t.Fatalf("status %d, sessions %+v", r.Code, sessions.created)
	}
	got := sessions.created[0]
	if got.Derived {
		t.Fatalf("a select-organization session is its own root, got a derived one: %+v", got)
	}
	if got.AuthTime.IsZero() || !got.AuthTime.Equal(issued.IssuedAt) {
		t.Fatalf("auth_time = %v, want the token issue time %v", got.AuthTime, issued.IssuedAt)
	}
	if got.AuthTime.After(time.Now()) {
		t.Fatalf("auth_time %v is in the future", got.AuthTime)
	}
}

// An onboarding token minted from a session hands that session's lineage (its
// auth time and root user) to the session its redemption creates; one minted at
// a fresh sign-in starts a new lineage.
func TestOnboardingRedemptionCarriesTheSessionLineage(t *testing.T) {
	authTime := time.Now().Add(-time.Hour).Truncate(time.Second)

	t.Run("minted from a session", func(t *testing.T) {
		gh, _, _, sessions, _ := newOnboardingTestHandler()
		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{
			Subject: "42", Email: "person@example.com", Login: "octocat", IsAdditionalOrganization: true,
			AuthTime: authTime, RootUserID: "root-user",
		})

		rec := doJSONRequest(githubCompleteOnboardingHandler(onboardingTestDeps(gh)), http.MethodPost, "/oauth/github/onboarding",
			completeOnboardingBody{Token: token, OrgName: "Widget Co", TenantName: "Production"})
		if rec.Code != http.StatusOK || len(sessions.created) != 1 {
			t.Fatalf("status %d, sessions %+v (body: %s)", rec.Code, sessions.created, rec.Body.String())
		}
		got := sessions.created[0]
		if !got.Derived || got.RootUserID != "root-user" || !got.AuthTime.Equal(authTime) {
			t.Fatalf("session = %+v, want derived from root-user with auth_time %v", got, authTime)
		}
	})

	t.Run("minted at a fresh sign-in", func(t *testing.T) {
		gh, _, _, sessions, _ := newOnboardingTestHandler()
		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Email: "person@example.com", Login: "octocat"})

		rec := doJSONRequest(githubCompleteOnboardingHandler(onboardingTestDeps(gh)), http.MethodPost, "/oauth/github/onboarding",
			completeOnboardingBody{Token: token, OrgName: "Acme", TenantName: "Production"})
		if rec.Code != http.StatusOK || len(sessions.created) != 1 {
			t.Fatalf("status %d, sessions %+v", rec.Code, sessions.created)
		}
		if got := sessions.created[0]; got.Derived || !got.AuthTime.IsZero() {
			t.Fatalf("session = %+v, want a fresh lineage (no root, zero auth_time)", got)
		}
	})
}

func TestClampToNow(t *testing.T) {
	now := time.Now()
	if got := clampToNow(now.Add(time.Hour), now); !got.Equal(now) {
		t.Errorf("future time clamped to %v, want now", got)
	}
	past := now.Add(-time.Hour)
	if got := clampToNow(past, now); !got.Equal(past) {
		t.Errorf("past time changed to %v", got)
	}
	if got := clampToNow(time.Time{}, now); !got.IsZero() {
		t.Errorf("zero time changed to %v, want zero", got)
	}
}
