package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// The web console used to be served at /dashboard-new/ while the old console
// held /dashboard/. This file only keeps old bookmarks, links and in-flight
// sign-in cookies working: delete it and the one call to it in NewRouter when
// nobody has a /dashboard-new/ address left.
const legacyDashboardPrefix = "/dashboard-new"

// registerLegacyDashboardRedirect sends /dashboard-new and everything under it
// to the same path and query under /dashboard, permanently. The result always
// begins with /dashboard, so it can only land on this origin.
func registerLegacyDashboardRedirect(engine *gin.Engine) {
	redirect := func(c *gin.Context) {
		rest := strings.TrimPrefix(c.Request.URL.EscapedPath(), legacyDashboardPrefix)
		if rest == "" {
			rest = "/"
		}
		target := dashboardPrefix + rest
		if q := c.Request.URL.RawQuery; q != "" {
			target += "?" + q
		}
		c.Redirect(http.StatusMovedPermanently, target)
	}
	methods := []string{http.MethodGet, http.MethodHead}
	engine.Match(methods, legacyDashboardPrefix, redirect)
	engine.Match(methods, legacyDashboardPrefix+"/*any", redirect)
}
