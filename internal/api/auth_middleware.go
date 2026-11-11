package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/session"
)

// principalContextKey is the gin.Context key withToken stores the
// authenticated auth.Principal under.
const principalContextKey = "principal"

// setPrincipal attaches principal to c and, if a span is active, adds it as
// a tenant_id attribute — the only choke point every with*Auth path (this
// file's withToken/withAdminAuth) funnels through, and the earliest point
// tenant identity is known: TracingMiddleware (router.go) starts the
// request's span before any per-route auth middleware runs, so the span
// can't carry this attribute from the start. Fine as a span attribute
// (traces aren't aggregated by label like Prometheus is) — never used as a
// raw metric label anywhere in this codebase, see the architecture doc.
func setPrincipal(c *gin.Context, principal auth.Principal) {
	c.Set(principalContextKey, principal)
	if span := trace.SpanFromContext(c.Request.Context()); span.IsRecording() {
		span.SetAttributes(attribute.String("tenant_id", principal.TenantID))
	}
}

// tokenExtractor pulls a bearer token's plaintext out of a request. Each
// ecosystem file (npm.go, pypi.go, nuget.go) picks the scheme its own real
// tooling actually sends and defines its own with*Auth wrapper around
// withToken — there's no single "withAuth" every ecosystem shares, so a
// scheme change for one can't silently reach the others. See
// the architecture doc.
type tokenExtractor func(r *http.Request) (string, bool)

// withToken returns middleware that requires a token extract can find and
// verify, attaching the resulting auth.Principal to the gin context.
// resolver populates the principal's resolved permission set (see
// resolvePrincipalPermissions's doc) — nil is fine, meaning no permission
// check on any route reached through this path can yet enforce for real
// (see HasPermission's doc).
func withToken(tokens auth.TokenStore, resolver *PermissionResolver, extract tokenExtractor) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, extract, "")
}

// basicChallenge is the WWW-Authenticate value for clients that send
// credentials only after a 401 challenge (Maven, Gradle, NuGet).
const basicChallenge = `Basic realm="kurra"`

// withTokenChallenge is withToken plus a WWW-Authenticate header on every
// 401 when challenge is non-empty. Only ecosystems whose client waits for
// a challenge opt in, so other ecosystems' 401s stay unchanged.
func withTokenChallenge(tokens auth.TokenStore, resolver *PermissionResolver, extract tokenExtractor, challenge string) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := extract(c.Request)
		if !ok || token == "" {
			if challenge != "" {
				c.Header("WWW-Authenticate", challenge)
			}
			c.String(http.StatusUnauthorized, "missing or malformed Authorization header")
			c.Abort()
			return
		}

		principal, err := tokens.VerifyToken(c.Request.Context(), token)
		if err != nil {
			if challenge != "" {
				c.Header("WWW-Authenticate", challenge)
			}
			c.String(http.StatusUnauthorized, "invalid or revoked token")
			c.Abort()
			return
		}

		resolvePrincipalPermissions(c.Request.Context(), resolver, &principal)
		setPrincipal(c, principal)
		c.Next()
	}
}

// bearerToken extracts a token from "Authorization: Bearer <token>" — what
// npm's _authToken and CI/CD tooling generally send.
func bearerToken(r *http.Request) (string, bool) {
	return strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// basicPasswordToken extracts a token from the password field of HTTP
// Basic auth — what pip's user:token@host index-url syntax sends; pip has
// no native bearer support.
func basicPasswordToken(r *http.Request) (string, bool) {
	_, password, ok := r.BasicAuth()
	return password, ok
}

// WithBasicAuth requires HTTP Basic auth, password verified as a kurra
// token (username ignored) — pip's convention, and classic Helm repos'
// (`helm repo add <name> <url> --username x --password <token>`; helm's
// index.yaml client has no bearer-challenge flow the way OCI does, so it
// just retries with Basic once configured).
func WithBasicAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, basicPasswordToken)
}

// withAdminAuth requires either a bearer token (the CLI/CI/API-client
// path, unchanged) or, when sessions is non-nil, a valid session cookie
// (the browser/web-UI path) — not an ecosystem convention, so it's not
// any ecosystem's concern. Doesn't share withToken's body with the
// ecosystem with*Auth wrappers below (bearerToken's a match, but the
// error response isn't): the admin API uses the structured APIError
// envelope (contributing/api.md §4), which must never leak into an
// ecosystem protocol response.
//
// Both paths resolve to the same auth.Principal shape and are set under
// the same context key, so RequireAdminPermission/SameAdminTenant/etc.
// downstream need zero changes to support either.
func withAdminAuth(tokens auth.TokenStore, sessions session.Store, resolver *PermissionResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		if token, ok := bearerToken(c.Request); ok && token != "" {
			principal, err := tokens.VerifyToken(c.Request.Context(), token)
			if err != nil {
				WriteError(c, http.StatusUnauthorized, CodeUnauthorized, "invalid or revoked token")
				return
			}
			resolvePrincipalPermissions(c.Request.Context(), resolver, &principal)
			setPrincipal(c, principal)
			c.Next()
			return
		}

		if sessions == nil {
			WriteError(c, http.StatusUnauthorized, CodeUnauthorized, "missing or malformed Authorization header")
			return
		}

		raw, err := c.Cookie(session.CookieName)
		if err != nil || raw == "" {
			WriteError(c, http.StatusUnauthorized, CodeUnauthorized, "missing bearer token or session cookie")
			return
		}
		principal, err := sessions.Verify(c.Request.Context(), raw)
		if err != nil {
			if !errors.Is(err, session.ErrInvalidSession) {
				WriteInternalError(c, err, "verify session")
				return
			}
			WriteError(c, http.StatusUnauthorized, CodeUnauthorized, "invalid or expired session")
			return
		}

		// A cookie is sent automatically by the browser on any
		// cross-site request; a bearer token above isn't, so it needs
		// no equivalent check. See session.CSRFHeaderName.
		if isStateChangingMethod(c.Request.Method) && c.GetHeader(session.CSRFHeaderName) == "" {
			WriteError(c, http.StatusForbidden, CodeForbidden, "missing "+session.CSRFHeaderName+" header on a state-changing session request")
			return
		}

		if principal.TenantID == "" {
			// An organization session lives on its organization role: without
			// one it grants nothing, the same as a session whose membership
			// was removed.
			if !holdsOrgRole(c, resolver, principal) {
				WriteError(c, http.StatusUnauthorized, CodeUnauthorized, "invalid or expired session")
				return
			}
			if !organizationSessionRoute(c.FullPath()) {
				WriteError(c, http.StatusForbidden, CodeNoTenant, "this needs a tenant: switch into one of your tenants, or ask an organization owner to add you to one")
				return
			}
		}

		resolvePrincipalPermissions(c.Request.Context(), resolver, &principal)
		setPrincipal(c, principal)
		c.Set(sessionAuthContextKey, true)
		c.Next()
	}
}

// holdsOrgRole reports whether principal's user holds a role in its
// organization. A lookup error counts as no role, so the request fails
// closed.
func holdsOrgRole(c *gin.Context, resolver *PermissionResolver, principal auth.Principal) bool {
	if resolver == nil {
		return false
	}
	role, err := resolver.OrgRole(c.Request.Context(), principal.UserID, principal.OrganizationID)
	return err == nil && role != ""
}

// organizationSessionRoutes are the routes, outside an organization's own
// /organizations/:org_id tree, that a session with no tenant may use: the
// caller's own account, the permission catalog, and switching into a tenant.
var organizationSessionRoutes = map[string]bool{
	"/api/v1/me":                            true,
	"/api/v1/me/sessions":                   true,
	"/api/v1/me/sessions/:session_id":       true,
	"/api/v1/me/invites":                    true,
	"/api/v1/me/invites/:invite_id/accept":  true,
	"/api/v1/me/invites/:invite_id/decline": true,
	"/api/v1/organizations":                 true,
	"/api/v1/permissions":                   true,
	"/api/v1/tenants/:tenant_id/sessions":   true,
}

// organizationSessionRoute reports whether the route fullPath matched may be
// called from an organization session. Every organization route qualifies;
// they authorize by the caller's organization role, never by a tenant.
func organizationSessionRoute(fullPath string) bool {
	return organizationSessionRoutes[fullPath] ||
		strings.HasPrefix(fullPath, "/api/v1/organizations/:org_id/") ||
		fullPath == "/api/v1/organizations/:org_id"
}

// sessionAuthContextKey is set on a request withAdminAuth authenticated with
// a browser session cookie. A bearer token never sets it, even when the
// request also carries a cookie.
const sessionAuthContextKey = "session_authenticated"

// authenticatedBySession reports whether c was authenticated by a browser
// session rather than a bearer token.
func authenticatedBySession(c *gin.Context) bool {
	v, _ := c.Get(sessionAuthContextKey)
	ok, _ := v.(bool)
	return ok
}

// isStateChangingMethod reports whether method needs the CSRF header
// check above — GET/HEAD/OPTIONS are assumed side-effect-free, same
// assumption SameSite=Lax itself makes.
func isStateChangingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

// PrincipalFrom returns the auth.Principal attached by a with*Auth
// middleware. Panics if called outside one. Exported so a standalone
// route handler registered from outside this package (e.g. the hosted
// npm PUT/DELETE handlers — see NpmHosted) can pull
// the principal the same way every in-package handler does.
func PrincipalFrom(c *gin.Context) auth.Principal {
	return c.MustGet(principalContextKey).(auth.Principal)
}
