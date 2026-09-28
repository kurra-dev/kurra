package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/session"
)

// logoutHandler serves POST /oauth/logout: revokes the caller's session
// server-side and clears the cookie. Registered only when deps.Sessions
// is configured — see Deps.Sessions's doc.
//
// @Summary		Log out
// @Description	Revokes the caller's browser session and clears its cookie. Idempotent:
// @Description	an absent or already-invalid session is a no-op success, not an error.
// @Tags			auth
// @Produce		json
// @Success		204	"logged out"
// @Failure		403	{string}	string	"missing X-Kurra-Session header"
// @Router			/oauth/logout [post]
func logoutHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		// A logout request is itself state-changing and cookie-borne —
		// same CSRF requirement withAdminAuth applies to any other
		// state-changing session request. See
		// the session auth design D4.
		if c.GetHeader(session.CSRFHeaderName) == "" {
			c.String(http.StatusForbidden, "missing %s header", session.CSRFHeaderName)
			return
		}

		if raw, err := c.Cookie(session.CookieName); err == nil && raw != "" {
			// Best-effort: an already-gone session is exactly what a
			// successful logout leaves behind anyway.
			_ = deps.Sessions.Revoke(c.Request.Context(), raw)
		}

		c.SetSameSite(http.SameSiteLaxMode)
		c.SetCookie(session.CookieName, "", -1, "/", "", true, true)
		c.Status(http.StatusNoContent)
	}
}
