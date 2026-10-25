package api

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// dashboardPrefix is where the web console lives (no trailing slash).
const dashboardPrefix = "/dashboard"

// registerSPARoutes serves the built web console (webFS, see web/embed.go)
// under /dashboard/*, only when webFS is non-nil. webFS is rooted at the built
// directory's contents (index.html, assets/, ...), not at "dist-app" itself;
// the caller fs.Sub's that off before passing it in.
//
// Any sub-path that doesn't match a real file falls back to index.html, the
// standard SPA client-side-routing behavior: the router only ever handles
// paths under /dashboard, so a deep link (e.g. /dashboard/packages) has to
// resolve to the same index.html a bare /dashboard/ load would. A missing file
// under assets/ is a real 404 instead, so a failed script or stylesheet load
// reports "not found" rather than "Unexpected token <".
func registerSPARoutes(engine *gin.Engine, webFS fs.FS) {
	if webFS == nil {
		return
	}

	fileServer := http.StripPrefix(dashboardPrefix, http.FileServer(http.FS(webFS)))

	// The bare root has nothing to serve; send it to the console. Temporary,
	// so a browser doesn't cache it past a future landing page.
	toConsole := func(c *gin.Context) { c.Redirect(http.StatusFound, dashboardPrefix+"/") }
	engine.GET("/", toConsole)
	engine.HEAD("/", toConsole)

	csp := apiCSP
	if index, err := fs.ReadFile(webFS, "index.html"); err == nil {
		csp = pageCSP(index)
	}

	engine.GET(dashboardPrefix+"/*any", func(c *gin.Context) {
		c.Header("Content-Security-Policy", csp)
		upath := strings.TrimPrefix(c.Param("any"), "/")
		if upath == "" {
			upath = "index.html"
		}
		if info, err := fs.Stat(webFS, upath); err != nil || info.IsDir() {
			if strings.HasPrefix(upath, "assets/") {
				http.NotFound(c.Writer, c.Request)
				return
			}
			// No real file at this path (a client-side route like
			// /dashboard/packages, or a bare directory): hand the router
			// index.html and let the SPA take it from there.
			c.Request.URL.Path = dashboardPrefix + "/"
		}
		fileServer.ServeHTTP(c.Writer, c.Request)
	})
}
