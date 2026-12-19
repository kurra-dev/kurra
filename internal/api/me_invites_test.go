package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func doMyInviteRequest(handler gin.HandlerFunc, method, target, authorization string, principal auth.Principal) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, target, nil)
	if authorization != "" {
		c.Request.Header.Set("Authorization", authorization)
	}
	c.Params = gin.Params{{Key: "invite_id", Value: "inv-1"}}
	c.Set(principalContextKey, principal)
	handler(c)
	return rec
}

func TestListMyInvitesHandler(t *testing.T) {
	t.Run("an unattributed token is refused", func(t *testing.T) {
		rec := doMyInviteRequest(listMyInvitesHandler(Deps{}), http.MethodGet, "/api/v1/me/invites", "", auth.Principal{})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
	})

	t.Run("without GitHub sign-in configured the list is empty, not null", func(t *testing.T) {
		rec := doMyInviteRequest(listMyInvitesHandler(Deps{}), http.MethodGet, "/api/v1/me/invites", "", auth.Principal{UserID: "u1"})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var body struct {
			Data []myInvite `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Data == nil || len(body.Data) != 0 {
			t.Fatalf("body = %s, want {\"data\":[]}", rec.Body.String())
		}
	})
}

func TestMyInviteAnswers(t *testing.T) {
	handlers := map[string]gin.HandlerFunc{
		"accept":  acceptMyInviteHandler(Deps{}),
		"decline": declineMyInviteHandler(Deps{}),
	}
	for name, h := range handlers {
		t.Run(name+" refuses a bearer token", func(t *testing.T) {
			rec := doMyInviteRequest(h, http.MethodPost, "/api/v1/me/invites/inv-1/"+name, "Bearer cgt_x", auth.Principal{UserID: "u1"})
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
		})
		t.Run(name+" refuses an unattributed principal", func(t *testing.T) {
			rec := doMyInviteRequest(h, http.MethodPost, "/api/v1/me/invites/inv-1/"+name, "", auth.Principal{})
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
		})
		t.Run(name+" is not found without GitHub sign-in configured", func(t *testing.T) {
			rec := doMyInviteRequest(h, http.MethodPost, "/api/v1/me/invites/inv-1/"+name, "", auth.Principal{UserID: "u1"})
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404", rec.Code)
			}
		})
	}
}

// An invite issued before single sign-on's rules came to decide tenant access
// cannot be accepted while they do, from either screen. It can be declined.
func TestInvites_NotAcceptedWhileSSODecides(t *testing.T) {
	setup := func(t *testing.T, sso fakeSSOAccess) (Deps, *inviteTenancyStore, *fakeSwitchSessionStore) {
		t.Helper()
		deps, ts, sessions := newInviteTestDeps()
		deps.SSOAccess = sso
		ts.users["u1"] = tenancy.User{ID: "u1", OrganizationID: "org-x", Email: "p@example.com"}
		ts.orgs = newOnboardingOrgStore()
		ts.orgs.organizations["org-x"] = org.Organization{ID: "org-x", Name: "X"}
		deps.GitHubAuth.Org = ts.orgs
		if _, err := deps.GitHubAuth.Store.CreateIdentity(t.Context(), "42", "u1", "org-x", githubauth.Profile{Login: "octocat"}); err != nil {
			t.Fatal(err)
		}
		return deps, ts, sessions
	}
	signedIn := func(h gin.HandlerFunc) int {
		return doMyInviteRequest(h, http.MethodPost, "/api/v1/me/invites/inv-1/accept", "", auth.Principal{UserID: "u1"}).Code
	}
	onboarding := func(deps Deps) int {
		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{Subject: "42", Email: "p@example.com", Login: "octocat"})
		return doJSONRequest(githubAcceptInviteHandler(deps), http.MethodPost, "/oauth/github/onboarding/accept-invite",
			acceptInviteBody{Token: token, InviteID: "inv-1"}).Code
	}
	for name, tc := range map[string]struct {
		sso  fakeSSOAccess
		want int
	}{
		"rules decide":     {fakeSSOAccess{decides: true}, http.StatusConflict},
		"lookup fails":     {fakeSSOAccess{err: errors.New("down")}, http.StatusInternalServerError},
		"rules not in use": {fakeSSOAccess{}, http.StatusOK},
	} {
		for screen, accept := range map[string]func(Deps) int{
			"account":    func(d Deps) int { return signedIn(acceptMyInviteHandler(d)) },
			"onboarding": onboarding,
		} {
			t.Run(name+"/"+screen, func(t *testing.T) {
				deps, ts, sessions := setup(t, tc.sso)
				if got := accept(deps); got != tc.want {
					t.Fatalf("status = %d, want %d", got, tc.want)
				}
				if tc.want != http.StatusOK && (ts.consumed != "" || len(sessions.created) != 0) {
					t.Fatalf("refused, yet consumed = %q, sessions = %+v", ts.consumed, sessions.created)
				}
			})
		}
	}
}
