package api

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// registerSPARoutes serves the built web console (webFS — see
// web/embed.go) under /dashboard/*, only when webFS is non-nil (i.e.
// KURRA_WEB_UI_ENABLED is set — see cmd/kurra/main.go). webFS is rooted
// at the built dist/ directory's contents (index.html, assets/, ...),
// not at "dist" itself — the caller fs.Sub's that off before passing it
// in.
//
// Any sub-path that doesn't match a real file falls back to index.html
// — standard SPA client-side-routing behavior: vite.config.ts's
// `base: "/dashboard/"` means the router itself only ever handles paths
// under /dashboard, so a deep link (e.g. /dashboard/upstreams) has to
// resolve to the same index.html a bare /dashboard/ load would, letting
// TanStack Router take it from there client-side.
func registerSPARoutes(engine *gin.Engine, webFS fs.FS) {
	registerSPARoutesAt(engine, "/dashboard", webFS)
}

// registerSPARoutesAt is registerSPARoutes for an arbitrary prefix (no
// trailing slash), e.g. /dashboard-new for the new console (web-new/embed.go).
// gin matches "/dashboard/*any" and "/dashboard-new/*any" independently.
func registerSPARoutesAt(engine *gin.Engine, prefix string, webFS fs.FS) {
	registerSPA(engine, prefix, webFS, false)
}

// registerStrictSPARoutesAt is registerSPARoutesAt, except a missing file
// under assets/ is a real 404 instead of index.html: a failed script or
// stylesheet load then reports "not found" rather than "Unexpected token
// <". Used for /dashboard-new only; /dashboard keeps its fallback.
func registerStrictSPARoutesAt(engine *gin.Engine, prefix string, webFS fs.FS) {
	registerSPA(engine, prefix, webFS, true)
}

func registerSPA(engine *gin.Engine, prefix string, webFS fs.FS, strictAssets bool) {
	if webFS == nil {
		return
	}

	fileServer := http.StripPrefix(prefix, http.FileServer(http.FS(webFS)))

	csp := apiCSP
	if index, err := fs.ReadFile(webFS, "index.html"); err == nil {
		csp = pageCSP(index)
	}

	engine.GET(prefix+"/*any", func(c *gin.Context) {
		c.Header("Content-Security-Policy", csp)
		upath := strings.TrimPrefix(c.Param("any"), "/")
		if upath == "" {
			upath = "index.html"
		}
		if info, err := fs.Stat(webFS, upath); err != nil || info.IsDir() {
			if strictAssets && strings.HasPrefix(upath, "assets/") {
				http.NotFound(c.Writer, c.Request)
				return
			}
			// No real file at this path (a client-side route like
			// /dashboard/upstreams, or a bare directory) — hand the
			// router index.html and let the SPA take it from there.
			c.Request.URL.Path = prefix + "/"
		}
		fileServer.ServeHTTP(c.Writer, c.Request)
	})
}
