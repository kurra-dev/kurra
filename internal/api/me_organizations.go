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
// CompleteOnboarding always creates a brand-new, organization-scoped
// User for Email (see its doc) — never reuses the caller's existing
// user_id — so this must supply the caller's real email, not just their
// login. Subject is populated only when the caller has an existing
// GitHub identity on file; empty otherwise (an SSO-only or
// token-provisioned session), in which case the new organization's User
// simply gets no linked GitHub identity — same as any other
// admin-created user. A profile-resolution failure still produces a
// valid, usable token via deriveTenantSlug's own empty-string fallback for
// Login.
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
// @Description	Mints a fresh onboarding token carrying the caller's own `user_id`. Exchange
// @Description	it via POST /oauth/github/onboarding to create the new organization, the
// @Description	same mechanism used when an identity creates its first organization at
// @Description	sign-in.
// @Tags			me
// @Produce		json
// @Security		BearerAuth
// @Success		200	{object}	object{onboarding_token=string}
// @Failure		403	{object}	ErrorEnvelope	"forbidden: unattributed token"
// @Router			/api/v1/me/organizations/onboarding-token [post]
func createMyOrganizationOnboardingTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		if principal.UserID == "" {
			WriteError(c, http.StatusForbidden, CodeForbidden, "an unattributed token can't create an organization")
			return
		}
		// Onboarding is a browser flow: the token it mints is redeemed for a
		// full-role session cookie, so a bearer token must not reach it. A
		// leaked low-scope API token (a CI pull token, a terraform login
		// token) that could mint one here would escape its own permission
		// subset and registry scope — see createTenantSessionHandler for the
		// same refusal, and the 2026-10-18 security audit Finding 1.
		if _, ok := bearerToken(c.Request); ok {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "creating an organization requires a browser session, not a bearer token")
			return
		}
		if deps.GitHubAuth == nil || !deps.GitHubAuth.Config.AllowSignup {
			WriteError(c, http.StatusForbidden, CodeForbidden, "creating an organization is not enabled on this deployment")
			return
		}

		ctx := c.Request.Context()
		me, err := deps.Tenancy.GetUser(ctx, principal.UserID)
		if err != nil {
			WriteInternalError(c, err, "current user lookup")
			return
		}

		// A user an IdP also signs in as carries no GitHub identity into the
		// new organization: its owner would pass canMatchAcrossOrgs and reach
		// the same person's accounts in other organizations.
		ssoLinked := false
		if deps.SSOProfile != nil {
			_, linked, err := deps.SSOProfile.ResolveProfile(ctx, principal.UserID)
			if err != nil {
				WriteInternalError(c, err, "current user sso lookup")
				return
			}
			ssoLinked = linked
		}
		var login, subject string
		if deps.GitHubAuth != nil && !ssoLinked {
			if identity, err := deps.GitHubAuth.Store.GetIdentityByUserID(ctx, principal.UserID); err == nil {
				login = identity.ExternalLogin
				subject = identity.ExternalSubject
			}
		}

		token := githubauth.SignOnboardingToken(githubauth.OnboardingToken{
			Subject:                  subject,
			Email:                    me.Email,
			Login:                    login,
			IsAdditionalOrganization: true,
			NotAfter:                 principal.SessionExpiresAt,
			// Carry this session's originating sign-in forward, so the new
			// org's session inherits the same lineage and cannot pivot
			// cross-org to an identity minted at redemption.
			AuthTime:   principal.SessionAuthTime,
			RootUserID: sessionRoot(principal),
		})
		setNoStore(c)
		c.JSON(http.StatusOK, gin.H{"onboarding_token": token})
	}
}
