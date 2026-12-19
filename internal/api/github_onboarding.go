// github_onboarding.go serves the two screens
// internal/githubauth.CallbackHandler redirects a browser to instead of
// signing straight in — see ErrOnboardingRequired/
// ErrSelectOrganizationRequired's docs. Each screen gets a read-only GET
// (decode the signed token, show who's signing in, no side effects) and
// a POST that actually completes the action and signs in. Lives here
// rather than in internal/githubauth because these handlers use
// WriteError/WriteInternalError's ordinary JSON envelope — the same
// reason internal/api/terraform_oauth.go's HTTP layer lives in this
// package while cmd/kurra wires the underlying dependencies.
package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// githubOnboardingInfoHandler serves GET /oauth/github/onboarding —
// decodes token (without consuming it) so the screen can render "Signed
// in as <login>" before the visitor has typed anything.
//
// @Summary		Onboarding identity lookup
// @Description	Decodes an onboarding token (minted by the GitHub OAuth callback for a
// @Description	brand-new identity, or by POST .../select-organization/new-organization
// @Description	for an existing one) without consuming it, so the create-organization
// @Description	screen can show who's signing in before any form submission.
// @Tags			oauth
// @Produce		json
// @Param			X-Kurra-Token	header	string	true	"Signed onboarding token from the redirect"
// @Success		200	{object}	object{login=string,name=string,avatar_url=string,has_existing_membership=bool,can_create_organization=bool,pending_invite=pendingInviteInfo}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: missing/invalid/expired token"
// @Router			/oauth/github/onboarding [get]
func githubOnboardingInfoHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		t, err := githubauth.PeekOnboardingToken(c.GetHeader(onboardingTokenHeader))
		if err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid or expired token")
			return
		}
		resp := gin.H{
			"login":                   t.Login,
			"name":                    t.Name,
			"avatar_url":              t.AvatarURL,
			"has_existing_membership": t.IsAdditionalOrganization,
			// Self-signup is what lets a visitor create an organization; an
			// invite-only deployment shows the invite and nothing else.
			"can_create_organization": deps.GitHubAuth.Config.AllowSignup,
		}
		if invite, tenant, ok := deps.GitHubAuth.PendingInvite(c.Request.Context(), t); ok {
			resp["pending_invite"] = pendingInviteInfo{
				ID: invite.ID, TenantName: tenant.Name, Role: string(invite.Role),
				InvitedByEmail: invite.InvitedByEmail, ExpiresAt: invite.ExpiresAt,
			}
		}
		c.JSON(http.StatusOK, resp)
	}
}

// pendingInviteInfo is the invite an onboarding screen offers: joining it
// is explicit (POST /oauth/github/onboarding/accept-invite).
type pendingInviteInfo struct {
	ID             string    `json:"id"`
	TenantName     string    `json:"tenant_name"`
	Role           string    `json:"role"`
	InvitedByEmail string    `json:"invited_by_email,omitempty"`
	ExpiresAt      time.Time `json:"expires_at"`
} //@name PendingInviteInfo

type acceptInviteBody struct {
	Token    string `json:"token"`
	InviteID string `json:"invite_id"`
} //@name AcceptInviteRequest

// githubAcceptInviteHandler serves POST /oauth/github/onboarding/accept-invite:
// the explicit acceptance of the invite the onboarding screen offered.
// Consumes the token, joins the invite's tenant and signs in.
//
// @Summary		Accept a pending invite
// @Description	Consumes a single-use onboarding token and joins the tenant of the
// @Description	pending invite offered for its GitHub login, then signs the browser in.
// @Tags			oauth
// @Accept			json
// @Produce		json
// @Param			body	body	acceptInviteBody	true	"token plus the offered invite's id"
// @Success		200	{object}	object{ok=bool}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid request body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: no verified email on the GitHub account"
// @Failure		404	{object}	ErrorEnvelope	"not_found: no such pending invite"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the organization's single sign-on rules decide tenant access"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: invalid/expired/already-used token"
// @Failure		500	{object}	ErrorEnvelope	"internal_error: the single-use store is unavailable"
// @Router			/oauth/github/onboarding/accept-invite [post]
func githubAcceptInviteHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body acceptInviteBody
		if !BindJSON(c, &body) {
			return
		}
		ctx := c.Request.Context()
		// Check the invite before spending the single-use token.
		peeked, err := githubauth.PeekOnboardingToken(body.Token)
		if err != nil {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "invalid, expired, or already-used token",
				FieldError{Field: "token", Message: err.Error()})
			return
		}
		invite, tenant, ok := deps.GitHubAuth.PendingInvite(ctx, peeked)
		if !ok || body.InviteID == "" || invite.ID != body.InviteID {
			WriteError(c, http.StatusNotFound, CodeNotFound, "no such pending invite")
			return
		}
		switch err := inviteAcceptable(ctx, deps, tenant.OrganizationID); {
		case errors.Is(err, errInviteWhileSSODecides):
			WriteError(c, http.StatusConflict, CodeConflict, err.Error())
			return
		case err != nil:
			WriteInternalError(c, err, "github onboarding: accept invite")
			return
		}
		t, err := githubauth.ParseAndConsumeOnboardingToken(ctx, deps.OAuthCodes, body.Token)
		if err != nil {
			writeTokenConsumeError(c, err, "github onboarding: record token use")
			return
		}
		userID, tenantID, err := deps.GitHubAuth.AcceptInvite(ctx, t, body.InviteID)
		var seatErr *tenancy.SeatLimitError
		switch {
		case errors.Is(err, githubauth.ErrInviteNotFound):
			WriteError(c, http.StatusNotFound, CodeNotFound, "no such pending invite")
			return
		case errors.Is(err, githubauth.ErrEmailRequired), errors.Is(err, githubauth.ErrEmailClaimed):
			WriteError(c, http.StatusForbidden, CodeForbidden, err.Error())
			return
		case errors.As(err, &seatErr):
			writeSeatLimit(c, seatErr)
			return
		case WriteLimitError(c, err):
			return
		case err != nil:
			WriteInternalError(c, err, "github onboarding: accept invite")
			return
		}
		profile := githubauth.Profile{Login: t.Login, Name: t.Name, AvatarURL: t.AvatarURL}
		if !signInAfterOnboarding(c, deps, userID, tenantID, profile, t) {
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

type completeOnboardingBody struct {
	Token      string `json:"token"`
	OrgName    string `json:"org_name"`
	TenantName string `json:"tenant_name"`
} //@name CompleteOnboardingRequest

// githubCompleteOnboardingHandler serves POST /oauth/github/onboarding —
// consumes token and creates the organization/tenant (see
// githubauth.Handler.CompleteOnboarding), then signs in.
//
// @Summary		Complete onboarding
// @Description	Consumes a single-use onboarding token and creates a new organization +
// @Description	tenant with the given names, along with a new admin user for it (unless
// @Description	the token represents an identity that already has an account and is
// @Description	adding an additional organization), then signs the browser in exactly
// @Description	like the ordinary GitHub OAuth callback does.
// @Tags			oauth
// @Accept			json
// @Produce		json
// @Param			body	body	completeOnboardingBody	true	"token plus the operator-typed names"
// @Success		200	{object}	object{ok=bool}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid request body"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: missing/invalid token, org_name, or tenant_name"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/oauth/github/onboarding [post]
func githubCompleteOnboardingHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body completeOnboardingBody
		if !BindJSON(c, &body) {
			return
		}
		orgName := strings.TrimSpace(body.OrgName)
		tenantName := strings.TrimSpace(body.TenantName)
		if orgName == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "organization name is required",
				FieldError{Field: "org_name", Message: "required"})
			return
		}
		if tenantName == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "tenant name is required",
				FieldError{Field: "tenant_name", Message: "required"})
			return
		}

		ctx := c.Request.Context()
		t, err := githubauth.ParseAndConsumeOnboardingToken(ctx, deps.OAuthCodes, body.Token)
		if err != nil {
			writeTokenConsumeError(c, err, "github onboarding: record token use")
			return
		}

		userID, tenantID, err := deps.GitHubAuth.CompleteOnboarding(ctx, t, orgName, tenantName)
		if errors.Is(err, githubauth.ErrEmailRequired) || errors.Is(err, githubauth.ErrSignupDisabled) {
			WriteError(c, http.StatusForbidden, CodeForbidden, err.Error())
			return
		}
		if WriteLimitError(c, err) {
			return
		}
		if err != nil {
			WriteInternalError(c, err, "github onboarding: complete")
			return
		}
		profile := githubauth.Profile{Login: t.Login, Name: t.Name, AvatarURL: t.AvatarURL}
		if !signInAfterOnboarding(c, deps, userID, tenantID, profile, t) {
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

// onboardingTokenHeader carries the signed onboarding / select-organization
// token on the two lookup endpoints, so it never appears in a URL.
const onboardingTokenHeader = "X-Kurra-Token" //nolint:gosec // a header name, not a credential

// writeTokenConsumeError answers a failed ParseAndConsume*: a single-use
// store failure is a server fault, anything else a bad token.
func writeTokenConsumeError(c *gin.Context, err error, what string) {
	if errors.Is(err, githubauth.ErrTokenStoreUnavailable) {
		WriteInternalError(c, err, what)
		return
	}
	WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "invalid, expired, or already-used token",
		FieldError{Field: "token", Message: err.Error()})
}

// signInAfterOnboarding creates the session an onboarding step ends in,
// capped at the token's NotAfter and carrying its originating sign-in
// lineage when the token was minted from a session, writing the error and
// reporting false when it cannot.
func signInAfterOnboarding(c *gin.Context, deps Deps, userID, tenantID string, profile githubauth.Profile, t githubauth.OnboardingToken) bool {
	origin := session.Origin{AuthTime: t.AuthTime, RootUserID: t.RootUserID}
	err := deps.GitHubAuth.SignInAfterOnboarding(c, userID, tenantID, profile, t.NotAfter, origin)
	switch {
	case errors.Is(err, githubauth.ErrSessionExpired):
		WriteError(c, http.StatusUnauthorized, CodeUnauthorized, err.Error())
		return false
	case err != nil:
		WriteInternalError(c, err, "github onboarding: create session")
		return false
	}
	return true
}

// organizationChoice is one row of the organization list returned by
// GET /oauth/github/select-organization — enough to render a picker and
// to name the chosen organization back to the completion endpoint by ID
// alone.
type organizationChoice struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	TenantCount int    `json:"tenant_count"`
} //@name OrganizationChoice

// githubSelectOrganizationInfoHandler serves
// GET /oauth/github/select-organization — decodes token (without
// consuming it) and lists every organization the identity actually
// belongs to, freshly queried rather than trusting anything embedded in
// the token itself (membership can change between the callback and this
// read). A GitHub subject fanned out across organizations has a separate
// Identity/User row in each (see githubauth.Identity's doc) — this
// enumerates those rows directly rather than a single user_id's
// memberships, since no single user_id represents this identity across
// organizations.
//
// @Summary		Select-organization identity + choices
// @Description	Decodes a select-organization token without consuming it, and lists every
// @Description	organization this identity currently has a live membership in: queried
// @Description	fresh, not trusted from the token, since membership can change between
// @Description	the original callback and this read.
// @Tags			oauth
// @Produce		json
// @Param			X-Kurra-Token	header	string	true	"Signed select-organization token from the redirect"
// @Success		200	{object}	object{login=string,name=string,avatar_url=string,organizations=[]organizationChoice}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: missing/invalid/expired token"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/oauth/github/select-organization [get]
func githubSelectOrganizationInfoHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		t, err := githubauth.PeekSelectOrganizationToken(c.GetHeader(onboardingTokenHeader))
		if err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid or expired token")
			return
		}

		ctx := c.Request.Context()
		identities, err := deps.GitHubAuth.Store.ListIdentitiesBySubject(ctx, t.Subject)
		if err != nil {
			WriteInternalError(c, err, "github select-organization: list identities")
			return
		}

		choices := make([]organizationChoice, 0, len(identities))
		for _, identity := range identities {
			user, err := deps.Tenancy.GetUser(ctx, identity.TenancyUserID)
			if err != nil {
				WriteInternalError(c, err, "github select-organization: user lookup")
				return
			}
			organization, err := deps.Org.GetOrganization(ctx, user.OrganizationID)
			if err != nil {
				WriteInternalError(c, err, "github select-organization: organization lookup")
				return
			}
			tenantCount, err := deps.Tenancy.CountTenantsForOrg(ctx, user.OrganizationID)
			if err != nil {
				WriteInternalError(c, err, "github select-organization: count tenants")
				return
			}
			role := ""
			if tenants, err := deps.Tenancy.ListTenantsForUserInOrg(ctx, user.ID, user.OrganizationID, tenancy.TenantListFilter{Limit: 1}); err == nil && len(tenants.Records) > 0 {
				if m, err := deps.Tenancy.GetMembership(ctx, user.ID, tenants.Records[0].ID); err == nil {
					role = string(m.Role)
				}
			}
			choices = append(choices, organizationChoice{ID: organization.ID, Name: organization.Name, Role: role, TenantCount: tenantCount})
		}

		c.JSON(http.StatusOK, gin.H{
			"login":         t.Login,
			"name":          t.Name,
			"avatar_url":    t.AvatarURL,
			"organizations": choices,
		})
	}
}

type completeSelectOrganizationBody struct {
	Token          string `json:"token"`
	OrganizationID string `json:"organization_id"`
} //@name CompleteSelectOrganizationRequest

// githubCompleteSelectOrganizationHandler serves
// POST /oauth/github/select-organization — consumes token and signs
// into a tenant the identity actually has membership in within
// organization_id (re-verified server-side, never trusted from the
// request — see githubauth.Handler.CompleteSelectOrganization's doc).
//
// @Summary		Complete select-organization
// @Description	Consumes a single-use select-organization token and signs into a tenant
// @Description	the identity has verified membership in within `organization_id`.
// @Tags			oauth
// @Accept			json
// @Produce		json
// @Param			body	body	completeSelectOrganizationBody	true	"token plus the chosen organization"
// @Success		200	{object}	object{ok=bool}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid request body"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: invalid/expired/already-used token"
// @Failure		404	{object}	ErrorEnvelope	"not_found: no membership in `organization_id`"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/oauth/github/select-organization [post]
func githubCompleteSelectOrganizationHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body completeSelectOrganizationBody
		if !BindJSON(c, &body) {
			return
		}

		ctx := c.Request.Context()
		t, err := githubauth.ParseAndConsumeSelectOrganizationToken(ctx, deps.OAuthCodes, body.Token)
		if err != nil {
			writeTokenConsumeError(c, err, "github select-organization: record token use")
			return
		}

		userID, tenantID, err := deps.GitHubAuth.CompleteSelectOrganization(ctx, t, body.OrganizationID)
		if errors.Is(err, githubauth.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "no membership in that organization")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "github select-organization: complete")
			return
		}
		profile := githubauth.Profile{Login: t.Login, Name: t.Name, AvatarURL: t.AvatarURL}
		// The session is no newer than the GitHub sign-in the token proves, so a
		// revoke since then fences it. Clamped to now against clock skew between
		// the replica that signed the token and this one.
		origin := session.Origin{AuthTime: clampToNow(t.IssuedAt, time.Now())}
		if err := deps.GitHubAuth.SignInAfterOnboarding(c, userID, tenantID, profile, time.Time{}, origin); err != nil {
			WriteInternalError(c, err, "github select-organization: create session")
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

// clampToNow returns t, or now if t is later: a token signed by a replica
// whose clock runs ahead must not mint a session dated after a revocation
// stamp written now.
func clampToNow(t, now time.Time) time.Time {
	if t.After(now) {
		return now
	}
	return t
}

type selectOrganizationNewOrgBody struct {
	Token string `json:"token"`
} //@name SelectOrganizationNewOrgRequest

// githubSelectOrganizationNewOrgHandler serves
// POST /oauth/github/select-organization/new-organization — the
// "+ Create a new organization" action: consumes the select-organization
// token (this identity is now taking the onboarding path instead) and
// mints a fresh OnboardingToken with IsAdditionalOrganization set, so the
// same onboarding screen/endpoint used for a brand-new identity handles
// this case too — CompleteOnboarding still mints a brand-new,
// organization-scoped User for this Subject/Email either way (see its
// doc); IsAdditionalOrganization only changes audit-log wording.
//
// @Summary		Switch to create-a-new-organization
// @Description	Consumes a select-organization token and mints a fresh onboarding token
// @Description	for the same identity, exchangeable via POST /oauth/github/onboarding
// @Description	to create an additional organization.
// @Tags			oauth
// @Accept			json
// @Produce		json
// @Param			body	body	selectOrganizationNewOrgBody	true	"the select-organization token"
// @Success		200	{object}	object{onboarding_token=string}
// @Failure		422	{object}	ErrorEnvelope	"validation_error: invalid/expired/already-used token"
// @Failure		500	{object}	ErrorEnvelope	"internal_error: the single-use store is unavailable"
// @Router			/oauth/github/select-organization/new-organization [post]
func githubSelectOrganizationNewOrgHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body selectOrganizationNewOrgBody
		if !BindJSON(c, &body) {
			return
		}

		t, err := githubauth.ParseAndConsumeSelectOrganizationToken(c.Request.Context(), deps.OAuthCodes, body.Token)
		if err != nil {
			writeTokenConsumeError(c, err, "github select-organization: record token use")
			return
		}

		onboardingToken := githubauth.SignOnboardingToken(githubauth.OnboardingToken{
			Subject:                  t.Subject,
			Email:                    t.Email,
			Login:                    t.Login,
			Name:                     t.Name,
			AvatarURL:                t.AvatarURL,
			IsAdditionalOrganization: true,
			// As in githubSelectOrganizationHandler: no newer than the sign-in.
			AuthTime: clampToNow(t.IssuedAt, time.Now()),
		})
		setNoStore(c)
		c.JSON(http.StatusOK, gin.H{"onboarding_token": onboardingToken})
	}
}
