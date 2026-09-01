// terraform_oauth.go implements the OAuth2-shaped login protocol
// `terraform login` and `tofu login` use to obtain a token interactively —
// https://developer.hashicorp.com/terraform/internals/login-protocol and
// https://opentofu.org/docs/internals/login-protocol/ (OpenTofu forked
// Terraform's protocol verbatim; one implementation serves both).
//
// The real protocol assumes a login server that already knows how to
// authenticate a human in a browser via a *session cookie* — kurra has
// no such thing, by design: even its real login flows (internal/
// githubauth's "Sign in with GitHub", enterprise/sso's SAML/OIDC) end in
// an ordinary auth.Token, not a session, so there's no cookie/session
// state here for this protocol's assumption to hook into. Building a
// session-cookie-based login (storage, expiry, account recovery) just
// for this one CLI protocol is a materially larger feature than "add the
// login.v1 dance", and out of scope here. So
// terraformAuthzApproveHandler bridges the human-auth step the same way
// `gh auth login --with-token` or a CI
// system's "paste your token" bootstrap does: the browser form asks for an
// *existing* kurra API token rather than a username/password, and
// verifies it with the exact same auth.TokenStore every other route
// trusts. The credential this flow ultimately hands back to the CLI is a
// completely ordinary auth.Token, minted via the same TokenStore.
// CreateToken the admin API uses — listable/revocable through
// `DELETE /api/v1/tenants/{tenantID}/tokens/{tokenID}`, nothing
// login-specific about it, and scoped to the same tenant/project/role as
// whatever token the user pasted to authorize it.
//
// The three-step exchange itself follows the spec: an authorization code
// (terraformOAuthCode) signed the same way registry/terraform's
// EncodeUpstreamURL signs archive URLs — HMAC'd, expiring, and rejected if
// tampered — carrying the verified principal plus the PKCE code_challenge
// and redirect_uri so the token endpoint can check both without any extra
// server-side state. PKCE (RFC 7636, S256 only) and a loopback-only,
// port-range-checked redirect_uri are both enforced server-side rather
// than trusted from the client, since both are exactly what stops a
// malicious page from harvesting an issued code: PKCE means a stolen code
// is useless without the verifier that only the CLI's own process holds,
// and the redirect_uri check means the code can only ever be delivered to
// a process listening on localhost, never an attacker's own host. See
// the architecture doc for the full design writeup.
package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	// terraformOAuthClientID is the client_id kurra's discovery
	// document advertises under login.v1.client. Terraform/OpenTofu are
	// public clients (no client secret), so this isn't a security
	// boundary — it's just checked for an exact match between the
	// discovery doc, the authz request, and the token request, the same
	// consistency check a real client performs on itself.
	terraformOAuthClientID = "kurra-terraform-cli"

	// terraformOAuthCodeTTL bounds how long an issued authorization code
	// stays exchangeable. Generous relative to a real IdP's redirect
	// (which happens in milliseconds) because this flow has a manual step
	// in between — the human has to read the form and paste a token —
	// unlike a real login.v1 implementation backed by an existing browser
	// session.
	terraformOAuthCodeTTL = 5 * time.Minute

	// terraformOAuthPortLow/High mirror the discovery document's
	// advertised "ports" range (see the login protocol's spec, which
	// recommends >=10000 with at least 10 distinct values) and are
	// enforced server-side against every redirect_uri this flow accepts —
	// not just advertised. A crafted authz link can't redirect an issued
	// code anywhere outside this loopback port range.
	terraformOAuthPortLow  = 10000
	terraformOAuthPortHigh = 10010
)

// terraformAuthzRequest is the login protocol's authorization request,
// parsed from either the GET query string (terraformAuthzHandler) or the
// approval form's POST body (terraformAuthzApproveHandler) — the same
// fields travel through both, echoed back as hidden form fields in
// between. Exported fields: also used directly as html/template data.
type terraformAuthzRequest struct {
	RedirectURI         string
	State               string
	ClientID            string
	CodeChallenge       string
	CodeChallengeMethod string
}

// terraformAuthzRequestFromValues validates v against the login protocol's
// requirements — PKCE (S256) mandatory, redirect_uri restricted to a
// loopback host on the advertised port range, client_id matching the
// discovery document — returning a description of the first violation
// found.
func terraformAuthzRequestFromValues(v url.Values) (terraformAuthzRequest, error) {
	req := terraformAuthzRequest{
		RedirectURI:         v.Get("redirect_uri"),
		State:               v.Get("state"),
		ClientID:            v.Get("client_id"),
		CodeChallenge:       v.Get("code_challenge"),
		CodeChallengeMethod: v.Get("code_challenge_method"),
	}
	if rt := v.Get("response_type"); rt != "" && rt != "code" {
		return req, fmt.Errorf("unsupported response_type %q", rt)
	}
	if req.State == "" {
		return req, errors.New("missing state")
	}
	if req.ClientID != terraformOAuthClientID {
		return req, fmt.Errorf("unknown client_id %q", req.ClientID)
	}
	// PKCE is mandatory in both Terraform's and OpenTofu's documented
	// protocol — a bare S256 digest is 43 base64url characters, so this
	// also rejects an obviously-truncated challenge without needing to
	// decode it.
	if req.CodeChallengeMethod != "S256" || len(req.CodeChallenge) < 43 {
		return req, errors.New("PKCE (code_challenge_method=S256) is required")
	}
	if !terraformValidRedirectURI(req.RedirectURI) {
		return req, fmt.Errorf("redirect_uri must be http://127.0.0.1 or http://localhost on a port between %d and %d", terraformOAuthPortLow, terraformOAuthPortHigh)
	}
	return req, nil
}

// terraformValidRedirectURI reports whether raw is a plain-HTTP loopback
// URL on kurra's advertised port range — what the CLI's own temporary
// redirect listener actually binds to. Enforced server-side, not just
// advertised in discovery: without this check, a page could send a user to
// kurra's authz endpoint with an attacker-controlled redirect_uri and
// walk off with the authorization code once the human authorizes it.
func terraformValidRedirectURI(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
	default:
		return false
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return false
	}
	return port >= terraformOAuthPortLow && port <= terraformOAuthPortHigh
}

// terraformAuthzHandler serves GET /oauth/terraform/authz — what
// `terraform login`/`tofu login` opens in the user's browser. Not behind
// withTerraformAuth: this endpoint *is* the login step, so there's no
// token yet to require.
//
// @Summary		Terraform CLI login form
// @Description	https://developer.hashicorp.com/terraform/internals/login-protocol.
// @Description	Renders an HTML form asking for an existing kurra API token — see
// @Description	this file's package doc for why (no session-based human login exists).
// @Description	Not behind auth: this endpoint *is* the login step.
// @Tags			terraform
// @Produce		html
// @Param			redirect_uri			query	string	true	"CLI loopback redirect (127.0.0.1/localhost, advertised port range)"
// @Param			state					query	string	true	"Opaque CSRF state, echoed back"
// @Param			client_id				query	string	true	"Must match the discovery document's login.v1.client"
// @Param			code_challenge			query	string	true	"PKCE S256 challenge"
// @Param			code_challenge_method	query	string	true	"Must be S256"
// @Success		200	{string}	string	"login form HTML"
// @Failure		400	{string}	string	"invalid login request"
// @Router			/oauth/terraform/authz [get]
func terraformAuthzHandler(c *gin.Context) {
	req, err := terraformAuthzRequestFromValues(c.Request.URL.Query())
	if err != nil {
		c.String(http.StatusBadRequest, "invalid login request: "+err.Error())
		return
	}
	renderTerraformAuthzForm(c, req, "")
}

// terraformAuthzApproveHandler serves POST /oauth/terraform/authz — the
// form terraformAuthzHandler rendered posts back here. Verifies the pasted
// kurra token identifies the human (see this file's package doc for
// why that's the bridge kurra uses in place of a real session login),
// then redirects back to the CLI's loopback listener with a freshly signed
// authorization code.
//
// @Summary		Terraform CLI login approval
// @Description	Verifies the pasted kurra token, then redirects to the CLI's loopback
// @Description	listener with a freshly signed authorization code.
// @Tags			terraform
// @Accept			application/x-www-form-urlencoded
// @Param			redirect_uri			formData	string	true	"CLI loopback redirect"
// @Param			state					formData	string	true	"Opaque CSRF state, echoed back"
// @Param			client_id				formData	string	true	"Must match the discovery document's login.v1.client"
// @Param			code_challenge			formData	string	true	"PKCE S256 challenge"
// @Param			code_challenge_method	formData	string	true	"Must be S256"
// @Param			token					formData	string	true	"An existing kurra API token"
// @Success		303	"redirects to redirect_uri with ?code=...&state=..."
// @Failure		400	{string}	string	"invalid login request or malformed form"
// @Router			/oauth/terraform/authz [post]
func terraformAuthzApproveHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := c.Request.ParseForm(); err != nil {
			c.String(http.StatusBadRequest, "malformed form")
			return
		}
		req, err := terraformAuthzRequestFromValues(c.Request.PostForm)
		if err != nil {
			c.String(http.StatusBadRequest, "invalid login request: "+err.Error())
			return
		}

		token := c.Request.PostFormValue("token")
		principal, err := deps.Tokens.VerifyToken(c.Request.Context(), token)
		if err != nil {
			renderTerraformAuthzForm(c, req, "That token wasn't recognized — paste a valid kurra API token.")
			return
		}

		code := signTerraformOAuthCode(terraformOAuthCode{
			TenantID:      principal.TenantID,
			ProjectID:     principal.ProjectID,
			Role:          string(principal.Role),
			UserID:        principal.UserID,
			RedirectURI:   req.RedirectURI,
			ClientID:      req.ClientID,
			CodeChallenge: req.CodeChallenge,
			ExpiresAt:     time.Now().Add(terraformOAuthCodeTTL),
		})

		target, err := url.Parse(req.RedirectURI)
		if err != nil {
			c.String(http.StatusBadRequest, "invalid redirect_uri")
			return
		}
		q := target.Query()
		q.Set("code", code)
		q.Set("state", req.State)
		target.RawQuery = q.Encode()

		c.Redirect(http.StatusSeeOther, target.String())
	}
}

// terraformAuthzTemplate renders the human-facing side of the bridge this
// file's package doc describes. html/template (not text/template or raw
// fmt.Sprintf) matters here specifically: RedirectURI/State/ClientID/
// CodeChallenge all come straight from the query string of a link kurra
// doesn't control, so they're attacker-influenceable — html/template's
// contextual escaping is what keeps a crafted state or redirect_uri from
// breaking out of its attribute and injecting script.
var terraformAuthzTemplate = template.Must(template.New("terraform-authz").Parse(`<!doctype html>
<html>
<head>
<title>kurra — CLI login</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>
body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;max-width:28rem;margin:4rem auto;padding:0 1.25rem;color:#1a1a1a}
h1{font-size:1.4rem}
p.hint{color:#555;font-size:.85rem;line-height:1.4}
p.error{color:#b00020;font-weight:600}
input[type=password]{width:100%;padding:.6rem;font-size:1rem;box-sizing:border-box;margin:.5rem 0 1rem}
button{padding:.6rem 1.75rem;font-size:1rem;cursor:pointer}
</style>
</head>
<body>
<h1>Sign in to kurra</h1>
<p>A CLI on this machine (client "{{.ClientID}}") is requesting a kurra
access token.</p>
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
<form method="POST" action="/oauth/terraform/authz">
<input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
<input type="hidden" name="state" value="{{.State}}">
<input type="hidden" name="client_id" value="{{.ClientID}}">
<input type="hidden" name="code_challenge" value="{{.CodeChallenge}}">
<input type="hidden" name="code_challenge_method" value="{{.CodeChallengeMethod}}">
<label for="token">kurra API token</label>
<input type="password" id="token" name="token" placeholder="cg_..." autofocus required>
<p class="hint">The token issued to the CLI will carry the same
tenant/project/role as whatever token you paste here — it's a new,
separately revocable credential, not this one reused.</p>
<button type="submit">Authorize</button>
</form>
</body>
</html>
`))

type terraformAuthzFormData struct {
	terraformAuthzRequest
	Error string
}

func renderTerraformAuthzForm(c *gin.Context, req terraformAuthzRequest, errMsg string) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Status(http.StatusOK)
	if err := terraformAuthzTemplate.Execute(c.Writer, terraformAuthzFormData{terraformAuthzRequest: req, Error: errMsg}); err != nil {
		slog.Error("terraform oauth: render authz form", "err", err)
	}
}

// terraformTokenHandler serves POST /oauth/terraform/token: exchanges a
// code minted a moment earlier by terraformAuthzApproveHandler for a brand
// new kurra token, which the CLI stores in credentials.tfrc.json and
// sends as `Authorization: Bearer` on every subsequent request
// (withTerraformAuth). Errors follow RFC 6749 §5.2's {"error": "..."}
// shape, since that's the form a real OAuth client's error reporting
// expects.
//
// @Summary		Terraform CLI token exchange
// @Description	RFC 6749 §4.1.3 token exchange: consumes the single-use code minted by
// @Description	the approval step above and mints a brand new, ordinary kurra token
// @Description	(listable/revocable through the admin API like any other).
// @Tags			terraform
// @Accept			application/x-www-form-urlencoded
// @Param			grant_type		formData	string	true	"Must be authorization_code"
// @Param			code			formData	string	true	"Authorization code from the approval step"
// @Param			redirect_uri	formData	string	true	"Must match the authorization request"
// @Param			client_id		formData	string	true	"Must match the authorization request"
// @Param			code_verifier	formData	string	true	"PKCE verifier matching the original code_challenge"
// @Success		200	{object}	object	"{access_token, token_type} per RFC 6749 §5.1"
// @Failure		400	{object}	object	"{error, error_description} per RFC 6749 §5.2"
// @Router			/oauth/terraform/token [post]
func terraformTokenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := c.Request.ParseForm(); err != nil {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_request", "malformed form body")
			return
		}
		if grantType := c.Request.PostFormValue("grant_type"); grantType != "authorization_code" {
			writeTerraformOAuthError(c, http.StatusBadRequest, "unsupported_grant_type", "only authorization_code is supported")
			return
		}

		code, err := parseTerraformOAuthCode(c.Request.PostFormValue("code"))
		if err != nil {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_grant", "invalid or expired code")
			return
		}
		if terraformOAuthCodeConsumed(code.Nonce, code.ExpiresAt) {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_grant", "code has already been used")
			return
		}
		if c.Request.PostFormValue("redirect_uri") != code.RedirectURI {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_grant", "redirect_uri does not match the authorization request")
			return
		}
		if c.Request.PostFormValue("client_id") != code.ClientID {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_client", "client_id does not match the authorization request")
			return
		}
		if !terraformVerifyPKCE(code.CodeChallenge, c.Request.PostFormValue("code_verifier")) {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_grant", "code_verifier does not match code_challenge")
			return
		}

		issued, err := deps.Tokens.CreateToken(c.Request.Context(), code.TenantID, code.ProjectID, "terraform login", tenancy.Role(code.Role), code.UserID)
		if err != nil {
			slog.ErrorContext(c.Request.Context(), "terraform oauth: mint token failed", "err", err)
			writeTerraformOAuthError(c, http.StatusInternalServerError, "server_error", "failed to issue token")
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"access_token": issued.Plaintext,
			"token_type":   "bearer",
		})
	}
}

func writeTerraformOAuthError(c *gin.Context, status int, code, description string) {
	c.JSON(status, gin.H{"error": code, "error_description": description})
}

// terraformVerifyPKCE reports whether verifier's S256 challenge (RFC 7636
// §4.2) matches challenge.
func terraformVerifyPKCE(challenge, verifier string) bool {
	if verifier == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:]) == challenge
}

// terraformOAuthCode is the authorization code's decoded payload — see
// signTerraformOAuthCode.
type terraformOAuthCode struct {
	TenantID      string
	ProjectID     string
	Role          string
	UserID        string
	RedirectURI   string
	ClientID      string
	CodeChallenge string
	ExpiresAt     time.Time
	Nonce         string
}

// signTerraformOAuthCode encodes c as an HMAC-signed, expiring, opaque
// string — the same convention registry/terraform's EncodeUpstreamURL uses
// for archive URLs (see that function's doc for the full rationale), keyed
// by its own signing key rather than sharing that package's. c.Nonce is
// overwritten with a fresh random value here; whatever the caller passed is
// ignored, since a code has to carry a nonce this package itself generated
// to make single-use tracking (terraformOAuthCodeConsumed) meaningful.
func signTerraformOAuthCode(c terraformOAuthCode) string {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		panic("api: generate oauth code nonce: " + err.Error())
	}
	c.Nonce = hex.EncodeToString(nonce)

	payload := url.Values{
		"t":  {c.TenantID},
		"p":  {c.ProjectID},
		"r":  {c.Role},
		"u":  {c.UserID},
		"ru": {c.RedirectURI},
		"ci": {c.ClientID},
		"cc": {c.CodeChallenge},
		"x":  {strconv.FormatInt(c.ExpiresAt.Unix(), 10)},
		"n":  {c.Nonce},
	}.Encode()
	encoded := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(signTerraformOAuth(payload))
}

// parseTerraformOAuthCode reverses signTerraformOAuthCode, rejecting a
// missing, malformed, tampered, or expired code.
func parseTerraformOAuthCode(s string) (terraformOAuthCode, error) {
	encoded, sigPart, ok := strings.Cut(s, ".")
	if !ok {
		return terraformOAuthCode{}, errors.New("api: malformed oauth code")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return terraformOAuthCode{}, fmt.Errorf("api: decode oauth code: %w", err)
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return terraformOAuthCode{}, errors.New("api: malformed oauth code signature")
	}

	payload := string(raw)
	if !hmac.Equal(gotSig, signTerraformOAuth(payload)) {
		return terraformOAuthCode{}, errors.New("api: invalid oauth code signature")
	}

	vals, err := url.ParseQuery(payload)
	if err != nil {
		return terraformOAuthCode{}, errors.New("api: malformed oauth code payload")
	}
	expiresAt, err := strconv.ParseInt(vals.Get("x"), 10, 64)
	if err != nil {
		return terraformOAuthCode{}, errors.New("api: malformed oauth code expiry")
	}
	if time.Now().Unix() > expiresAt {
		return terraformOAuthCode{}, errors.New("api: expired oauth code")
	}

	return terraformOAuthCode{
		TenantID:      vals.Get("t"),
		ProjectID:     vals.Get("p"),
		Role:          vals.Get("r"),
		UserID:        vals.Get("u"),
		RedirectURI:   vals.Get("ru"),
		ClientID:      vals.Get("ci"),
		CodeChallenge: vals.Get("cc"),
		ExpiresAt:     time.Unix(expiresAt, 0),
		Nonce:         vals.Get("n"),
	}, nil
}

var (
	terraformOAuthSigningKeyMu sync.Mutex
	terraformOAuthSigningKey   []byte
)

// SetTerraformOAuthSigningKey sets the key that signs/verifies the login
// flow's authorization codes. Call once at startup — cmd/kurra derives
// it from config.URLSigningKey, domain-separated from
// registry/terraform.SetSigningKey's archive-URL key (different sha256
// input) so the two purposes never share key material even though both
// trace back to the same operator-configured secret. Same
// random-per-process-if-unset posture as every other signing/encryption
// key in this codebase (see the architecture doc): fine for a single
// instance, but a highly-available deployment must set
// KURRA_URL_SIGNING_KEY so every instance derives the same key, or a
// token exchange landing on a different instance than the one that issued
// the code fails signature verification.
func SetTerraformOAuthSigningKey(key []byte) {
	terraformOAuthSigningKeyMu.Lock()
	defer terraformOAuthSigningKeyMu.Unlock()
	terraformOAuthSigningKey = key
}

func getTerraformOAuthSigningKey() []byte {
	terraformOAuthSigningKeyMu.Lock()
	defer terraformOAuthSigningKeyMu.Unlock()
	if terraformOAuthSigningKey == nil {
		terraformOAuthSigningKey = make([]byte, 32)
		if _, err := rand.Read(terraformOAuthSigningKey); err != nil {
			panic("api: generate terraform oauth signing key: " + err.Error())
		}
	}
	return terraformOAuthSigningKey
}

func signTerraformOAuth(payload string) []byte {
	mac := hmac.New(sha256.New, getTerraformOAuthSigningKey())
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

// terraformOAuthConsumed tracks which authorization codes' nonces have
// already been exchanged, so a code can't be redeemed for more than one
// token. In-memory only, hand-rolled — same dependency-light posture and
// the same category of HA gap as cache.Gateway's inflight/rateLimiter (see
// the architecture doc): a second instance behind a load balancer doesn't
// see another instance's consumed set, so a code could in principle be
// replayed once per instance within its short TTL. Low severity even
// then — replay only mints another token scoped to the same
// already-verified principal, never a privilege escalation.
var (
	terraformOAuthConsumedMu sync.Mutex
	terraformOAuthConsumed   = map[string]time.Time{}
)

func terraformOAuthCodeConsumed(nonce string, expiresAt time.Time) bool {
	terraformOAuthConsumedMu.Lock()
	defer terraformOAuthConsumedMu.Unlock()

	now := time.Now()
	for n, exp := range terraformOAuthConsumed {
		if now.After(exp) {
			delete(terraformOAuthConsumed, n)
		}
	}

	if _, seen := terraformOAuthConsumed[nonce]; seen {
		return true
	}
	terraformOAuthConsumed[nonce] = expiresAt
	return false
}
