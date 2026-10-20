package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// requireSession admits only a request authenticated by a browser session.
// A bearer token is refused whatever it holds: these routes act as the
// signed-in person, which a delegated credential is not.
func requireSession(c *gin.Context) {
	if !authenticatedBySession(c) {
		WriteError(c, http.StatusForbidden, CodeForbidden, "this endpoint requires a browser session")
		return
	}
	c.Next()
}

// requireSessionOrPermission admits a browser session, and a bearer token
// only when it carries perm itself.
func requireSessionOrPermission(perm rbac.Permission) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !authenticatedBySession(c) && !HasPermission(PrincipalFrom(c), perm) {
			WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient permission")
			return
		}
		c.Next()
	}
}

// requireSessionOrOwnToken admits a browser session, a bearer token holding
// perm, and a bearer token revoking the token it is using.
func requireSessionOrOwnToken(perm rbac.Permission) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := PrincipalFrom(c)
		if authenticatedBySession(c) || HasPermission(p, perm) ||
			(p.TokenID != "" && c.Param("token_id") == p.TokenID) {
			c.Next()
			return
		}
		WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient permission")
	}
}
