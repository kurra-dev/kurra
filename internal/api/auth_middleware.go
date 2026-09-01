package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
)

// principalContextKey is the gin.Context key withToken stores the
// authenticated auth.Principal under.
const principalContextKey = "principal"

// tokenExtractor pulls a bearer token's plaintext out of a request. Each
// ecosystem file (npm.go, pypi.go, nuget.go) picks the scheme its own real
// tooling actually sends and defines its own with*Auth wrapper around
// withToken — there's no single "withAuth" every ecosystem shares, so a
// scheme change for one can't silently reach the others. See
// the architecture doc.
type tokenExtractor func(r *http.Request) (string, bool)

// withToken returns middleware that requires a token extract can find and
// verify, attaching the resulting auth.Principal to the gin context.
func withToken(tokens auth.TokenStore, extract tokenExtractor) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := extract(c.Request)
		if !ok || token == "" {
			c.String(http.StatusUnauthorized, "missing or malformed Authorization header")
			c.Abort()
			return
		}

		principal, err := tokens.VerifyToken(c.Request.Context(), token)
		if err != nil {
			c.String(http.StatusUnauthorized, "invalid or revoked token")
			c.Abort()
			return
		}

		c.Set(principalContextKey, principal)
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
// just retries with Basic once configured). Exported so an
// enterprise-only virtual Helm registry (enterprise/helmvirtual) can use
// the same wrapper pypi.go does — see the architecture doc's "Extending
// kurra" section.
func WithBasicAuth(tokens auth.TokenStore) gin.HandlerFunc {
	return withToken(tokens, basicPasswordToken)
}

// withAdminAuth requires a bearer token for kurra's own admin API — not
// an ecosystem convention, so it's not any ecosystem's concern. Doesn't
// share withToken's body with the ecosystem with*Auth wrappers below
// (bearerToken's a match, but the error response isn't): the admin API
// uses the structured APIError envelope (contributing/api.md §4), which
// must never leak into an ecosystem protocol response.
func withAdminAuth(tokens auth.TokenStore) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := bearerToken(c.Request)
		if !ok || token == "" {
			WriteError(c, http.StatusUnauthorized, CodeUnauthorized, "missing or malformed Authorization header")
			return
		}

		principal, err := tokens.VerifyToken(c.Request.Context(), token)
		if err != nil {
			WriteError(c, http.StatusUnauthorized, CodeUnauthorized, "invalid or revoked token")
			return
		}

		c.Set(principalContextKey, principal)
		c.Next()
	}
}

// PrincipalFrom returns the auth.Principal attached by a with*Auth
// middleware. Panics if called outside one. Exported so a standalone
// route handler registered from outside this package (e.g. an
// enterprise-only PUT/DELETE handler — see NpmPublishExtension) can pull
// the principal the same way every in-package handler does.
func PrincipalFrom(c *gin.Context) auth.Principal {
	return c.MustGet(principalContextKey).(auth.Principal)
}
