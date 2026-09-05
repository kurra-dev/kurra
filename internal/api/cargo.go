package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

const cargoIndexUpstream = "https://index.crates.io"

// withCargoAuth requires a token as cargo's raw Authorization header value
// — see cargoAuthToken for why this isn't bearerToken.
func withCargoAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, cargoAuthToken)
}

// cargoAuthToken extracts cargo's Authorization header verbatim, with no
// scheme prefix to strip. Per RFC 3139 ("registry auth"): "The
// authorization token would be sent as an HTTP header... Authorization:
// <token>" — confirmed by the current Cargo Book
// (registry-web-api.html: "Cargo includes the Authorization header for
// requests that require authentication. The header value is the API
// token."), unlike npm/NuGet's "Bearer <token>" or PyPI's Basic password.
// Not verified against a real cargo binary — none is installed in this
// environment; see tests/cargo/README.md.
func cargoAuthToken(r *http.Request) (string, bool) {
	token := r.Header.Get("Authorization")
	return token, token != ""
}

// cargoHandler serves every cargo route under one catch-all: gin's route
// tree, unlike stdlib's ServeMux, won't let a catch-all ("*path") share a
// parent node with a static sibling route at all (see gomod.go's doc
// comment for a related but different net/http.ServeMux-vs-gin routing
// difference) — and cargo genuinely needs three different shapes directly
// under /cargo/: its own config.json, a fixed download route, and an
// arbitrary-depth sparse index. So they're dispatched here instead of as
// separate registrations. Wire as:
//
//	engine.GET("/cargo/*path", withCargoAuth(deps.Tokens), cargoHandler(deps))
//
// @Summary		Cargo sparse registry protocol
// @Description	https://doc.rust-lang.org/cargo/reference/registry-index.html. path
// @Description	captures the whole remaining path: "config.json" (live-proxied root
// @Description	config), "api/v1/crates/{crate}/{version}/download" (cache-through
// @Description	.crate download), or a sparse-index file path (live-proxied, mutable).
// @Tags			cargo
// @Security		BearerAuth
// @Param			path	path	string	true	"config.json, a download path, or a sparse-index path"
// @Success		200	{object}	object	"config.json document, .crate bytes, or an index file"
// @Failure		404	{string}	string	"unknown index path"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/cargo/{path} [get]
func cargoHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := strings.TrimPrefix(c.Param("path"), "/")

		if path == "config.json" {
			cargoConfigHandler(c)
			return
		}
		if crate, version, ok := cargoParseDownloadPath(path); ok {
			serveArtifact(c, deps, registry.Artifact{
				Ecosystem: "cargo",
				Name:      crate,
				Version:   version,
				Path:      crate + "-" + version + ".crate",
			})
			return
		}
		cargoIndexHandler(c, path)
	}
}

// cargoParseDownloadPath matches crates.io's own historical "dl" shape
// (api/v1/crates/{crate}/{version}/download) — see rewriteCargoConfig.
func cargoParseDownloadPath(path string) (crate, version string, ok bool) {
	rest, ok := strings.CutPrefix(path, "api/v1/crates/")
	if !ok {
		return "", "", false
	}
	rest, ok = strings.CutSuffix(rest, "/download")
	if !ok {
		return "", "", false
	}
	crate, version, ok = strings.Cut(rest, "/")
	if !ok || crate == "" || version == "" {
		return "", "", false
	}
	return crate, version, true
}

// cargoConfigHandler proxies the sparse index's root config.json, live —
// same reasoning as every other ecosystem's metadata. "dl" is rewritten to
// kurra's own download route; "auth-required" is forced to true so
// cargo keeps sending its token on every later index/download request to
// this registry (every kurra route requires one regardless of what
// upstream crates.io itself demands). "api" is left pointing at the real
// crates.io: kurra is a pull-through read cache, it doesn't implement
// the publish/yank/owners web API.
func cargoConfigHandler(c *gin.Context) {
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, cargoIndexUpstream+"/config.json", nil)
	if err != nil {
		c.String(http.StatusInternalServerError, "bad upstream request")
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		c.AbortWithStatus(resp.StatusCode)
		io.Copy(c.Writer, resp.Body)
		return
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream read failed")
		return
	}

	rewritten, err := rewriteCargoConfig(body, c)
	if err != nil {
		// Fall back to the unmodified upstream body rather than failing
		// the request outright over a rewrite issue.
		rewritten = body
	}

	c.Data(http.StatusOK, "application/json", rewritten)
}

// rewriteCargoConfig points "dl" at kurra's own download route and
// forces "auth-required" — see cargoConfigHandler.
func rewriteCargoConfig(body []byte, c *gin.Context) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	doc["dl"] = SelfBaseURL(c) + "/cargo/api/v1/crates"
	doc["auth-required"] = true

	return json.Marshal(doc)
}

// cargoIndexHandler live-proxies a per-crate sparse-index file. Treated as
// mutable — new versions get appended over time — same reasoning as npm's
// package doc: never cached. Index lines carry no upstream URLs (verified
// against real index.crates.io data), so there's nothing to rewrite. path
// is already trimmed of its leading slash — see cargoHandler's dispatch.
func cargoIndexHandler(c *gin.Context, path string) {
	segments := strings.Split(path, "/")
	name := segments[len(segments)-1]
	if name == "" || cargoIndexPath(name) != path {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, cargoIndexUpstream+"/"+path, nil)
	if err != nil {
		c.String(http.StatusInternalServerError, "bad upstream request")
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		c.Header("Content-Type", ct)
	}
	c.AbortWithStatus(resp.StatusCode)
	io.Copy(c.Writer, resp.Body)
}

// cargoIndexPath computes a crate's sparse-index path from its name, per
// https://doc.rust-lang.org/cargo/reference/registry-index.html: 1- and
// 2-character names sit directly under a directory named for their
// length, 3-character names get an extra directory for their first
// character, and longer names nest under their first four characters
// split into two two-character directories. Always lowercase, regardless
// of the crate's own (case-sensitive) name. Verified against real
// index.crates.io paths for "libc" (li/bc/libc), "cfg-if" (cf/g-/cfg-if),
// and "io" (2/io).
func cargoIndexPath(name string) string {
	lower := strings.ToLower(name)
	switch len(lower) {
	case 0:
		return ""
	case 1:
		return "1/" + lower
	case 2:
		return "2/" + lower
	case 3:
		return "3/" + lower[:1] + "/" + lower
	default:
		return lower[:2] + "/" + lower[2:4] + "/" + lower
	}
}
