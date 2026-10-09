package api

import (
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/session"
)

// onboardingPostGuard protects the unauthenticated POSTs that turn a signed
// token in the body into a browser session. Without it any page could submit
// a token it holds to a visitor's browser and sign them into its tenant.
// Requires the CSRF header the console sends (a cross-site form can't set
// it), a JSON body, and an Origin, when present, that is this deployment's.
func onboardingPostGuard(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetHeader(session.CSRFHeaderName) == "" {
			WriteError(c, http.StatusForbidden, CodeForbidden, "missing "+session.CSRFHeaderName+" header")
			c.Abort()
			return
		}
		if mt, _, err := mime.ParseMediaType(c.GetHeader("Content-Type")); err != nil || mt != "application/json" {
			WriteError(c, http.StatusUnsupportedMediaType, CodeBadRequest, "Content-Type must be application/json")
			c.Abort()
			return
		}
		if origin := c.GetHeader("Origin"); origin != "" && !sameOrigin(origin, deps.BaseURL, c.Request.Host) {
			WriteError(c, http.StatusForbidden, CodeForbidden, "cross-origin request refused")
			c.Abort()
			return
		}
		c.Next()
	}
}

// sameOrigin reports whether origin is baseURL's, or the request host's when
// no base URL is configured.
func sameOrigin(origin, baseURL, requestHost string) bool {
	o, err := url.Parse(origin)
	if err != nil || o.Host == "" {
		return false
	}
	if baseURL != "" {
		b, err := url.Parse(baseURL)
		return err == nil && strings.EqualFold(o.Scheme, b.Scheme) && strings.EqualFold(o.Host, b.Host)
	}
	return strings.EqualFold(o.Host, requestHost)
}
