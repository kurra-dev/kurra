package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/oauthcode"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// inviteTenancyStore serves one pending invite for "octocat" (matched
// case-insensitively) on top of onboardingTenancyStore.
type inviteTenancyStore struct {
	*onboardingTenancyStore
	invite   tenancy.Invite
	consumed string
}

func (s *inviteTenancyStore) FindPendingInviteByLogin(ctx context.Context, githubLogin string) (tenancy.Invite, error) {
	if strings.EqualFold(githubLogin, s.invite.GitHubLogin) && s.consumed == "" {
		return s.invite, nil
	}
	return tenancy.Invite{}, tenancy.ErrNotFound
}

func (s *inviteTenancyStore) ConsumeInvite(ctx context.Context, inviteID string) error {
	s.consumed = inviteID
	return nil
}

func newInviteTestDeps() (Deps, *inviteTenancyStore, *fakeSwitchSessionStore) {
	base := newOnboardingTenancyStore()
	base.tenants["invited-tenant"] = tenancy.Tenant{ID: "invited-tenant", OrganizationID: "org-x", Name: "Platform"}
	ts := &inviteTenancyStore{onboardingTenancyStore: base, invite: tenancy.Invite{
		ID: "inv-1", TenantID: "invited-tenant", GitHubLogin: "octocat", GitHubUserID: "42", Role: tenancy.RolePublisher,
		InvitedByEmail: "admin@example.com", ExpiresAt: time.Now().Add(time.Hour),
	}}
	sessions := newFakeSwitchSessionStore()
	gh := &githubauth.Handler{Store: &fakeGithubIdentityStore{}, Tenancy: ts, Org: newOnboardingOrgStore(), Sessions: sessions}
	return Deps{GitHubAuth: gh, Tenancy: ts, OAuthCodes: oauthcode.NewMemory()}, ts, sessions
}

func TestGithubOnboardingInfoHandler_SurfacesPendingInvite(t *testing.T) {
	deps, _, _ := newInviteTestDeps()
	token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Email: "p@example.com", Login: "OctoCat"})

	rec := doTokenLookup(githubOnboardingInfoHandler(deps), "/oauth/github/onboarding", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body.String())
	}
	var got struct {
		PendingInvite *pendingInviteInfo `json:"pending_invite"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.PendingInvite == nil || got.PendingInvite.ID != "inv-1" || got.PendingInvite.TenantName != "Platform" || got.PendingInvite.InvitedByEmail != "admin@example.com" {
		t.Fatalf("pending_invite = %+v, want inv-1 / Platform / admin@example.com", got.PendingInvite)
	}

	// No invite for a different login.
	other := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "43", Login: "someone"})
	rec = doTokenLookup(githubOnboardingInfoHandler(deps), "/oauth/github/onboarding", other)
	if strings.Contains(rec.Body.String(), "pending_invite") {
		t.Fatalf("unexpected pending_invite for another login: %s", rec.Body.String())
	}
}

func TestGithubAcceptInviteHandler(t *testing.T) {
	t.Run("accepts, consumes the invite and signs in", func(t *testing.T) {
		deps, ts, sessions := newInviteTestDeps()
		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Email: "p@example.com", Login: "octocat"})

		rec := doJSONRequest(githubAcceptInviteHandler(deps), http.MethodPost, "/oauth/github/onboarding/accept-invite",
			acceptInviteBody{Token: token, InviteID: "inv-1"})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d (body: %s)", rec.Code, rec.Body.String())
		}
		if ts.consumed != "inv-1" {
			t.Fatalf("consumed = %q, want inv-1", ts.consumed)
		}
		if len(sessions.created) != 1 || sessions.created[0].TenantID != "invited-tenant" {
			t.Fatalf("sessions = %+v, want one for invited-tenant", sessions.created)
		}
	})

	t.Run("wrong invite id is refused and leaves the token unspent", func(t *testing.T) {
		deps, ts, sessions := newInviteTestDeps()
		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Email: "p@example.com", Login: "octocat"})

		rec := doJSONRequest(githubAcceptInviteHandler(deps), http.MethodPost, "/oauth/github/onboarding/accept-invite",
			acceptInviteBody{Token: token, InviteID: "other"})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
		if ts.consumed != "" || len(sessions.created) != 0 {
			t.Fatalf("consumed=%q sessions=%d, want nothing", ts.consumed, len(sessions.created))
		}
		rec = doJSONRequest(githubAcceptInviteHandler(deps), http.MethodPost, "/oauth/github/onboarding/accept-invite",
			acceptInviteBody{Token: token, InviteID: "inv-1"})
		if rec.Code != http.StatusOK {
			t.Fatalf("retry with the right id: status = %d (body: %s)", rec.Code, rec.Body.String())
		}
	})

	// The invite was made for the account that had the login then (id 42). A
	// different account holding the same login now, after a rename or a
	// deletion freed it, is not that account.
	t.Run("another account holding the invited login cannot see or accept it", func(t *testing.T) {
		deps, ts, sessions := newInviteTestDeps()
		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "99", Email: "squatter@example.com", Login: "octocat"})

		info := doTokenLookup(githubOnboardingInfoHandler(deps), "/oauth/github/onboarding", token)
		if strings.Contains(info.Body.String(), "pending_invite") {
			t.Fatalf("the invite is offered to another account: %s", info.Body.String())
		}
		rec := doJSONRequest(githubAcceptInviteHandler(deps), http.MethodPost, "/oauth/github/onboarding/accept-invite",
			acceptInviteBody{Token: token, InviteID: "inv-1"})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
		if ts.consumed != "" || len(sessions.created) != 0 {
			t.Fatalf("consumed=%q sessions=%d, want nothing", ts.consumed, len(sessions.created))
		}
	})

	t.Run("an invite that recorded no id is offered to no one", func(t *testing.T) {
		deps, ts, _ := newInviteTestDeps()
		ts.invite.GitHubUserID = ""
		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Email: "p@example.com", Login: "octocat"})

		rec := doJSONRequest(githubAcceptInviteHandler(deps), http.MethodPost, "/oauth/github/onboarding/accept-invite",
			acceptInviteBody{Token: token, InviteID: "inv-1"})
		if rec.Code != http.StatusNotFound || ts.consumed != "" {
			t.Fatalf("status = %d consumed=%q, want 404 and nothing consumed", rec.Code, ts.consumed)
		}
	})

	t.Run("a login with no invite cannot accept one", func(t *testing.T) {
		deps, ts, _ := newInviteTestDeps()
		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "43", Email: "q@example.com", Login: "someone"})

		rec := doJSONRequest(githubAcceptInviteHandler(deps), http.MethodPost, "/oauth/github/onboarding/accept-invite",
			acceptInviteBody{Token: token, InviteID: "inv-1"})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		if ts.consumed != "" {
			t.Fatalf("consumed = %q, want none", ts.consumed)
		}
	})

	t.Run("a token spent on another replica is refused", func(t *testing.T) {
		deps, ts, sessions := newInviteTestDeps()
		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Email: "p@example.com", Login: "octocat"})
		if _, err := githubauth.ParseAndConsumeOnboardingToken(context.Background(), deps.OAuthCodes, token); err != nil {
			t.Fatal(err)
		}

		rec := doJSONRequest(githubAcceptInviteHandler(deps), http.MethodPost, "/oauth/github/onboarding/accept-invite",
			acceptInviteBody{Token: token, InviteID: "inv-1"})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
		if ts.consumed != "" || len(sessions.created) != 0 {
			t.Fatalf("consumed=%q sessions=%d, want nothing", ts.consumed, len(sessions.created))
		}
	})

	t.Run("a failing single-use store is a 500 and joins no one", func(t *testing.T) {
		deps, ts, sessions := newInviteTestDeps()
		deps.OAuthCodes = failingOAuthCodes{}
		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Email: "p@example.com", Login: "octocat"})

		rec := doJSONRequest(githubAcceptInviteHandler(deps), http.MethodPost, "/oauth/github/onboarding/accept-invite",
			acceptInviteBody{Token: token, InviteID: "inv-1"})
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body: %s)", rec.Code, rec.Body.String())
		}
		if ts.consumed != "" || len(sessions.created) != 0 {
			t.Fatalf("consumed=%q sessions=%d, want nothing", ts.consumed, len(sessions.created))
		}
	})

	t.Run("an account without a verified email is refused", func(t *testing.T) {
		deps, ts, _ := newInviteTestDeps()
		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Login: "octocat"})

		rec := doJSONRequest(githubAcceptInviteHandler(deps), http.MethodPost, "/oauth/github/onboarding/accept-invite",
			acceptInviteBody{Token: token, InviteID: "inv-1"})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
		if ts.consumed != "" {
			t.Fatalf("consumed = %q, want none", ts.consumed)
		}
	})
}
