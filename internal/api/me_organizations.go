package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/githubauth"
)

// createMyOrganizationOnboardingTokenHandler mints a fresh onboarding
// token for the calling principal — the "+ Create organization" action
// in the web console's org/tenant switcher, reachable from deep inside
// an already-authenticated session rather than the GitHub OAuth
// callback's own redirect chain. Reuses the exact same signed-token
// mechanism as the sign-in-time flows (see github_onboarding.go and
// githubSelectOrganizationNewOrgHandler): the client takes the returned
// token and redirects to the ordinary onboarding screen
// (/dashboard/onboarding?token=...), which calls the same
// POST /oauth/github/onboarding this session never touches directly.
//
// Only Login and ExistingUserID matter here — CompleteOnboarding's
// ExistingUserID branch (see githubauth.Handler.CompleteOnboarding's
// doc) never reads Email/Name/AvatarURL/Subject, so a best-effort
// profile lookup for Login (used only to derive the new org's slug) is
// all that's needed; a resolution failure still produces a valid,
// usable token via deriveOrgSlug's own empty-string fallback.
//
// Session-only in effect, not by an explicit bearer-token rejection
// (unlike createTenantSessionHandler): a bearer-token caller either has
// no UserID (rejected below, same as listMyOrganizationsHandler's
// posture on an unattributed token) or is a rare user-attributed
// machine token, which would just mint a usable, real token same as a
// browser session would — harmless, since the resulting organization
// still only ever grants that same principal admin on a tenant they
// themselves just created.
//
// @Summary		Start creating an additional organization
// @Description	Mints a fresh onboarding token carrying the caller's own user_id, for the
// @Description	web console's org switcher to redirect through the ordinary onboarding
// @Description	screen — the same "+ Create a new organization" flow already reachable
// @Description	from Select organization at sign-in time.
// @Tags			admin
// @Security		BearerAuth
// @Success		200	{object}	object{onboarding_token=string}
// @Failure		403	{object}	APIError	"forbidden: unattributed token"
// @Router			/api/v1/me/organizations/onboarding-token [post]
func createMyOrganizationOnboardingTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		if principal.UserID == "" {
			WriteError(c, http.StatusForbidden, CodeForbidden, "an unattributed token can't create an organization")
			return
		}

		var login string
		if deps.Profile != nil {
			if p, ok, err := deps.Profile.ResolveProfile(c.Request.Context(), principal.UserID); err == nil && ok {
				login = p.Login
			}
		}

		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{
			Login:          login,
			ExistingUserID: principal.UserID,
		})
		c.JSON(http.StatusOK, gin.H{"onboarding_token": token})
	}
}
