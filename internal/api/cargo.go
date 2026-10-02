package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/cargo"
)

var cargoIndexUpstream = "https://index.crates.io" // var so tests can point it at a fake upstream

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
// Verified 2026-09-23 against a real cargo 1.98.1 client (cargo add +
// cargo build, end to end) — no fix needed here; see
// tests/cargo/README.md for the one client-side wrinkle that pass
// found (cargo's own credential-provider requirement, unrelated to
// this header).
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
			// Try a tenant's own published crate first (an
			// enterprise-only capability — see CargoPublishExtension),
			// falling through to the mirror only if nothing's been
			// published by this exact (crate, version).
			if deps.CargoPublish != nil && deps.CargoPublish.ServeDownload(c, PrincipalFrom(c), crate, version) {
				return
			}
			art := registry.Artifact{
				Ecosystem: "cargo",
				Name:      crate,
				Version:   version,
				Path:      crate + "-" + version + ".crate",
			}
			cksum, ok := cargoExpectedCksum(c, deps, art)
			if !ok {
				c.String(http.StatusBadGateway, "upstream unavailable")
				return
			}
			art.ExpectedSHA256 = cksum
			serveArtifact(c, deps, art)
			return
		}
		if crate, ok := cargoParseOwnersPath(path); ok {
			if deps.CargoPublish != nil {
				deps.CargoPublish.HandleOwnersGet(c, crate)
				return
			}
			c.String(http.StatusNotFound, "unknown ecosystem")
			return
		}
		cargoIndexHandler(c, deps, path)
	}
}

// cargoWriteHandler dispatches every PUT under /cargo/*path — `cargo
// publish` (api/v1/crates/new) and `cargo unyank`/`cargo owner --add`
// (the other two write actions cargo's protocol sends as a PUT) — only
// ever registered when deps.CargoPublish is non-nil (see router.go).
func cargoWriteHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := strings.TrimPrefix(c.Param("path"), "/")

		if path == "api/v1/crates/new" {
			deps.CargoPublish.HandlePublish(c)
			return
		}
		if crate, version, ok := cargoParseYankPath(path, "unyank"); ok {
			deps.CargoPublish.HandleUnyank(c, crate, version)
			return
		}
		if crate, ok := cargoParseOwnersPath(path); ok {
			deps.CargoPublish.HandleOwnersMutate(c, crate)
			return
		}
		c.String(http.StatusNotFound, "unknown cargo write path")
	}
}

// cargoDeleteHandler dispatches every DELETE under /cargo/*path —
// `cargo yank` (api/v1/crates/{crate}/{version}/yank) and `cargo owner
// --remove` (api/v1/crates/{crate}/owners) — only ever registered when
// deps.CargoPublish is non-nil (see router.go).
func cargoDeleteHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := strings.TrimPrefix(c.Param("path"), "/")

		if crate, version, ok := cargoParseYankPath(path, "yank"); ok {
			deps.CargoPublish.HandleYank(c, crate, version)
			return
		}
		if crate, ok := cargoParseOwnersPath(path); ok {
			deps.CargoPublish.HandleOwnersMutate(c, crate)
			return
		}
		c.String(http.StatusNotFound, "unknown cargo write path")
	}
}

// cargoParseYankPath matches "api/v1/crates/{crate}/{version}/<suffix>"
// where suffix is "yank" or "unyank".
func cargoParseYankPath(path, suffix string) (crate, version string, ok bool) {
	rest, ok := strings.CutPrefix(path, "api/v1/crates/")
	if !ok {
		return "", "", false
	}
	rest, ok = strings.CutSuffix(rest, "/"+suffix)
	if !ok {
		return "", "", false
	}
	crate, version, ok = strings.Cut(rest, "/")
	if !ok || crate == "" || version == "" {
		return "", "", false
	}
	// See cargoParseDownloadPath's identical check below — Cut only
	// splits on the first "/", so version can otherwise absorb extra
	// "/"/".." segments.
	if strings.Contains(crate, "..") || strings.Contains(version, "..") {
		return "", "", false
	}
	return crate, version, true
}

// cargoParseOwnersPath matches "api/v1/crates/{crate}/owners".
func cargoParseOwnersPath(path string) (crate string, ok bool) {
	rest, ok := strings.CutPrefix(path, "api/v1/crates/")
	if !ok {
		return "", false
	}
	crate, ok = strings.CutSuffix(rest, "/owners")
	return crate, ok && crate != ""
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
	// Cut only splits on the *first* "/", so version can otherwise
	// absorb extra "/"/".." segments (e.g. "foo/../../bar/download" ->
	// crate="foo", version="../../bar") that flow into
	// registry.Artifact.Path below and from there into a storage key
	// (CacheKey never strips "..").
	if strings.Contains(crate, "..") || strings.Contains(version, "..") {
		return "", "", false
	}
	return crate, version, true
}

// cargoConfigHandler proxies the sparse index's root config.json, live —
// same reasoning as every other ecosystem's metadata. "dl" is rewritten to
// kurra's own download route; "auth-required" is forced to true so
// cargo keeps sending its token on every later index/download request to
// this registry (every kurra route requires one regardless of what
// upstream crates.io itself demands). "api" always points at kurra:
// cargo sends the token to whatever host it names (UP-CARGO-03).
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
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		c.AbortWithStatus(resp.StatusCode)
		_, _ = io.Copy(c.Writer, resp.Body) // best-effort relay of the upstream error body — the client already has the real status code
		return
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream read failed")
		return
	}

	rewritten, ok := rewriteOrFail(c, "cargo", body, func(b []byte) ([]byte, error) {
		return rewriteCargoConfig(b, c)
	})
	if !ok {
		return
	}

	c.Data(http.StatusOK, "application/json", rewritten)
}

// rewriteCargoConfig points "dl" and "api" at kurra and forces
// "auth-required" — see cargoConfigHandler.
func rewriteCargoConfig(body []byte, c *gin.Context) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	doc["dl"] = SelfBaseURL(c) + "/cargo/api/v1/crates"
	doc["auth-required"] = true
	doc["api"] = SelfBaseURL(c) + "/cargo"

	return json.Marshal(doc)
}

// cargoExpectedCksum returns the sparse-index cksum a not-yet-cached .crate
// must hash to (UP-CARGO-08), or "" when there is nothing to verify against
// (already cached, no line or no cksum for the version). ok is false when
// the index can't be fetched: unverifiable bytes are refused, not cached.
func cargoExpectedCksum(c *gin.Context, deps Deps, art registry.Artifact) (cksum string, ok bool) {
	ctx := c.Request.Context()
	principal := PrincipalFrom(c)
	if cached, err := deps.Gateway.ExistsDirect(ctx, principal, art); err != nil || cached {
		return "", true // a hit is served as-is; a storage error surfaces in the fetch
	}
	adapter, found := deps.Registry.Adapter("cargo")
	if !found {
		return "", true // the fetch reports the unknown ecosystem
	}
	status, body, _, err := deps.Gateway.FetchMetadataLive(ctx, principal, registry.Artifact{Ecosystem: "cargo", Name: art.Name}, adapter)
	if err != nil || status != http.StatusOK {
		slog.WarnContext(ctx, "cargo index fetch for cksum failed", "name", art.Name, "status", status, "err", err)
		return "", false
	}
	return cargoIndexCksum(body, art.Version), true
}

// cargoIndexCksum scans index lines (one JSON object each) for version's
// cksum; the last matching line wins. Malformed lines are skipped.
func cargoIndexCksum(body []byte, version string) string {
	var cksum string
	for _, line := range bytes.Split(body, []byte("\n")) {
		var entry struct {
			Vers  string `json:"vers"`
			Cksum string `json:"cksum"`
		}
		if json.Unmarshal(line, &entry) == nil && entry.Vers == version {
			cksum = entry.Cksum
		}
	}
	return cksum
}

// cargoIndexHandler live-proxies a per-crate sparse-index file through
// cache.Gateway.FetchMetadataLive — credentialed, rate-limited against the
// same per-upstream budget as a .crate download, coalesced, and
// reputation-checked, same as every other ecosystem's metadata path (see
// the gateway standardisation plan). Treated as mutable — new
// versions get appended over time — same reasoning as npm's package doc:
// never cached. Index lines carry no upstream URLs (verified against real
// index.crates.io data), so there's nothing to rewrite. path is already
// trimmed of its leading slash — see cargoHandler's dispatch.
func cargoIndexHandler(c *gin.Context, deps Deps, path string) {
	segments := strings.Split(path, "/")
	name := segments[len(segments)-1]
	if name == "" || cargo.IndexPath(name) != path {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	principal := PrincipalFrom(c)

	// Try a tenant's own published crate first (an enterprise-only
	// capability — see CargoPublishExtension), falling through to the
	// mirror only if nothing's been published by this name. Server-built
	// from Store rows, so this bypasses the mirror's live-proxy/cache
	// entirely for a tenant-published crate — same split every other
	// ecosystem's publish support makes.
	if deps.CargoPublish != nil && deps.CargoPublish.ServeIndex(c, principal, name) {
		return
	}

	art := registry.Artifact{Ecosystem: "cargo", Name: name}
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	adapter, ok := deps.Registry.Adapter("cargo")
	if !ok {
		c.String(http.StatusNotFound, "unknown ecosystem")
		return
	}

	statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "cargo index fetch failed", "name", name, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	c.Data(statusCode, contentType, body)
}
