// terraform_oauth.go implements the OAuth2-shaped login protocol
// `terraform login` and `tofu login` use to obtain a token interactively —
// https://developer.hashicorp.com/terraform/internals/login-protocol and
// https://opentofu.org/docs/internals/login-protocol/ (OpenTofu forked
// Terraform's protocol verbatim; one implementation serves both).
//
// The real protocol assumes a login server that already knows how to
// authenticate a human in a browser via a *session cookie* — which kurra
// has (internal/session, created by "Sign in with GitHub" and by
// enterprise/sso). This flow leans on that entirely; there's no
// credential prompt of kurra's own anywhere in it:
//
//   - GET /oauth/terraform/authz (terraformAuthzHandler), what the CLI
//     opens in the browser, does nothing but validate the request and
//     redirect straight into the web console's own confirmation screen —
//     web/src/routes/terraform-authorize.tsx, an ordinary React route
//     rendered with kurra's real design system, not a server-rendered
//     page of this package's own. Whether the visitor is signed in at
//     all is entirely that screen's concern: it bounces through sign-in
//     and back itself (?next=, the same dance every other web console
//     route reached signed-out uses), the same way
//     internal/githubauth's LoginHandler/CallbackHandler already do for
//     the web console generally. The screen is the classic console's by
//     default; KURRA_TERRAFORM_LOGIN_NEW_CONSOLE selects the new console's
//     (web-new/src/app/screens/terraform-authorize) instead.
//   - Clicking "Authorize" there calls POST /oauth/terraform/authorize
//     (terraformAuthorizeHandler) — an ordinary session-cookie-
//     authenticated JSON endpoint, behind the same withAdminAuth +
//     CSRF-header convention every other state-changing session request
//     in kurra uses (see the session auth design D4) — which mints
//     the authorization code and hands back the CLI's loopback
//     redirect_uri (with ?code=&state=) for the screen to navigate the
//     browser to.
//
// This means `terraform login` only ever works on a deployment with a
// real human-login flow configured (GitHub or enterprise SSO) and the web
// console reachable. There's deliberately no "paste an existing kurra
// token" fallback for a token-only/headless deployment — kurra had one
// early on, before either login flow existed; it's gone now that both
// do, and a deployment with neither configured simply can't complete
// this flow.
//
// The credential this flow ultimately hands back to the CLI is a
// completely ordinary auth.Token, minted via the same
// TokenStore.CreateToken the admin API uses — listable/revocable through
// `DELETE /api/v1/tenants/{tenantID}/tokens/{tokenID}`, nothing
// login-specific about it, and scoped to the same tenant/role as
// the session that authorized it.
//
// The three-step exchange itself follows the spec: an authorization code
// (terraformOAuthCode) signed the same way registry/terraform's
// EncodeMirrorURL signs archive URLs — HMAC'd, expiring, and rejected if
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
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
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
	// in between — a human has to click "Authorize" (or, on the
	// no-session fallback, read the form and paste a token) — even with a
	// live browser session in play, this is never a fully silent
	// redirect.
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

// terraformClientIDFor is the client id the discovery document of a registry
// hostname advertises: terraformOAuthClientID, plus the hostname when there is
// one. A registry hostname serves no console, so the login steps run on the
// console host and learn which registry the user is logging in to from the
// client id, which the CLI, the console's confirmation screen and the token
// request all hand back unchanged. The approval step checks the signed-in user
// belongs to that registry's tenant, and the token request must present the
// client id the code was issued for.
func terraformClientIDFor(hostname string) string {
	if hostname == "" {
		return terraformOAuthClientID
	}
	return terraformOAuthClientID + ":" + hostname
}

// terraformClientHost reports whether clientID is one this server issues and
// returns the registry hostname it names, empty for the bare client id.
func terraformClientHost(clientID string) (hostname string, ok bool) {
	if clientID == terraformOAuthClientID {
		return "", true
	}
	hostname, found := strings.CutPrefix(clientID, terraformOAuthClientID+":")
	if !found || hostname == "" || len(hostname) > 253 || strings.ToLower(hostname) != hostname || strings.ContainsAny(hostname, "/?# \t") {
		return "", false
	}
	return hostname, true
}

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
	if _, ok := terraformClientHost(req.ClientID); !ok {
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
// `terraform login`/`tofu login` opens in the user's browser. Does
// nothing but validate the request and redirect into the web console's
// own confirmation screen — see this file's package doc. Not behind
// withTerraformAuth: this endpoint *is* the login step, so there's no
// token yet to require, and it never itself checks for a session — the
// web console route it redirects to does that.
//
// @Summary		Terraform CLI login
// @Description	https://developer.hashicorp.com/terraform/internals/login-protocol.
// @Description	Validates the request and redirects the browser into kurra's web console
// @Description	to prompt the user to approve or deny the request. Not behind
// @Description	authentication: this endpoint *is* the login step.
// @Tags			terraform
// @Param			redirect_uri			query	string	true	"CLI loopback redirect (127.0.0.1/localhost, advertised port range)"
// @Param			state					query	string	true	"Opaque CSRF state, echoed back"
// @Param			client_id				query	string	true	"Must match the discovery document's login.v1.client"
// @Param			code_challenge			query	string	true	"PKCE S256 challenge"
// @Param			code_challenge_method	query	string	true	"Must be S256"
// @Success		302	"redirect into the web console to prompt for approval"
// @Failure		400	{string}	string	"invalid login request"
// @Router			/oauth/terraform/authz [get]
func terraformAuthzHandler(c *gin.Context) {
	terraformAuthz(c, false)
}

// terraformAuthzHandlerFor is terraformAuthzHandler for a deployment: with
// deps.TerraformLoginNewConsole set the browser is handed to the new console's
// approval page, otherwise to the classic console's. Validation is identical.
func terraformAuthzHandlerFor(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) { terraformAuthz(c, deps.TerraformLoginNewConsole) }
}

func terraformAuthz(c *gin.Context, newConsole bool) {
	req, err := terraformAuthzRequestFromValues(c.Request.URL.Query())
	if err != nil {
		c.String(http.StatusBadRequest, "invalid login request: "+err.Error())
		return
	}
	prefix := "/dashboard"
	if newConsole {
		prefix = "/dashboard-new"
	}
	c.Redirect(http.StatusFound, terraformAuthorizeScreenURL(prefix, req))
}

// terraformAuthorizeScreenURL builds the web console's "Authorize the
// Terraform CLI" screen URL for req under the console's path prefix —
// reconstructed from req's already-validated fields rather than the raw
// incoming query string, so a redirect this handler issues can never carry
// through anything terraformAuthzRequestFromValues didn't already accept.
func terraformAuthorizeScreenURL(prefix string, req terraformAuthzRequest) string {
	return prefix + "/terraform-authorize?" + url.Values{
		"redirect_uri":          {req.RedirectURI},
		"state":                 {req.State},
		"client_id":             {req.ClientID},
		"code_challenge":        {req.CodeChallenge},
		"code_challenge_method": {req.CodeChallengeMethod},
	}.Encode()
}

// terraformAuthorizeBody is POST /oauth/terraform/authorize's JSON
// request body — the same fields the original login request was
// validated with, posted back once the user clicks "Authorize" in the
// web console.
type terraformAuthorizeBody struct {
	RedirectURI         string `json:"redirect_uri"`
	State               string `json:"state"`
	ClientID            string `json:"client_id"`
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
} //@name TerraformAuthorizeRequest

// terraformAuthorizeHandler serves POST /oauth/terraform/authorize — the
// action web/src/routes/terraform-authorize.tsx calls once its visitor
// clicks "Authorize". Registered behind withAdminAuth, the same
// session-cookie-plus-CSRF-header (or bearer token) convention every
// other state-changing session request in kurra uses (see
// the session auth design D4), so this handler needs no auth logic
// or Deps of its own — the auth.Principal withAdminAuth already resolved
// and stored under principalContextKey is exactly the identity this
// mints the code for.
//
// @Summary		Terraform CLI authorize
// @Description	Mints a signed authorization code for the caller's session and returns
// @Description	the CLI's loopback redirect_uri (with ?code=&state=) for the web console
// @Description	to navigate to once the user approves the request. Called by the web
// @Description	console itself, never by the Terraform CLI directly.
// @Tags			terraform
// @Accept			json
// @Produce		json
// @Param			body	body	terraformAuthorizeBody	true	"the same fields GET /oauth/terraform/authz validated"
// @Success		200	{object}	object	"{redirect_uri}"
// @Failure		400	{object}	ErrorEnvelope	"invalid request"
// @Failure		401	{object}	ErrorEnvelope	"no session or bearer token"
// @Router			/oauth/terraform/authorize [post]
func terraformAuthorizeHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) { terraformAuthorize(c, deps) }
}

func terraformAuthorize(c *gin.Context, deps Deps) {
	var body terraformAuthorizeBody
	if err := c.ShouldBindJSON(&body); err != nil {
		WriteError(c, http.StatusBadRequest, CodeBadRequest, "malformed request body")
		return
	}

	req, err := terraformAuthzRequestFromValues(url.Values{
		"redirect_uri":          {body.RedirectURI},
		"state":                 {body.State},
		"client_id":             {body.ClientID},
		"code_challenge":        {body.CodeChallenge},
		"code_challenge_method": {body.CodeChallengeMethod},
	})
	if err != nil {
		WriteError(c, http.StatusBadRequest, CodeValidationError, "invalid login request: "+err.Error())
		return
	}

	// Set by withAdminAuth: a session cookie (the only realistic
	// caller — this is what web/src/routes/terraform-authorize.tsx
	// sends) or, harmlessly, a bearer token.
	principal := c.MustGet(principalContextKey).(auth.Principal)

	// A login for a registry hostname mints a token for the signed-in user's
	// own tenant, so it is only offered when that is the registry's tenant.
	if hostname, _ := terraformClientHost(req.ClientID); hostname != "" {
		if !terraformLoginAllowed(c, deps, principal, hostname) {
			return
		}
	}

	code := signTerraformOAuthCode(terraformOAuthCode{
		TenantID:      principal.TenantID,
		Role:          string(principal.Role),
		UserID:        principal.UserID,
		RedirectURI:   req.RedirectURI,
		ClientID:      req.ClientID,
		CodeChallenge: req.CodeChallenge,
		ExpiresAt:     time.Now().Add(terraformOAuthCodeTTL),
	})

	target, err := url.Parse(req.RedirectURI)
	if err != nil {
		WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid redirect_uri")
		return
	}
	q := target.Query()
	q.Set("code", code)
	q.Set("state", req.State)
	target.RawQuery = q.Encode()

	c.JSON(http.StatusOK, gin.H{"redirect_uri": target.String()})
}

// terraformTokenHandler serves POST /oauth/terraform/token: exchanges a
// code minted a moment earlier by terraformAuthorizeHandler for a brand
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

		issued, err := issueUserToken(c.Request.Context(), deps, code.TenantID, "terraform login", tenancy.Role(code.Role), code.UserID)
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

// terraformLoginAllowed checks that hostname is a Terraform registry and that
// principal belongs to its tenant. It writes the error and reports false
// otherwise.
func terraformLoginAllowed(c *gin.Context, deps Deps, principal auth.Principal, hostname string) bool {
	if deps.RegistryResolver == nil {
		WriteError(c, http.StatusBadRequest, CodeBadRequest, "registry logins are not available on this server")
		return false
	}
	reg, err := deps.RegistryResolver.ResolveHost(c.Request.Context(), hostname)
	switch {
	case errors.Is(err, registries.ErrNotFound), errors.Is(err, registries.ErrRemoved):
		WriteError(c, http.StatusNotFound, CodeNotFound, "registry not found")
		return false
	case err != nil:
		WriteInternalError(c, err, "resolve registry for terraform login")
		return false
	}
	if reg.Ecosystem != registries.Terraform {
		WriteError(c, http.StatusNotFound, CodeNotFound, "registry not found")
		return false
	}
	if reg.TenantID != principal.TenantID {
		WriteError(c, http.StatusForbidden, CodeForbidden, "you are signed in to a different tenant than the one that owns this registry")
		return false
	}
	return true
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
	Role          string
	UserID        string
	RedirectURI   string
	ClientID      string
	CodeChallenge string
	ExpiresAt     time.Time
	Nonce         string
}

// signTerraformOAuthCode encodes c as an HMAC-signed, expiring, opaque
// string — the same convention registry/terraform's EncodeMirrorURL uses
// for archive URLs (see registry.EncodeOpaqueUpstreamURL's doc for the full rationale), keyed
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
