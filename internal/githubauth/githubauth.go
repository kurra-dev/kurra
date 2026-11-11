// Package githubauth implements "Sign in with GitHub" — kurra's
// OSS-baseline human login, compiled into every build (OSS and
// enterprise alike; enterprise layers arbitrary-IdP OIDC/SAML on top of
// this via enterprise/sso — see the architecture doc's "Extending
// kurra" section).
//
// GitHub has no true OIDC id_token flow for interactive human sign-in —
// that only exists for GitHub Actions' workload-identity tokens
// (token.actions.githubusercontent.com), a wholly different audience
// (a CI job authenticating to a cloud provider, not a person clicking a
// login button). What GitHub actually offers a human login is its
// classic OAuth2 authorization-code flow: this package exchanges the
// code for an access token, then calls GET api.github.com/user (and,
// where a private-email account needs it, /user/emails) for the
// identity an ID token would otherwise have carried.
//
// A login creates a server-side session and hands the browser its
// cookie, then redirects into the app. Minting a long-lived auth.Token (the "no session, hand the caller
// their token exactly once" shape internal/api/terraform_oauth.go and
// enterprise/sso.Handler still use, for non-browser flows that have no
// browser to hand a cookie to) is a separate, in-app action once signed
// in — a personal token from the Account page (POST /me/tokens) — not
// something a login itself does anymore.
// The session's lifetime defaults to Config.SessionMaxLifetime/
// SessionIdleTimeout but can be overridden per organization via its
// ordinary settings (see session.ResolveLifetimes).
//
// Unlike enterprise/sso's per-organization, multi-provider Connection,
// kurra has exactly one GitHub OAuth App per deployment (Config,
// sourced from KURRA_GITHUB_* env vars — see internal/app/github_auth.go)
// — a new account admitted by Config.Join is provisioned into the same
// fixed tenant/role; anyone else needs an invite (or self-signup when
// enabled). An operator who needs different GitHub accounts mapped to
// different tenants, or a non-GitHub IdP, needs enterprise/sso instead.
package githubauth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// ErrNotFound is returned by Store.GetIdentity when no identity matches.
var ErrNotFound = errors.New("githubauth: not found")

// ErrSignupDisabled is returned by provision when a GitHub login has no
// existing kurra account, no join rule admits it, it holds no invite, and
// Config.AllowSignup is off: the deployment is invite-only for it.
var ErrSignupDisabled = errors.New("githubauth: no account for this login, and self-signup is not enabled")

// ErrEmailRequired is returned when a sign-in would create or reuse a
// tenancy user but the GitHub account released no verified email. Users
// are unique per (organization, email), so an empty email would collapse
// every email-less account in an organization into one shared user.
var ErrEmailRequired = errors.New("githubauth: a verified email address is required; add one to your GitHub account (and grant email access) and sign in again")

// ErrOnboardingRequired is returned by provision in place of a
// concrete tenantID when a brand-new GitHub account has no existing
// Identity and Config.AllowSignup is set: rather than auto-provisioning
// an organization with a name derived from the GitHub profile (the old
// behavior), CallbackHandler catches this, mints an OnboardingToken
// (see onboarding.go), and redirects the browser to the web console's
// "Create your organization" screen instead — see that screen's own
// wireframe note for why a silent auto-created org name was worth
// replacing with an interactive step.
var ErrOnboardingRequired = errors.New("githubauth: identity has no organization membership, onboarding required")

// ErrSelectOrganizationRequired is returned by provision in place of a
// concrete tenantID when a returning identity's tenancy.User has live
// memberships spanning more than one organization: CallbackHandler
// catches this, mints a SelectOrganizationToken (see onboarding.go),
// and redirects to the web console's "Choose an organization" screen
// instead of silently picking one. Multi-tenant membership *within* one
// organization doesn't trigger this — the existing org/tenant switcher
// already covers that (see tenancy.Store.ListTenantsForUserInOrg's doc).
var ErrSelectOrganizationRequired = errors.New("githubauth: identity belongs to more than one organization, selection required")

// Identity maps one GitHub account (by its stable numeric user ID, not
// its login — a GitHub login/username can be renamed, the ID never
// changes) to the tenancy.User provisioned for it within one
// organization. A single GitHub subject can have more than one Identity
// row — one per organization it has ever been onboarded/invited into
// (see CompleteOnboarding) — since tenancy.User is organization-scoped
// and never shared across organizations. ExternalLogin/Name/AvatarURL
// are a display-only snapshot, refreshed on every login (see provision)
// — they exist for showing a human a name instead of a UUID (audit log,
// web console), never as a lookup key.
type Identity struct {
	ExternalSubject string // GitHub's numeric user id, decimal string
	ExternalLogin   string // GitHub handle, e.g. "octocat" — renameable, display only
	Name            string
	AvatarURL       string
	OrganizationID  string
	TenancyUserID   string
	CreatedAt       time.Time
}

// Profile is the human-readable account metadata fetchIdentity pulls off
// GET /user, kept separate from the stable ExternalSubject/email that
// drive provisioning.
type Profile struct {
	Login     string
	Name      string
	AvatarURL string
}

// Store persists the identity mapping so a returning GitHub account
// reuses the same tenancy.User, within one organization, rather than
// provisioning a new one on every login.
type Store interface {
	// ListIdentitiesBySubject returns every Identity externalSubject has
	// — one per organization it has ever been onboarded/invited into
	// (see Identity's doc) — empty, nil for a brand-new subject, not an
	// error.
	ListIdentitiesBySubject(ctx context.Context, externalSubject string) ([]Identity, error)
	// GetIdentityByUserID is the reverse lookup — a tenancyUserID (itself
	// organization-scoped, so this is naturally 1:1) to its Identity
	// row. Used only for display (see internal/api.Deps.Profile), never
	// for provisioning or auth: a tenancy.User could in principle have no
	// GitHub identity at all (a token-only account), so ErrNotFound here
	// is an ordinary outcome, not a data-integrity concern.
	GetIdentityByUserID(ctx context.Context, tenancyUserID string) (Identity, error)
	CreateIdentity(ctx context.Context, externalSubject, tenancyUserID, organizationID string, profile Profile) (Identity, error)
	// UpdateProfile refreshes every Identity row externalSubject has
	// (across every organization) with the same display metadata — a
	// GitHub account's login/name/avatar is one thing regardless of how
	// many organizations it's fanned out into. Called on every login,
	// not just first provisioning, since these can all change after a
	// row is created.
	UpdateProfile(ctx context.Context, externalSubject string, profile Profile) error
}

// Config configures kurra's one deployment-wide GitHub OAuth App — see
// the package doc for why this is a single fixed config rather than
// enterprise/sso's per-organization Connection.
type Config struct {
	ClientID     string
	ClientSecret string

	// DefaultTenantID/DefaultRole are where a brand-new GitHub account
	// admitted by Join is provisioned — the same one-fixed-role
	// simplification enterprise/sso.Connection.DefaultRole applies
	// per-connection, applied deployment-wide here since there's only one
	// connection. Setting DefaultTenantID admits nobody by itself.
	DefaultTenantID string
	DefaultRole     tenancy.Role

	// Join says which brand-new accounts may join DefaultTenantID without an
	// invite. The zero value admits nobody: the deployment is invite-only.
	Join JoinPolicy

	// AllowSignup opts a brand-new GitHub account that Join does not admit
	// (and that holds no invite) into self-signup: provision creates its own
	// Organization + Tenant + admin User — see provisionNewOrganization. It
	// never lets an account into DefaultTenantID.
	AllowSignup bool

	// OwnerClaimTenantID, when set, lets the first brand-new GitHub account
	// to sign in while this tenant's organization has no owner become that
	// owner and the tenant's admin, without an invite or join rule.
	OwnerClaimTenantID string

	// BaseURL is this kurra instance's own externally-reachable base
	// URL, baked into the OAuth redirect_uri registered with the
	// GitHub OAuth App — see enterprise/sso/routes.go's RegisterRoutes
	// doc for why this must be a fixed, operator-configured value
	// rather than derived per-request the way api.SelfBaseURL is used
	// elsewhere: GitHub checks the redirect_uri against exactly what
	// was registered when the App was created.
	BaseURL string

	// SessionMaxLifetime/SessionIdleTimeout bound the session a
	// successful login creates — see internal/session.Store.Create.
	// Sourced from
	// config.Config.SessionMaxLifetime/SessionIdleTimeout, which already
	// carry non-zero defaults, so this package applies none of its own.
	SessionMaxLifetime time.Duration
	SessionIdleTimeout time.Duration
}

func (cfg Config) callbackURL() string {
	return cfg.BaseURL + "/oauth/github/callback"
}

// Enabled reports whether cfg has enough set to actually run the flow —
// see internal/app/github_auth.go, which only wires a Handler up at all
// when this is true. A deployment with neither a join rule nor self-signup
// is a valid invite-only one: returning users and invitees sign in.
func (cfg Config) Enabled() bool {
	return cfg.ClientID != "" && cfg.ClientSecret != ""
}

// scope is the OAuth scope requested at sign-in; read:org only when a join
// rule needs the account's organization memberships.
func (cfg Config) scope() string {
	if cfg.Join.needsOrgs() {
		return "read:user user:email read:org"
	}
	return "read:user user:email"
}

// Handler holds every dependency the GitHub login flow needs.
type Handler struct {
	Store   Store
	Tenancy tenancy.Store
	Config  Config

	// Org resolves an organization's settings for signIn's
	// tenancy.EffectiveSettings lookup (an organization can override
	// Config.SessionMaxLifetime/
	// SessionIdleTimeout via its ordinary settings, same as any other
	// settings key). Required, like Tenancy — internal/app/github_auth.go
	// always wires a real org.Store, organizations aren't an
	// enterprise-only concept.
	Org org.Store

	// Sessions creates the browser session a successful login signs
	// into — see this package's doc comment. Required: internal/app/github_auth.go
	// only wires this Handler up at all once a session.Store exists,
	// since a login can no longer complete without one.
	Sessions session.Store

	// Audit records login/logout/session-creation events. Optional; nil (e.g. a test
	// Handler) just means those events go unrecorded, not an error.
	Audit *audit.Logger

	// httpClient talks to github.com/api.github.com; overridable by
	// tests, defaults to httpClient below otherwise.
	httpClient *http.Client

	// Tracer spans the login flow — the GitHub code-exchange and API
	// round trips are external calls with real latency and failure modes
	// that were previously invisible in any trace. nil is treated as a
	// genuine no-op tracer (see tracer()), same posture as enterprise/
	// sso.Handler.Tracer. Wired from internal/app/github_auth.go as
	// internal/observability.Providers.TracerProvider.Tracer(...).
	Tracer trace.Tracer

	// SeedRegistries, if set, gives a tenant created by self-signup its
	// default mirror registries. Best-effort: it logs its own failures.
	SeedRegistries func(ctx context.Context, tenantID string)

	// Entitlement, if set, supplies the license's member limit for seat
	// checks. Without one, seats are unlimited.
	Entitlement entitlement.Checker

	// MaxDeploymentTenants, if set, returns the live tenants the deployment
	// may hold before a new organization is refused (0 = unlimited).
	MaxDeploymentTenants func(ctx context.Context) (int, error)

	// SSOLinked, if set, reports whether an organization's IdP also signs in
	// as userID. A GitHub identity is never linked to such a user: the IdP's
	// owner chose the email that matched it.
	SSOLinked func(ctx context.Context, userID string) (bool, error)

	// OrgRole, if set, returns userID's role in organizationID, empty when it
	// has none. A returning user with no tenant who holds one signs in to an
	// organization session.
	OrgRole func(ctx context.Context, userID, organizationID string) (tenancy.OrgRole, error)
}

// ErrNoAccess is returned when a returning user holds neither a tenant
// membership nor an organization role, so there is nothing to sign in to.
var ErrNoAccess = errors.New("githubauth: the account has no tenant and no organization role")

// ErrSessionExpired is returned when a session would be minted from one
// that has already reached its absolute expiry.
var ErrSessionExpired = errors.New("githubauth: the session this was started from has expired; sign in again")

// ErrEmailClaimed is returned when the organization's user for a GitHub
// email is one an IdP of that organization signs in as.
var ErrEmailClaimed = errors.New("githubauth: this email belongs to an account that signs in through the organization's identity provider")

// endPriorAccess revokes userID's sessions and API tokens before a GitHub
// identity is linked to it. Linking makes the account the GitHub user's, and
// whoever reached it before (an IdP that asserted the email, or the owner of
// an organization created from such a session) must not keep a way in.
func (h *Handler) endPriorAccess(ctx context.Context, userID string) error {
	if h.Sessions != nil {
		if err := h.Sessions.RevokeAllForUser(ctx, userID); err != nil {
			return err
		}
	}
	if r, ok := h.Tenancy.(tenancy.TokenRevoker); ok {
		if _, err := r.RevokeTokensOfUser(ctx, userID); err != nil {
			return err
		}
	}
	return nil
}

// refuseSSOLinkedEmail returns ErrEmailClaimed when organizationID's user
// for email is one an IdP signs in as.
func (h *Handler) refuseSSOLinkedEmail(ctx context.Context, organizationID, email string) error {
	if h.SSOLinked == nil || email == "" {
		return nil
	}
	user, err := h.Tenancy.GetUserByEmail(ctx, organizationID, email)
	if errors.Is(err, tenancy.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	linked, err := h.SSOLinked(ctx, user.ID)
	if err != nil {
		return err
	}
	if linked {
		return ErrEmailClaimed
	}
	return nil
}

// tracer returns h.Tracer, or a genuine no-op tracer if it was never set
// — lets every call site below stay unconditional.
func (h *Handler) tracer() trace.Tracer {
	if h.Tracer != nil {
		return h.Tracer
	}
	return tracenoop.NewTracerProvider().Tracer("kurra/githubauth")
}

// secureCookies reports whether the login-flow cookies should carry the Secure
// attribute: they should whenever kurra is served over HTTPS, which its
// configured base URL says (a proxy may end TLS, so the connection cannot).
// A plain-HTTP base URL, local development, keeps them usable.
func (h *Handler) secureCookies() bool {
	return strings.HasPrefix(strings.ToLower(h.Config.BaseURL), "https://")
}

func (h *Handler) client() *http.Client {
	if h.httpClient != nil {
		return h.httpClient
	}
	return httpClient
}

// httpClient bounds every outbound call to GitHub — same
// dependency-light, explicit-timeout posture as every other outbound
// call in this codebase (see internal/cache's upstream timeouts).
var httpClient = &http.Client{Timeout: 10 * time.Second}

// oauthStateCookie holds a random CSRF token set at login-initiation and
// checked at callback — the standard OAuth2 state-parameter mitigation.
// Short-lived and HttpOnly; not a session cookie (kurra has none at this
// point in the flow — it's what this login is about to create).
const oauthStateCookie = "kurra_github_oauth_state"

// oauthNextCookie carries an optional post-login redirect target across
// the GitHub round trip, set by LoginHandler and consumed once by
// CallbackHandler — the same one-time-use shape as oauthStateCookie,
// just for "where to" instead of "is this really the request I sent".
// Exists so a flow that needs a *browser* to be signed in (today, just
// terraform_oauth.go's login.v1 bridge — see its package doc) can bounce
// an unauthenticated visitor here and land back where it started once
// they are.
const oauthNextCookie = "kurra_github_oauth_next"

// isSafeRedirectPath reports whether raw is safe to send the browser to
// after login — an app-relative path only, never something that could
// carry the browser off kurra's own origin (a scheme, a host, or a
// "//host"-style protocol-relative URL all read as absolute to a
// browser regardless of the leading character a naive check might stop
// at). ?next= ultimately comes from whatever redirected the browser here
// in the first place, so it's treated as untrusted input, not merely
// application config.
func isSafeRedirectPath(raw string) bool {
	if raw == "" || raw[0] != '/' || strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "\\") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" {
		return false
	}
	return true
}

// LoginHandler serves GET /oauth/github/login: redirects to GitHub's
// authorization endpoint.
//
// @Summary		GitHub login
// @Description	Redirects to GitHub's OAuth2 authorization endpoint, kurra's
// @Description	standard human sign-in flow.
// @Tags			auth
// @Param			next	query	string	false	"App-relative path to return to after sign-in, e.g. the page that triggered the login"
// @Produce		html
// @Success		302	"redirect to github.com/login/oauth/authorize"
// @Router			/oauth/github/login [get]
func (h *Handler) LoginHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		state := randomToken()
		// Lax: GitHub redirects back cross-site, so Strict would drop the cookie.
		c.SetSameSite(http.SameSiteLaxMode)
		secure := h.secureCookies()
		c.SetCookie(oauthStateCookie, state, 600, "/", "", secure, true)

		if next := c.Query("next"); isSafeRedirectPath(next) {
			c.SetCookie(oauthNextCookie, next, 600, "/", "", secure, true)
		}

		authURL := url.URL{Scheme: "https", Host: "github.com", Path: "/login/oauth/authorize"}
		authURL.RawQuery = url.Values{
			"client_id":    {h.Config.ClientID},
			"redirect_uri": {h.Config.callbackURL()},
			"scope":        {h.Config.scope()},
			"state":        {state},
		}.Encode()
		c.Redirect(http.StatusFound, authURL.String())
	}
}

// CallbackHandler serves GET /oauth/github/callback: validates the
// state cookie, exchanges the authorization code, fetches the
// authenticated account's identity, provisions/resolves the
// tenancy.User for it, and signs in (creates a session, sets its
// cookie, redirects into the app — see signIn).
//
// @Summary		GitHub login callback
// @Description	Exchanges the authorization code, fetches the account's identity from
// @Description	the GitHub API, provisions/resolves the kurra user for it, and signs in.
// @Tags			auth
// @Produce		html
// @Param			code	query	string	true	"Authorization code from GitHub"
// @Param			state	query	string	true	"Must match the state set at /oauth/github/login"
// @Success		302	"signed in: redirects into the app with a session cookie set"
// @Failure		400	{string}	string	"invalid state, denied authorization, or code exchange failed"
// @Router			/oauth/github/callback [get]
func (h *Handler) CallbackHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, span := h.tracer().Start(c.Request.Context(), "githubauth.callback")
		defer span.End()

		// Re-validated here (not just trusted from LoginHandler's own
		// check) in case a browser carries a next cookie set by an older
		// kurra version, or one an attacker set directly rather than
		// through this flow's own LoginHandler. Read before the state
		// check so a failure can go back to the console that started the
		// sign-in; cleared (one-time use) once the state is accepted.
		next := ""
		if v, err := c.Cookie(oauthNextCookie); err == nil && isSafeRedirectPath(v) {
			next = v
		}

		cookieState, err := c.Cookie(oauthStateCookie)
		if err != nil || cookieState == "" || subtle.ConstantTimeCompare([]byte(cookieState), []byte(c.Query("state"))) != 1 {
			span.SetStatus(codes.Error, "invalid or missing oauth state")
			h.recordAuthFailure(ctx, c, "invalid_oauth_state", nil)
			if redirectFailure(c, next, failInvalidState) {
				return
			}
			c.String(http.StatusBadRequest, "invalid or missing oauth state")
			return
		}
		c.SetSameSite(http.SameSiteLaxMode)
		c.SetCookie(oauthStateCookie, "", -1, "/", "", h.secureCookies(), true) // one-time use
		c.SetCookie(oauthNextCookie, "", -1, "/", "", h.secureCookies(), true)  // one-time use

		if errParam := c.Query("error"); errParam != "" {
			span.SetStatus(codes.Error, "github authorization denied: "+errParam)
			if redirectFailure(c, next, failureCodeForProviderError(errParam)) {
				return
			}
			c.String(http.StatusBadRequest, "github authorization denied: %s", errParam)
			return
		}

		accessToken, err := h.exchangeCode(ctx, c.Query("code"))
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			h.recordAuthFailure(ctx, c, "code_exchange_failed", nil)
			if redirectFailure(c, next, failExchange) {
				return
			}
			c.String(http.StatusBadRequest, "code exchange failed: %v", err)
			return
		}

		acct, err := h.fetchIdentity(ctx, accessToken)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			if redirectFailure(c, next, failIdentity) {
				return
			}
			c.String(http.StatusBadGateway, "fetching github identity failed: %v", err)
			return
		}
		subject, email, profile := acct.Subject, acct.Email, acct.Profile

		userID, tenantID, err := h.provision(ctx, acct)
		if errors.Is(err, ErrSignupDisabled) {
			span.SetAttributes(attribute.String("githubauth.outcome", "signup_disabled"))
			h.recordAuthFailure(ctx, c, "signup_disabled", map[string]any{
				"github_login": safeLogin(profile.Login), "github_subject": subject,
			})
			if redirectFailure(c, next, failSignupOff) {
				return
			}
			c.String(http.StatusForbidden, "no account exists for this GitHub login, and self-signup is not enabled on this deployment")
			return
		}
		if errors.Is(err, ErrEmailRequired) {
			span.SetAttributes(attribute.String("githubauth.outcome", "email_required"))
			if redirectFailure(c, next, failEmailRequired) {
				return
			}
			c.String(http.StatusForbidden, "%s", ErrEmailRequired.Error())
			return
		}
		if errors.Is(err, ErrEmailClaimed) {
			span.SetAttributes(attribute.String("githubauth.outcome", "email_claimed"))
			c.String(http.StatusForbidden, "%s", ErrEmailClaimed.Error())
			return
		}
		if errors.Is(err, ErrNoAccess) {
			h.recordAuthFailure(ctx, c, "no_access", map[string]any{
				"github_login": safeLogin(profile.Login), "github_subject": subject,
			})
			c.String(http.StatusForbidden, "this account has no tenant and no organization role; ask an organization owner to add you")
			return
		}
		var seatErr *tenancy.SeatLimitError
		if errors.As(err, &seatErr) {
			span.SetAttributes(attribute.String("githubauth.outcome", "seat_limit"))
			if redirectFailure(c, next, failSeatLimit) {
				return
			}
			c.String(http.StatusForbidden, "this organization has reached its member limit; ask an administrator to free a seat")
			return
		}
		if errors.Is(err, ErrOnboardingRequired) {
			token := SignOnboardingToken(OnboardingToken{
				Subject:   subject,
				Email:     email,
				Login:     profile.Login,
				Name:      profile.Name,
				AvatarURL: profile.AvatarURL,
			})
			// In the fragment so the token reaches no server, proxy or log.
			c.Redirect(http.StatusFound, "/dashboard/onboarding#token="+url.QueryEscape(token))
			return
		}
		if errors.Is(err, ErrSelectOrganizationRequired) {
			token := SignSelectOrganizationToken(SelectOrganizationToken{
				Subject:   subject,
				Email:     email,
				Login:     profile.Login,
				Name:      profile.Name,
				AvatarURL: profile.AvatarURL,
			})
			// The console's select-organization page takes the token from here.
			c.Redirect(http.StatusFound, "/dashboard/select-organization#token="+url.QueryEscape(token))
			return
		}
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			writeLoginInternalError(c, err, "github oauth: provisioning user failed", next)
			return
		}
		span.SetAttributes(attribute.String("tenant_id", tenantID))
		h.signIn(c, userID, tenantID, profile, next)
	}
}

// internalErrorPage is the fixed, generic page every unexpected
// server-side failure in this login flow renders — see
// writeInternalErrorPage. Self-contained (no external CSS/JS) since
// nothing guarantees the rest of kurra's asset pipeline is reachable
// when this fires.
const internalErrorPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>kurra</title>
<style>
  :root { color-scheme: light dark; }
  body {
    margin: 0;
    min-height: 100vh;
    display: flex;
    align-items: center;
    justify-content: center;
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
    background: #f7f7f8;
    color: #1a1a1a;
  }
  @media (prefers-color-scheme: dark) {
    body { background: #121212; color: #e6e6e6; }
  }
  .card { max-width: 28rem; padding: 2rem; text-align: center; }
  .brand { margin-bottom: 1.5rem; font-size: 1.1rem; font-weight: 600; letter-spacing: 0.02em; opacity: 0.7; }
  h1 { margin: 0 0 0.5rem; font-size: 1.25rem; }
  p { margin: 0; font-size: 0.95rem; opacity: 0.7; }
</style>
</head>
<body>
  <div class="card">
    <div class="brand">kurra</div>
    <h1>Something went wrong</h1>
    <p>Sign-in couldn't be completed. Please try again, and contact your administrator if the problem continues.</p>
  </div>
</body>
</html>`

// writeInternalErrorPage renders internalErrorPage for a 500 — never the
// real err, which (a DB constraint violation, a bug) can carry
// schema/query detail no visitor should see. The real cause goes to the
// server log only, keyed by action (a short, static description of what
// failed, e.g. "github oauth: provisioning user failed"). Mirrors
// contributing/api.md §4's same rule for the JSON admin API
// (api.WriteInternalError) — this flow is browser-only HTML, never a
// programmatic JSON caller, so it gets its own branded page instead of
// that package's JSON envelope.
func writeInternalErrorPage(c *gin.Context, err error, action string) {
	slog.ErrorContext(c.Request.Context(), action, "error", err)
	c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	c.Data(http.StatusInternalServerError, "text/html; charset=utf-8", []byte(internalErrorPage))
}

// githubTokenResponse is POST login/oauth/access_token's JSON body
// (Accept: application/json — GitHub defaults to
// application/x-www-form-urlencoded otherwise).
type githubTokenResponse struct {
	AccessToken      string `json:"access_token"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func (h *Handler) exchangeCode(ctx context.Context, code string) (token string, err error) {
	ctx, span := h.tracer().Start(ctx, "githubauth.exchange_code")
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()

	if code == "" {
		return "", errors.New("missing code")
	}
	form := url.Values{
		"client_id":     {h.Config.ClientID},
		"client_secret": {h.Config.ClientSecret},
		"code":          {code},
		"redirect_uri":  {h.Config.callbackURL()},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://github.com/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := h.client().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	var body githubTokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", fmt.Errorf("decode token response: %w", err)
	}
	if body.Error != "" {
		return "", fmt.Errorf("%s: %s", body.Error, body.ErrorDescription)
	}
	if body.AccessToken == "" {
		return "", errors.New("no access_token in response")
	}
	return body.AccessToken, nil
}

// githubUser is the subset of GET /user this needs. Email is a pointer:
// GitHub sends JSON null, not "", when the account's email is private —
// fetchIdentity falls back to /user/emails in that case. Login/Name/
// AvatarURL feed Profile; a null "name" (GitHub allows an account to
// have none) just decodes to "", same as any other unset display field.
type githubUser struct {
	ID        int64   `json:"id"`
	Login     string  `json:"login"`
	Name      string  `json:"name"`
	AvatarURL string  `json:"avatar_url"`
	Email     *string `json:"email"`
}

// githubEmail is one entry of GET /user/emails.
type githubEmail struct {
	Email    string `json:"email"`
	Primary  bool   `json:"primary"`
	Verified bool   `json:"verified"`
}

// ghAccount is what a sign-in learned about the GitHub account.
type ghAccount struct {
	Subject string // GitHub's numeric user id, decimal string
	Profile Profile
	// Email is the address to provision with: a verified one whenever GitHub
	// listed the account's addresses, else (an outage, or no user:email
	// grant) the public profile address, else "".
	Email string
	// VerifiedEmails are the addresses GitHub lists as verified; empty when
	// the listing was unavailable.
	VerifiedEmails []string
	// AccessToken is the account's OAuth token; never logged or traced.
	AccessToken string
}

// githubStatusError is a GitHub API answer with an unexpected status.
type githubStatusError struct {
	Status int
	URL    string
}

func (e *githubStatusError) Error() string {
	return fmt.Sprintf("%s: unexpected status %d", e.URL, e.Status)
}

// fetchIdentity calls the GitHub API as accessToken's account: its stable
// numeric ID, display Profile (login/name/avatar, never permission-gated) and
// best-effort email. The email is checked against /user/emails so an unverified
// public address is never used; an account that releases no usable address can
// still log in, it just has none on file (matching enterprise/sso's OIDC
// posture for an IdP that omits the email claim). When a join rule matches on
// email domains, a failed /user/emails call is an error rather than a silent
// deny.
func (h *Handler) fetchIdentity(ctx context.Context, accessToken string) (ghAccount, error) {
	var user githubUser
	if err := h.githubGet(ctx, accessToken, "https://api.github.com/user", &user); err != nil {
		return ghAccount{}, err
	}
	if user.ID == 0 {
		return ghAccount{}, errors.New("github user response had no id")
	}
	acct := ghAccount{
		Subject:     strconv.FormatInt(user.ID, 10),
		Profile:     Profile{Login: user.Login, Name: user.Name, AvatarURL: user.AvatarURL},
		AccessToken: accessToken,
	}
	public := ""
	if user.Email != nil {
		public = strings.TrimSpace(*user.Email)
	}

	var emails []githubEmail
	if err := h.githubGet(ctx, accessToken, "https://api.github.com/user/emails", &emails); err != nil {
		if len(h.Config.Join.EmailDomains) > 0 {
			return ghAccount{}, err
		}
		// user:email scope not granted, or the call otherwise failed —
		// not fatal, this account just logs in with what /user released.
		acct.Email = public
		return acct, nil
	}
	var primary, anyVerified string
	for _, e := range emails {
		if !e.Verified {
			continue
		}
		acct.VerifiedEmails = append(acct.VerifiedEmails, e.Email)
		if e.Primary && primary == "" {
			primary = e.Email
		}
		if anyVerified == "" {
			anyVerified = e.Email
		}
	}
	switch {
	case public != "" && slices.ContainsFunc(acct.VerifiedEmails, func(v string) bool { return strings.EqualFold(v, public) }):
		acct.Email = public
	case primary != "":
		acct.Email = primary
	default:
		acct.Email = anyVerified
	}
	return acct, nil
}

// safeLogin returns login when it is a well-formed GitHub login, else "?",
// so it is safe to embed in a log or audit line.
func safeLogin(login string) string {
	if githubLoginPattern.MatchString(login) {
		return login
	}
	return "?"
}

func (h *Handler) githubGet(ctx context.Context, accessToken, rawURL string, out any) (err error) {
	ctx, span := h.tracer().Start(ctx, "githubauth.api_get", trace.WithAttributes(attribute.String("http.url", rawURL)))
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	// GitHub's API rejects requests with no User-Agent.
	req.Header.Set("User-Agent", "kurra")

	resp, err := h.client().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	span.SetAttributes(attribute.Int("http.status_code", resp.StatusCode))
	if resp.StatusCode != http.StatusOK {
		return &githubStatusError{Status: resp.StatusCode, URL: rawURL}
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// provision resolves subject+email to the tenancy.User to sign in as (and
// a tenant they belong to), provisioning a new User + Membership +
// Identity on first login. A GitHub subject with exactly one Identity
// signs into any one live tenant that User has membership in, resolved
// live via ListTenantsForUserInOrg rather than assumed fixed — under
// AllowSignup, a returning user's tenant is one they (or another
// self-signup) created, not the deployment default, and a User can hold
// membership in more than one tenant of its own organization (the
// existing org/tenant switcher covers moving between the rest). A
// subject with Identity rows in more than one organization (see
// Identity's doc on fan-out) returns ErrSelectOrganizationRequired
// instead of silently picking one. A brand-new identity lands in
// Config.DefaultTenantID/DefaultRole only when Config.Join admits it
// (provisionIntoDefaultTenant). Otherwise it gets ErrOnboardingRequired when
// it holds an invite bound to its GitHub id or AllowSignup is set, and
// ErrSignupDisabled when neither. Mirrors enterprise/sso.Handler.provision —
// see its doc for the same one-fixed-role rationale on the
// DefaultTenantID path.
func (h *Handler) provision(ctx context.Context, acct ghAccount) (userID, tenantID string, err error) {
	subject, email, profile := acct.Subject, acct.Email, acct.Profile
	ctx, span := h.tracer().Start(ctx, "githubauth.provision")
	defer func() {
		if err != nil && !errors.Is(err, ErrSignupDisabled) {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()

	identities, err := h.Store.ListIdentitiesBySubject(ctx, subject)
	if err != nil {
		return "", "", err
	}

	switch len(identities) {
	case 0:
		if email == "" {
			span.SetAttributes(attribute.String("githubauth.outcome", "email_required"))
			return "", "", ErrEmailRequired
		}
		if h.Config.OwnerClaimTenantID != "" {
			userID, err := h.claimOwner(ctx, subject, email, profile)
			if err != nil {
				return "", "", err
			}
			if userID != "" {
				span.SetAttributes(attribute.String("githubauth.outcome", "owner_claimed"))
				return userID, h.Config.OwnerClaimTenantID, nil
			}
		}
		if h.Config.DefaultTenantID != "" && h.Config.Join.Configured() {
			rule, joinEmail, err := h.joinAllowed(ctx, acct)
			if err != nil {
				return "", "", err
			}
			if rule != "" {
				span.SetAttributes(attribute.String("githubauth.outcome", "new_user_default_tenant"), attribute.String("githubauth.join_rule", rule))
				slog.InfoContext(ctx, "github join admitted", "rule", rule, "login", safeLogin(profile.Login), "subject", subject)
				return h.provisionIntoDefaultTenant(ctx, subject, joinEmail, profile)
			}
		}
		// A pending invite never provisions here: it is surfaced on the
		// onboarding screen and joined only by an explicit AcceptInvite.
		invited, err := h.pendingInvite(ctx, acct)
		if err != nil {
			return "", "", err
		}
		if invited || h.Config.AllowSignup {
			span.SetAttributes(attribute.String("githubauth.outcome", "onboarding_required"))
			return "", "", ErrOnboardingRequired
		}
		span.SetAttributes(attribute.String("githubauth.outcome", "signup_disabled"))
		return "", "", ErrSignupDisabled
	case 1:
		if err := h.Store.UpdateProfile(ctx, subject, profile); err != nil {
			slog.WarnContext(ctx, "refreshing github profile metadata failed", "external_subject", subject, "error", err)
		}
		user, err := h.Tenancy.GetUser(ctx, identities[0].TenancyUserID)
		if err != nil {
			return "", "", err
		}
		tenants, err := h.Tenancy.ListTenantsForUserInOrg(ctx, user.ID, user.OrganizationID, tenancy.TenantListFilter{Limit: 1})
		if err != nil {
			return "", "", err
		}
		if len(tenants.Records) == 0 {
			// No tenant: an organization role still signs in, to the
			// organization alone.
			if h.OrgRole != nil {
				role, err := h.OrgRole(ctx, user.ID, user.OrganizationID)
				if err != nil {
					return "", "", err
				}
				if role != "" {
					span.SetAttributes(attribute.String("githubauth.outcome", "organization_session"))
					return user.ID, "", nil
				}
			}
			span.SetAttributes(attribute.String("githubauth.outcome", "no_access"))
			return "", "", ErrNoAccess
		}
		span.SetAttributes(attribute.String("githubauth.outcome", "existing_user"))
		return user.ID, tenants.Records[0].ID, nil
	default:
		// Fanned out across more than one organization — see Identity's
		// doc. Still worth refreshing display metadata before bouncing
		// to the select-organization screen.
		if err := h.Store.UpdateProfile(ctx, subject, profile); err != nil {
			slog.WarnContext(ctx, "refreshing github profile metadata failed", "external_subject", subject, "error", err)
		}
		span.SetAttributes(attribute.String("githubauth.outcome", "select_organization_required"))
		return "", "", ErrSelectOrganizationRequired
	}
}

// provisionIntoDefaultTenant provisions a brand-new GitHub login that
// Config.Join admitted into the one fixed Config.DefaultTenantID/DefaultRole.
// Reuses an existing User for email
// within that tenant's organization rather than blindly inserting — the
// organization may already have a User for this email (e.g. an admin
// created one directly) since CreateUser's uniqueness is now per
// organization, not per tenant (see tenancy.User's doc).
func (h *Handler) provisionIntoDefaultTenant(ctx context.Context, subject, email string, profile Profile) (userID, tenantID string, err error) {
	tenant, err := h.Tenancy.GetTenant(ctx, h.Config.DefaultTenantID)
	if err != nil {
		return "", "", err
	}
	if err := h.refuseSSOLinkedEmail(ctx, tenant.OrganizationID, email); err != nil {
		return "", "", err
	}
	user, err := h.joinTenant(ctx, tenant, email, h.Config.DefaultRole)
	if err != nil {
		return "", "", err
	}
	if err := h.endPriorAccess(ctx, user.ID); err != nil {
		return "", "", err
	}
	if _, err := h.Store.CreateIdentity(ctx, subject, user.ID, tenant.OrganizationID, profile); err != nil {
		return "", "", err
	}
	return user.ID, h.Config.DefaultTenantID, nil
}

// claimOwner makes a brand-new GitHub account the owner of
// Config.OwnerClaimTenantID's organization when it has none yet. Returns
// an empty userID when the organization already has an owner.
func (h *Handler) claimOwner(ctx context.Context, subject, email string, profile Profile) (userID string, err error) {
	claimer, ok := h.Tenancy.(tenancy.OwnerClaimer)
	if !ok {
		return "", nil
	}
	tenant, err := h.Tenancy.GetTenant(ctx, h.Config.OwnerClaimTenantID)
	if err != nil {
		return "", err
	}
	if err := h.refuseSSOLinkedEmail(ctx, tenant.OrganizationID, email); err != nil {
		return "", err
	}
	user, claimed, err := claimer.ClaimOrganizationOwner(ctx, tenant.ID, email)
	if err != nil || !claimed {
		return "", err
	}
	if err := h.endPriorAccess(ctx, user.ID); err != nil {
		return "", err
	}
	if _, err := h.Store.CreateIdentity(ctx, subject, user.ID, tenant.OrganizationID, profile); err != nil {
		return "", err
	}
	slog.InfoContext(ctx, "github sign-in claimed the organization's owner", "login", safeLogin(profile.Login), "subject", subject, "organization_id", tenant.OrganizationID)
	if h.Audit != nil {
		if err := h.Audit.Record(ctx, audit.Event{
			Actor:    user.ID,
			Action:   audit.ActionOrganizationOwnerClaim,
			TenantID: tenant.ID,
			Metadata: map[string]any{
				"github_login":    profile.Login,
				"github_subject":  subject,
				"organization_id": tenant.OrganizationID,
			},
		}); err != nil {
			slog.WarnContext(ctx, "audit record failed", "err", err)
		}
	}
	return user.ID, nil
}

// HasVerifiedEmail reports whether userID's email is one GitHub
// verified: only a user provisioned through GitHub sign-in qualifies (its
// email is always a verified one, see fetchIdentity). Cross-organization
// matching by email relies on this; emails asserted by SSO IdPs or typed
// by an admin never qualify.
func (h *Handler) HasVerifiedEmail(ctx context.Context, userID string) (bool, error) {
	when, ok, err := h.VerifiedEmailSince(ctx, userID)
	_ = when
	return ok, err
}

// VerifiedEmailSince reports whether userID has a linked GitHub identity
// and, if so, when that identity was created. Cross-org matching requires
// the acting session to be no older than this: a session whose lineage
// predates the identity it would match on (a pivot through a freshly
// minted identity) cannot use it.
func (h *Handler) VerifiedEmailSince(ctx context.Context, userID string) (time.Time, bool, error) {
	if h == nil || h.Store == nil {
		return time.Time{}, false, nil
	}
	identity, err := h.Store.GetIdentityByUserID(ctx, userID)
	if errors.Is(err, ErrNotFound) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return identity.CreatedAt, true, nil
}

// joinTenant finds or creates the organization's user for email and
// grants role in tenant, within the organization's seat limit. Refuses an
// empty email.
func (h *Handler) joinTenant(ctx context.Context, tenant tenancy.Tenant, email string, role tenancy.Role) (tenancy.User, error) {
	if email == "" {
		return tenancy.User{}, ErrEmailRequired
	}
	p := tenancy.AddMemberParams{OrganizationID: tenant.OrganizationID, TenantID: tenant.ID, Email: email, Role: role}
	user, err := tenancy.AddMemberWithinLimit(ctx, h.Tenancy, h.Entitlement, p)
	if errors.Is(err, tenancy.ErrMemberExists) {
		return h.Tenancy.GetUserByEmail(ctx, tenant.OrganizationID, email)
	}
	return user, err
}

// provisionFromInvite lands a brand-new GitHub identity in invite's
// tenant/role (get-or-create User as provisionIntoDefaultTenant does) and
// consumes the invite. Only reached through AcceptInvite, never from a
// bare sign-in.
func (h *Handler) provisionFromInvite(ctx context.Context, subject, email string, profile Profile, invite tenancy.Invite) (userID, tenantID string, err error) {
	tenant, err := h.Tenancy.GetTenant(ctx, invite.TenantID)
	if err != nil {
		return "", "", err
	}
	if err := h.refuseSSOLinkedEmail(ctx, tenant.OrganizationID, email); err != nil {
		return "", "", err
	}
	if email == "" {
		return "", "", ErrEmailRequired
	}
	// Consume first: a revoked, withdrawn or expired invite, or a second
	// accept, stops here and joins no one.
	if err := h.claimInvite(ctx, invite.ID); err != nil {
		return "", "", err
	}
	defer func() {
		if err != nil {
			h.releaseInvite(ctx, invite.ID)
		}
	}()
	// A consumed invite no longer counts as a seat, so the join is.
	user, err := h.joinTenant(ctx, tenant, email, invite.Role)
	if err != nil {
		return "", "", err
	}
	if err := h.endPriorAccess(ctx, user.ID); err != nil {
		return "", "", err
	}
	if _, err := h.Store.CreateIdentity(ctx, subject, user.ID, tenant.OrganizationID, profile); err != nil {
		return "", "", err
	}
	return user.ID, invite.TenantID, nil
}

// claimInvite consumes inviteID, the gate of an accept: ErrInviteNotFound
// when it was revoked, withdrawn, expired or taken by another accept.
func (h *Handler) claimInvite(ctx context.Context, inviteID string) error {
	if err := h.Tenancy.ConsumeInvite(ctx, inviteID); err != nil {
		if errors.Is(err, tenancy.ErrNotFound) {
			return ErrInviteNotFound
		}
		return err
	}
	return nil
}

// releaseInvite hands a claimed invite back after a failed accept, so a
// transient failure doesn't burn it. Best effort: the accept's own error
// is the one reported.
func (h *Handler) releaseInvite(ctx context.Context, inviteID string) {
	restorer, ok := h.Tenancy.(tenancy.InviteRestorer)
	if !ok {
		return
	}
	if err := restorer.RestoreInvite(context.WithoutCancel(ctx), inviteID); err != nil {
		slog.WarnContext(ctx, "github oauth: restoring a claimed invite failed", "invite_id", inviteID, "err", err)
	}
}

// postLoginRedirectPath is where a successful login sends the browser:
// the web console (see internal/api/spa.go).
const postLoginRedirectPath = "/dashboard/"

// signIn creates a session for userID, sets its cookie, and redirects
// the browser into the app — the terminal step of a login ceremony. It
// has no JSON-vs-HTML content negotiation: CallbackHandler is only ever hit by
// a browser mid-OAuth-redirect, never a programmatic JSON caller.
// redirectPath, when non-empty (CallbackHandler's validated next
// cookie), sends the browser back there instead of
// postLoginRedirectPath — how a visitor who arrived here mid-login for
// something other than the dashboard (today, just terraform_oauth.go's
// login.v1 bridge) ends up back where they started, now signed in.
// profile is used only to put a human-readable handle in the audit
// record instead of a bare userID. tenantID is provision's result, not
// necessarily Config.DefaultTenantID — a self-signup login's tenant is
// one just created for them (see provisionNewOrganization).
func (h *Handler) signIn(c *gin.Context, userID, tenantID string, profile Profile, redirectPath string) {
	if err := h.createSession(c, userID, tenantID, profile, time.Time{}, session.Origin{}); err != nil {
		writeLoginInternalError(c, err, "github oauth: creating session failed", redirectPath)
		return
	}

	target := postLoginRedirectPath
	if redirectPath != "" {
		target = redirectPath
	}
	c.Redirect(http.StatusFound, target)
}

// createSession is signIn's cookie-setting core, factored out so
// onboarding.go's JSON endpoints (CompleteOnboarding,
// CompleteSelectOrganization) can create a session too without also
// getting signIn's HTML-redirect response — those write their own JSON
// body instead, matching every other POST action in this codebase.
//
// notAfter, when set, caps the session's absolute lifetime: a session minted
// from another one ends no later than it. origin is the sign-in this session
// descends from (a derived session inherits its parent's auth time and root
// user); the zero Origin mints a fresh lineage at now.
func (h *Handler) createSession(c *gin.Context, userID, tenantID string, profile Profile, notAfter time.Time, origin session.Origin) error {
	ctx, span := h.tracer().Start(c.Request.Context(), "githubauth.create_session", trace.WithAttributes(attribute.String("tenant_id", tenantID)))
	defer span.End()

	// An organization can override the configured session lifetimes via
	// its ordinary settings. A lookup failure here isn't fatal to the
	// login — it just means this session falls back to Config's fixed
	// defaults.
	maxLifetime, idleTimeout := h.Config.SessionMaxLifetime, h.Config.SessionIdleTimeout
	if settings, err := tenancy.SessionSettings(ctx, h.Tenancy, h.Org, userID, tenantID); err == nil {
		maxLifetime, idleTimeout = session.ResolveLifetimes(settings, h.Config.SessionMaxLifetime, h.Config.SessionIdleTimeout)
	} else {
		slog.WarnContext(ctx, "resolving effective settings for session lifetimes failed — using configured defaults",
			"tenant_id", tenantID, "error", err)
	}
	if !notAfter.IsZero() {
		remaining := time.Until(notAfter)
		if remaining <= 0 {
			return ErrSessionExpired
		}
		maxLifetime = min(maxLifetime, remaining)
	}

	plaintext, sess, err := session.CreateFrom(ctx, h.Sessions, userID, tenantID,
		c.Request.UserAgent(), c.ClientIP(), maxLifetime, idleTimeout, origin)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	c.SetSameSite(http.SameSiteLaxMode)
	// Secure always, no http:// carve-out — unlike oauthStateCookie
	// above, this cookie carries real session authority.
	maxAge := int(time.Until(sess.ExpiresAt).Seconds())
	c.SetCookie(session.CookieName, plaintext, maxAge, "/", "", true, true)

	if h.Audit != nil {
		meta := map[string]any{
			"method": "github", "session_id": sess.ID,
			"ip": c.ClientIP(), "user_agent": c.Request.UserAgent(),
		}
		if profile.Login != "" {
			meta["github_login"] = profile.Login
		}
		event := audit.Event{
			Actor: userID, Action: audit.ActionSessionCreate, TenantID: tenantID,
			Metadata: meta,
		}
		if err := h.Audit.Record(ctx, event); err != nil {
			slog.WarnContext(ctx, "audit record failed", "err", err)
		}
	}
	return nil
}

// recordAuthFailure logs a rejected GitHub OAuth callback (bad/missing
// state, a code exchange GitHub itself refused) — PCI-DSS 10.2.4's
// "invalid logical access attempts". No identity is known yet at either
// call site (that's exactly why the attempt is worth logging), so Actor/
// TenantID stay empty; never logs the state/code value itself, only the
// reason and request-origin context. reason is a short, stable code; extra,
// which may be nil, adds to the event's metadata.
func (h *Handler) recordAuthFailure(ctx context.Context, c *gin.Context, reason string, extra map[string]any) {
	if h.Audit == nil {
		return
	}
	meta := map[string]any{
		"method": "github", "reason": reason,
		"ip": c.ClientIP(), "user_agent": c.Request.UserAgent(),
	}
	maps.Copy(meta, extra)
	event := audit.Event{
		Action:   audit.ActionAuthFailure,
		Metadata: meta,
	}
	if err := h.Audit.Record(ctx, event); err != nil {
		slog.WarnContext(ctx, "audit record failed", "err", err)
	}
}

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failing is unrecoverable
	}
	return hex.EncodeToString(b)
}
