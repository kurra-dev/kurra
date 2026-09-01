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
// A login ends in an ordinary auth.Token — the same "no session, no web
// console, hand the caller their token exactly once" shape as
// internal/api/terraform_oauth.go and enterprise/sso.Handler; see
// either's package doc for why that's the right terminal step here
// rather than a simplified stand-in for something bigger.
//
// Unlike enterprise/sso's per-organization, multi-provider Connection,
// kurra has exactly one GitHub OAuth App per deployment (Config,
// sourced from KURRA_GITHUB_* env vars — see cmd/kurra/github_auth.go)
// — everyone who successfully authenticates is provisioned into the
// same fixed tenant/role. An operator who needs different GitHub
// accounts mapped to different tenants, or a non-GitHub IdP, needs
// enterprise/sso instead.
package githubauth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// ErrNotFound is returned by Store.GetIdentity when no identity matches.
var ErrNotFound = errors.New("githubauth: not found")

// Identity maps one GitHub account (by its stable numeric user ID, not
// its login — a GitHub login/username can be renamed, the ID never
// changes) to the tenancy.User provisioned for it on first login.
type Identity struct {
	ExternalSubject string // GitHub's numeric user id, decimal string
	TenancyUserID   string
	CreatedAt       time.Time
}

// Store persists the identity mapping so a returning GitHub account
// reuses the same tenancy.User rather than provisioning a new one on
// every login.
type Store interface {
	GetIdentity(ctx context.Context, externalSubject string) (Identity, error)
	CreateIdentity(ctx context.Context, externalSubject, tenancyUserID string) (Identity, error)
}

// Config configures kurra's one deployment-wide GitHub OAuth App — see
// the package doc for why this is a single fixed config rather than
// enterprise/sso's per-organization Connection.
type Config struct {
	ClientID     string
	ClientSecret string

	// DefaultTenantID/DefaultRole are where every successful GitHub
	// login is provisioned — the same one-fixed-role simplification
	// enterprise/sso.Connection.DefaultRole applies per-connection,
	// applied deployment-wide here since there's only one connection.
	DefaultTenantID string
	DefaultRole     tenancy.Role

	// BaseURL is this kurra instance's own externally-reachable base
	// URL, baked into the OAuth redirect_uri registered with the
	// GitHub OAuth App — see enterprise/sso/routes.go's RegisterRoutes
	// doc for why this must be a fixed, operator-configured value
	// rather than derived per-request the way api.SelfBaseURL is used
	// elsewhere: GitHub checks the redirect_uri against exactly what
	// was registered when the App was created.
	BaseURL string
}

func (cfg Config) callbackURL() string {
	return cfg.BaseURL + "/oauth/github/callback"
}

// Enabled reports whether cfg has enough set to actually run the flow —
// see cmd/kurra/github_auth.go, which only wires a Handler up at all
// when this is true.
func (cfg Config) Enabled() bool {
	return cfg.ClientID != "" && cfg.ClientSecret != "" && cfg.DefaultTenantID != ""
}

// Handler holds every dependency the GitHub login flow needs.
type Handler struct {
	Store   Store
	Tokens  auth.TokenStore
	Tenancy tenancy.Store
	Config  Config

	// httpClient talks to github.com/api.github.com; overridable by
	// tests, defaults to httpClient below otherwise.
	httpClient *http.Client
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
// Short-lived and HttpOnly; not a session cookie (kurra has none).
const oauthStateCookie = "kurra_github_oauth_state"

// LoginHandler serves GET /oauth/github/login: redirects to GitHub's
// authorization endpoint.
//
// @Summary		GitHub login
// @Description	Redirects to GitHub's OAuth2 authorization endpoint. See
// @Description	internal/githubauth's package doc — kurra's OSS-baseline human login.
// @Tags			auth
// @Produce		html
// @Success		302	"redirect to github.com/login/oauth/authorize"
// @Router			/oauth/github/login [get]
func (h *Handler) LoginHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		state := randomToken()
		c.SetCookie(oauthStateCookie, state, 600, "/", "", false, true)

		authURL := url.URL{Scheme: "https", Host: "github.com", Path: "/login/oauth/authorize"}
		authURL.RawQuery = url.Values{
			"client_id":    {h.Config.ClientID},
			"redirect_uri": {h.Config.callbackURL()},
			"scope":        {"read:user user:email"},
			"state":        {state},
		}.Encode()
		c.Redirect(http.StatusFound, authURL.String())
	}
}

// CallbackHandler serves GET /oauth/github/callback: validates the
// state cookie, exchanges the authorization code, fetches the
// authenticated account's identity, and provisions/mints a token for
// it.
//
// @Summary		GitHub login callback
// @Description	Exchanges the authorization code, fetches the account's identity from
// @Description	the GitHub API, and provisions/mints a kurra token for it.
// @Tags			auth
// @Produce		html
// @Param			code	query	string	true	"Authorization code from GitHub"
// @Param			state	query	string	true	"Must match the state set at /oauth/github/login"
// @Success		200	{string}	string	"Signed in — API token rendered once"
// @Failure		400	{string}	string	"invalid state, denied authorization, or code exchange failed"
// @Router			/oauth/github/callback [get]
func (h *Handler) CallbackHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()

		cookieState, err := c.Cookie(oauthStateCookie)
		if err != nil || cookieState == "" || cookieState != c.Query("state") {
			c.String(http.StatusBadRequest, "invalid or missing oauth state")
			return
		}
		c.SetCookie(oauthStateCookie, "", -1, "/", "", false, true) // one-time use

		if errParam := c.Query("error"); errParam != "" {
			c.String(http.StatusBadRequest, "github authorization denied: %s", errParam)
			return
		}

		accessToken, err := h.exchangeCode(ctx, c.Query("code"))
		if err != nil {
			c.String(http.StatusBadRequest, "code exchange failed: %v", err)
			return
		}

		subject, email, err := h.fetchIdentity(ctx, accessToken)
		if err != nil {
			c.String(http.StatusBadGateway, "fetching github identity failed: %v", err)
			return
		}

		token, err := h.provision(ctx, subject, email)
		if err != nil {
			c.String(http.StatusInternalServerError, "provisioning failed: %v", err)
			return
		}
		renderIssuedToken(c, token)
	}
}

// githubTokenResponse is POST login/oauth/access_token's JSON body
// (Accept: application/json — GitHub defaults to
// application/x-www-form-urlencoded otherwise).
type githubTokenResponse struct {
	AccessToken      string `json:"access_token"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func (h *Handler) exchangeCode(ctx context.Context, code string) (string, error) {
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
	defer resp.Body.Close()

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
// fetchIdentity falls back to /user/emails in that case.
type githubUser struct {
	ID    int64   `json:"id"`
	Email *string `json:"email"`
}

// githubEmail is one entry of GET /user/emails.
type githubEmail struct {
	Email    string `json:"email"`
	Primary  bool   `json:"primary"`
	Verified bool   `json:"verified"`
}

// fetchIdentity calls the GitHub API as accessToken's account, returning
// its stable numeric ID (as a string) and best-effort email — falling
// back to /user/emails, then to "" (an account that releases neither can
// still log in; it just won't have a human-readable email on file,
// matching enterprise/sso's OIDC posture for an IdP that omits the email
// claim).
func (h *Handler) fetchIdentity(ctx context.Context, accessToken string) (subject, email string, err error) {
	var user githubUser
	if err := h.githubGet(ctx, accessToken, "https://api.github.com/user", &user); err != nil {
		return "", "", err
	}
	if user.ID == 0 {
		return "", "", errors.New("github user response had no id")
	}
	subject = strconv.FormatInt(user.ID, 10)
	if user.Email != nil && *user.Email != "" {
		return subject, *user.Email, nil
	}

	var emails []githubEmail
	if err := h.githubGet(ctx, accessToken, "https://api.github.com/user/emails", &emails); err != nil {
		// user:email scope not granted, or the call otherwise failed —
		// not fatal, this account just logs in with no email on file.
		return subject, "", nil
	}
	for _, e := range emails {
		if e.Primary && e.Verified {
			return subject, e.Email, nil
		}
	}
	for _, e := range emails {
		if e.Verified {
			return subject, e.Email, nil
		}
	}
	return subject, "", nil
}

func (h *Handler) githubGet(ctx context.Context, accessToken, rawURL string, out any) error {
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
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: unexpected status %d", rawURL, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// provision resolves subject+email to a minted auth.Token, provisioning
// a new tenancy.User + Membership + Identity on first login into
// Config.DefaultTenantID/DefaultRole. Subsequent logins from the same
// GitHub account reuse the existing user. Mirrors
// enterprise/sso.Handler.provision — see its doc for the same
// one-fixed-role rationale.
func (h *Handler) provision(ctx context.Context, subject, email string) (auth.Token, error) {
	identity, err := h.Store.GetIdentity(ctx, subject)
	switch {
	case err == nil:
		return h.Tokens.CreateToken(ctx, h.Config.DefaultTenantID, "", "github-login", h.Config.DefaultRole, identity.TenancyUserID)
	case errors.Is(err, ErrNotFound):
		user, err := h.Tenancy.CreateUser(ctx, h.Config.DefaultTenantID, email)
		if err != nil {
			return auth.Token{}, err
		}
		if _, err := h.Tenancy.AddMembership(ctx, user.ID, h.Config.DefaultTenantID, h.Config.DefaultRole); err != nil {
			return auth.Token{}, err
		}
		if _, err := h.Store.CreateIdentity(ctx, subject, user.ID); err != nil {
			return auth.Token{}, err
		}
		return h.Tokens.CreateToken(ctx, h.Config.DefaultTenantID, "", "github-login", h.Config.DefaultRole, user.ID)
	default:
		return auth.Token{}, err
	}
}

// renderIssuedToken hands the caller their newly-minted token exactly
// once — see the package doc for why this is the deliberate terminal
// step of the login ceremony rather than a stand-in for a real UI. A
// JSON response for a programmatic caller versus an HTML page for a
// real browser is chosen by the request's own Accept header, same as
// enterprise/sso.renderIssuedToken.
func renderIssuedToken(c *gin.Context, token auth.Token) {
	if c.NegotiateFormat(gin.MIMEJSON, gin.MIMEHTML) == gin.MIMEJSON {
		c.JSON(http.StatusOK, token)
		return
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, `<!doctype html><html><body>
<p>Signed in with GitHub. Your kurra API token (shown once — save it now):</p>
<pre>%s</pre>
</body></html>`, token.Plaintext)
}

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failing is unrecoverable
	}
	return hex.EncodeToString(b)
}
