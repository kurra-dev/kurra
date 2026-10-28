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
//     web/src/app/screens/terraform-authorize, an ordinary React route
//     rendered with kurra's real design system, not a server-rendered
//     page of this package's own. Whether the visitor is signed in at
//     all is entirely that screen's concern: it bounces through sign-in
//     and back itself (?next=, the same dance every other web console
//     route reached signed-out uses), the same way
//     internal/githubauth's LoginHandler/CallbackHandler already do for
//     the web console generally.
//   - Clicking "Authorize" there calls POST /oauth/terraform/authorize
//     (terraformAuthorizeHandler) — an ordinary session-cookie-
//     authenticated JSON endpoint, behind the same withAdminAuth +
//     CSRF-header convention every other state-changing session request
//     in kurra uses (see session.CSRFHeaderName) — which mints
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
// the owner's `/api/v1/me/tokens`, nothing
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
	"context"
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

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/oauthcode"
	"github.com/kurra-dev/kurra/internal/rbac"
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
	req, err := terraformAuthzRequestFromValues(c.Request.URL.Query())
	if err != nil {
		c.String(http.StatusBadRequest, "invalid login request: "+err.Error())
		return
	}
	c.Redirect(http.StatusFound, terraformAuthorizeScreenURL(req))
}

// terraformAuthorizeScreenPath is the web console route that asks the person
// to approve or deny the Terraform CLI.
const terraformAuthorizeScreenPath = "/dashboard/terraform-authorize"

// terraformAuthorizeScreenURL builds the web console's "Authorize the
// Terraform CLI" screen URL for req — reconstructed from req's
// already-validated fields rather than the raw incoming query string, so a
// redirect this handler issues can never carry through anything
// terraformAuthzRequestFromValues didn't already accept.
func terraformAuthorizeScreenURL(req terraformAuthzRequest) string {
	return terraformAuthorizeScreenPath + "?" + url.Values{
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
	// ExpiresInDays and NeverExpires set the token's life, as on POST
	// /me/tokens; omitted means the default.
	ExpiresInDays *float64 `json:"expires_in_days,omitempty"`
	NeverExpires  bool     `json:"never_expires,omitempty"`
	// RegistryIDs limits the token to these registries. A login for a
	// registry's own hostname is always limited to that registry, so
	// this only applies to a login that names none.
	RegistryIDs []string `json:"registry_ids,omitempty"`
} //@name TerraformAuthorizeRequest

// terraformLoginPermission is the only permission a Terraform login holds: the
// CLI downloads modules and providers and never writes.
const terraformLoginPermission = rbac.PermissionTerraformPull

// terraformLoginScope is the scope of a token minted by a Terraform login:
// terraform:pull, on the registries chosen or on all of them when none are.
func terraformLoginScope(registryIDs []string) auth.TokenScope {
	scope := auth.TokenScope{Permissions: []string{string(terraformLoginPermission)}, RegistryScope: auth.RegistryScopeAll}
	if len(registryIDs) > 0 {
		scope.RegistryScope = auth.RegistryScopeSelected
		scope.RegistryIDs = registryIDs
	}
	return scope
}

// terraformAuthorizeHandler serves POST /oauth/terraform/authorize — the
// action web/src/app/screens/terraform-authorize calls once its visitor
// clicks "Authorize". Registered behind withAdminAuth, the same
// session-cookie-plus-CSRF-header (or bearer token) convention every
// other state-changing session request in kurra uses (see
// session.CSRFHeaderName), so this handler needs no auth logic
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
// @Failure		403	{object}	ErrorEnvelope	"forbidden: no tokens:self, a bearer token without tokens:write, or a principal with no user; permission_escalation: terraform:pull not held"
// @Router			/oauth/terraform/authorize [post]
func terraformAuthorizeHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) { terraformAuthorize(c, deps) }
}

func terraformAuthorize(c *gin.Context, deps Deps) {
	var body terraformAuthorizeBody
	if err := BindJSONErr(c, &body); err != nil {
		if errors.Is(err, ErrBodyTooLarge) {
			WriteError(c, http.StatusRequestEntityTooLarge, CodeBadRequest, ErrBodyTooLarge.Error())
			return
		}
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
	// caller — this is what web/src/app/screens/terraform-authorize
	// sends) or, harmlessly, a bearer token.
	principal := c.MustGet(principalContextKey).(auth.Principal)

	// Approving a login mints a token, so it follows the rules of POST
	// /me/tokens: only a user holding tokens:self, and a bearer caller only
	// with tokens:write.
	if principal.UserID == "" {
		recordTokenCreateRefused(c, "unattributed_principal", "")
		refuseUnattributedTokens(c, principal)
		return
	}
	if refuseTokenMinting(c) {
		return
	}

	// The token this login mints holds terraform:pull and nothing else, so
	// the approver must hold it themselves.
	if _, ok := grantablePermissions(c, []string{string(terraformLoginPermission)}); !ok {
		return
	}

	// A login for a registry hostname mints a token for the signed-in user's
	// own tenant, so it is only offered when that is the registry's tenant,
	// and the token is limited to that registry. Any other login may name
	// the registries to limit it to, or none for all of them.
	var registryIDs []string
	if hostname, _ := terraformClientHost(req.ClientID); hostname != "" {
		reg, ok := terraformLoginAllowed(c, deps, principal, hostname)
		if !ok {
			return
		}
		if chosen := dedupeSorted(body.RegistryIDs); len(chosen) > 0 && (len(chosen) != 1 || chosen[0] != reg.ID) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "a login for this registry can only be limited to it",
				FieldError{Field: "registry_ids", Message: "must be empty or this registry"})
			return
		}
		if !mayUseRegistry(principal, reg.ID) {
			WriteError(c, http.StatusForbidden, CodeForbidden, registryScopeDenied)
			return
		}
		registryIDs = []string{reg.ID}
	} else {
		scope, ok := tokenScopeFromRequest(c, deps, principal.TenantID, []string{string(terraformLoginPermission)}, body.RegistryIDs)
		if !ok {
			return
		}
		registryIDs = scope.RegistryIDs
	}

	// Refuse a lifetime the token could not be given now, rather than at the
	// exchange a moment later.
	life, ok := lifetimeFromRequest(c, body.ExpiresInDays, body.NeverExpires)
	if !ok {
		return
	}
	if _, err := resolveTokenLifetime(c.Request.Context(), deps, principal.TenantID, life); err != nil {
		if !writeLifetimeError(c, err) {
			WriteInternalError(c, err, "terraform login lifetime")
		}
		return
	}

	code := signTerraformOAuthCode(terraformOAuthCode{
		TenantID:      principal.TenantID,
		Role:          string(principal.Role),
		UserID:        principal.UserID,
		RedirectURI:   req.RedirectURI,
		ClientID:      req.ClientID,
		CodeChallenge: req.CodeChallenge,
		ExpiresAt:     time.Now().Add(terraformOAuthCodeTTL),
		RegistryIDs:   registryIDs,
		Lifetime:      life,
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
	// The token request is five short form fields.
	const terraformTokenMaxBody = 64 << 10

	return func(c *gin.Context) {
		LimitBody(c, terraformTokenMaxBody)
		if err := c.Request.ParseForm(); err != nil { //nolint:forbidigo // bounded and time-limited by the LimitBody call above
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_request", "malformed form body")
			return
		}
		field := func(name string) string {
			return c.Request.PostFormValue(name) //nolint:forbidigo // reads the values ParseForm parsed under LimitBody
		}
		if grantType := field("grant_type"); grantType != "authorization_code" {
			writeTerraformOAuthError(c, http.StatusBadRequest, "unsupported_grant_type", "only authorization_code is supported")
			return
		}

		code, err := parseTerraformOAuthCode(field("code"))
		if err != nil {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_grant", "invalid or expired code")
			return
		}
		if field("redirect_uri") != code.RedirectURI {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_grant", "redirect_uri does not match the authorization request")
			return
		}
		if field("client_id") != code.ClientID {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_client", "client_id does not match the authorization request")
			return
		}
		if !terraformVerifyPKCE(code.CodeChallenge, field("code_verifier")) {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_grant", "code_verifier does not match code_challenge")
			return
		}

		// Authorization never signs a code for an unattributed principal.
		if code.UserID == "" {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_grant", "invalid or expired code")
			return
		}

		// The one stateful step, taken only once every check above has passed
		// so a failed attempt cannot burn the legitimate client's code, and
		// immediately before the mint.
		ctx := c.Request.Context()
		used, err := terraformOAuthCodeConsumed(ctx, deps, code.Nonce, code.ExpiresAt)
		if err != nil {
			writeTerraformOAuthError(c, http.StatusInternalServerError, "server_error", "could not verify the code is unused")
			return
		}
		if used {
			writeTerraformOAuthError(c, http.StatusBadRequest, "invalid_grant", "code has already been used")
			return
		}

		scope := terraformLoginScope(code.RegistryIDs)
		issued, err := issueUserTokenWithLifetime(ctx, deps, code.TenantID, "terraform login", tenancy.Role(code.Role), code.UserID, cappedTerraformLifetime(ctx, deps, code), &scope)
		if err != nil {
			slog.ErrorContext(ctx, "terraform oauth: mint token failed", "err", err)
			writeTerraformOAuthError(c, http.StatusInternalServerError, "server_error", "failed to issue token")
			return
		}
		recordTerraformLoginMint(c, deps, code, scope, issued)

		setNoStore(c)
		c.JSON(http.StatusOK, gin.H{
			"access_token": issued.Plaintext,
			"token_type":   "bearer",
		})
	}
}

// cappedTerraformLifetime is the lifetime the approver asked for, lowered to
// the tenant's current ceiling if it was tightened since approval. A token that
// never expires becomes one that lives for the ceiling.
func cappedTerraformLifetime(ctx context.Context, deps Deps, code terraformOAuthCode) tokenLifetime {
	_, err := resolveTokenLifetime(ctx, deps, code.TenantID, code.Lifetime)
	var above errTokenLifetimeAboveCeiling
	var never errTokenNeverAboveCeiling
	switch {
	case errors.As(err, &above):
		return tokenLifetime{Days: int(above.ceilingDays)}
	case errors.As(err, &never):
		return tokenLifetime{Days: int(never.ceilingDays)}
	}
	return code.Lifetime
}

// recordTerraformLoginMint audits the token a login exchange minted. The
// exchange is unauthenticated, so the actor and tenant come from the code the
// approving session signed.
func recordTerraformLoginMint(c *gin.Context, deps Deps, code terraformOAuthCode, scope auth.TokenScope, token auth.Token) {
	if deps.Audit == nil {
		return
	}
	ctx := c.Request.Context()
	event := audit.Event{
		Actor:    code.UserID,
		Action:   audit.ActionTokenCreate,
		TenantID: code.TenantID,
		Detail: fmt.Sprintf("name=%q role=%s permissions=%s registries=%s via=terraform_login",
			"terraform login", code.Role, strings.Join(scope.Permissions, ","), registriesForAudit(scope)),
		Metadata: map[string]any{"ip": c.ClientIP(), "user_agent": c.Request.UserAgent()},
	}
	if token.ExpiresAt != nil {
		event.Detail += " expires_at=" + token.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if err := deps.Audit.Record(ctx, event); err != nil {
		slog.WarnContext(ctx, "audit record failed", "err", err)
	}
}

// terraformLoginAllowed checks that hostname is a Terraform registry and that
// principal belongs to its tenant, and returns the registry. It writes the
// error and reports false otherwise.
func terraformLoginAllowed(c *gin.Context, deps Deps, principal auth.Principal, hostname string) (registries.Registry, bool) {
	if deps.RegistryResolver == nil {
		WriteError(c, http.StatusBadRequest, CodeBadRequest, "registry logins are not available on this server")
		return registries.Registry{}, false
	}
	reg, err := deps.RegistryResolver.ResolveHost(c.Request.Context(), hostname)
	switch {
	case errors.Is(err, registries.ErrNotFound), errors.Is(err, registries.ErrRemoved):
		WriteError(c, http.StatusNotFound, CodeNotFound, "registry not found")
		return registries.Registry{}, false
	case err != nil:
		WriteInternalError(c, err, "resolve registry for terraform login")
		return registries.Registry{}, false
	}
	if reg.Ecosystem != ecosystem.Terraform {
		WriteError(c, http.StatusNotFound, CodeNotFound, "registry not found")
		return registries.Registry{}, false
	}
	if reg.TenantID != principal.TenantID {
		WriteError(c, http.StatusForbidden, CodeForbidden, "you are signed in to a different tenant than the one that owns this registry")
		return registries.Registry{}, false
	}
	return reg, true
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
	// RegistryIDs are the registries the token is limited to; none means
	// every registry of the tenant.
	RegistryIDs []string
	// Lifetime is what the approver asked of the token's life; the zero
	// value is the default.
	Lifetime tokenLifetime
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
		"g":  {strings.Join(c.RegistryIDs, ",")},
		"d":  {strconv.Itoa(c.Lifetime.Days)},
		"nv": {strconv.FormatBool(c.Lifetime.Never)},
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

	days, err := strconv.Atoi(vals.Get("d"))
	if err != nil || days < 0 {
		return terraformOAuthCode{}, errors.New("api: malformed oauth code lifetime")
	}
	var registryIDs []string
	if g := vals.Get("g"); g != "" {
		registryIDs = strings.Split(g, ",")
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
		RegistryIDs:   registryIDs,
		Lifetime:      tokenLifetime{Days: days, Never: vals.Get("nv") == "true"},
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

// terraformOAuthFallbackCodes backs the single-use check when Deps carries
// no OAuthCodes store (tests, single-instance use).
var terraformOAuthFallbackCodes = oauthcode.NewMemory()

// terraformOAuthCodeConsumed records the code's nonce and reports whether it
// was already redeemed. A store error is returned so the caller can refuse
// the exchange rather than risk a replay.
func terraformOAuthCodeConsumed(ctx context.Context, deps Deps, nonce string, expiresAt time.Time) (bool, error) {
	var store oauthcode.Store = terraformOAuthFallbackCodes
	if deps.OAuthCodes != nil {
		store = deps.OAuthCodes
	}
	first, err := store.Consume(ctx, "terraform-code:"+nonce, expiresAt.Add(time.Minute))
	return !first, err
}
