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
	"github.com/kurra-dev/kurra/internal/registries"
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

// cargoError writes an error in Cargo's own registry-API envelope
// (`{"errors":[{"detail":"..."}]}`), the shape cargo parses to show its user a
// real message.
func cargoError(c *gin.Context, status int, detail string) {
	c.JSON(status, gin.H{"errors": []gin.H{{"detail": detail}}})
}

// registerCargoRoutes mounts the Cargo registry protocol under
// /cargo/<slug>/: every request is authenticated with cargo's raw token, then
// resolved to one of the tenant's Cargo registries (404 for an unknown or
// removed slug), then served by that registry's kind. Errors are in cargo's
// JSON envelope. Nothing is registered without Deps.RegistryResolver.
//
// One wildcard route per method, because gin won't let a catch-all share a
// parent with static siblings and cargo needs three shapes directly under the
// registry: config.json, a fixed download route and an arbitrary-depth sparse
// index (see cargoHandler).
func registerCargoRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	asCargo := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { cargoError(c, status, message) })
	cargo := engine.Group("/cargo/:slug",
		withCargoAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, registries.Cargo, "slug", asCargo),
		TenantRateLimit(deps))
	// The registry root itself is a route too, so a request for a path of the
	// earlier unprefixed scheme (/cargo/config.json) is answered by the slug
	// lookup, not redirected to a trailing-slash path.
	cargo.GET("", cargoHandler(deps))
	cargo.GET("/*path", cargoHandler(deps))
	// ResolveRegistry has already checked the cargo:publish permission for
	// these; the hosted-registry license is checked per publish inside the
	// handler.
	cargo.PUT("/*path", cargoWriteHandler(deps))
	cargo.DELETE("/*path", cargoDeleteHandler(deps))
}

// requireHostedCargo reports whether the resolved registry is a hosted Cargo
// registry this build can serve writes for; otherwise it has answered 405.
func requireHostedCargo(c *gin.Context, deps Deps) bool {
	if RegistryFrom(c).Kind != registries.KindHosted || deps.CargoHosted == nil {
		cargoError(c, http.StatusMethodNotAllowed, "this registry is a mirror and cannot be published to")
		return false
	}
	return true
}

// cargoHandler serves the read side of the Cargo registry protocol for the
// resolved registry: a hosted registry answers from what was published to it
// (a miss is a 404, never a fetch from upstream); a mirror proxies index.crates.io.
//
// @Summary		Cargo sparse registry protocol
// @Description	https://doc.rust-lang.org/cargo/reference/registry-index.html. path
// @Description	captures the whole remaining path: "config.json", "api/v1/crates/{crate}/{version}/download"
// @Description	(.crate download), "api/v1/crates/{crate}/owners" or a sparse-index file path.
// @Description	On a hosted registry config.json is generated (dl and api under the registry's own
// @Description	URL, auth-required true), the index is built from the crates published to it and a
// @Description	crate it does not have is a 404 that never reaches crates.io. On a mirror config.json
// @Description	is the upstream's with dl and api rewritten to the registry's URL, downloads are
// @Description	cache-through and index files are live-proxied.
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"config.json, a download path, an owners path, or a sparse-index path"
// @Success		200	{object}	object	"config.json document, .crate bytes, or an index file"
// @Failure		404	{object}	object	"{errors: [{detail}]}: unknown registry, crate or path"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/cargo/{slug}/{path} [get]
func cargoHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := strings.TrimPrefix(c.Param("path"), "/")
		reg := RegistryFrom(c)
		hosted := reg.Kind == registries.KindHosted
		if hosted && deps.CargoHosted == nil {
			cargoError(c, http.StatusNotFound, "not found")
			return
		}
		registryURL := RegistryPublicURL(c, deps.BaseURL, reg)

		if path == "config.json" {
			if hosted {
				c.JSON(http.StatusOK, cargoHostedConfig(registryURL))
				return
			}
			cargoConfigHandler(c, registryURL)
			return
		}
		if crate, version, ok := cargoParseDownloadPath(path); ok {
			if hosted {
				deps.CargoHosted.ServeDownload(c, reg, crate, version)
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
			if hosted {
				deps.CargoHosted.HandleOwnersGet(c, crate)
				return
			}
			cargoError(c, http.StatusNotFound, "not found")
			return
		}
		cargoIndexHandler(c, deps, path)
	}
}

// cargoHostedConfig is the sparse index's config.json of a hosted registry.
// "auth-required" makes cargo send its token on every request, as every kurra
// route needs one. "api" always names kurra: cargo sends the token to
// whatever host it names.
func cargoHostedConfig(registryURL string) gin.H {
	return gin.H{
		"dl":            registryURL + "/api/v1/crates",
		"api":           registryURL,
		"auth-required": true,
	}
}

// cargoWriteHandler dispatches every PUT under /cargo/<slug>/*path — `cargo
// publish` (api/v1/crates/new) and `cargo unyank`/`cargo owner --add` (the
// other two write actions cargo's protocol sends as a PUT). Only a hosted
// registry takes writes.
func cargoWriteHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !requireHostedCargo(c, deps) {
			return
		}
		path := strings.TrimPrefix(c.Param("path"), "/")

		if path == "api/v1/crates/new" {
			deps.CargoHosted.HandlePublish(c)
			return
		}
		if crate, version, ok := cargoParseYankPath(path, "unyank"); ok {
			deps.CargoHosted.HandleUnyank(c, crate, version)
			return
		}
		if crate, ok := cargoParseOwnersPath(path); ok {
			deps.CargoHosted.HandleOwnersMutate(c, crate)
			return
		}
		cargoError(c, http.StatusNotFound, "unknown cargo write path")
	}
}

// cargoDeleteHandler dispatches every DELETE under /cargo/<slug>/*path —
// `cargo yank` (api/v1/crates/{crate}/{version}/yank) and `cargo owner
// --remove` (api/v1/crates/{crate}/owners). Only a hosted registry takes
// writes.
func cargoDeleteHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !requireHostedCargo(c, deps) {
			return
		}
		path := strings.TrimPrefix(c.Param("path"), "/")

		if crate, version, ok := cargoParseYankPath(path, "yank"); ok {
			deps.CargoHosted.HandleYank(c, crate, version)
			return
		}
		if crate, ok := cargoParseOwnersPath(path); ok {
			deps.CargoHosted.HandleOwnersMutate(c, crate)
			return
		}
		cargoError(c, http.StatusNotFound, "unknown cargo write path")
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

// cargoConfigHandler proxies the sparse index's root config.json of a mirror,
// live — same reasoning as every other ecosystem's metadata. "dl" is rewritten
// to the registry's own download route (registryURL is its public URL);
// "auth-required" is forced to true so cargo keeps sending its token on every
// later index/download request to this registry (every kurra route requires
// one regardless of what upstream crates.io itself demands). "api" always
// points at kurra: cargo sends the token to whatever host it names.
func cargoConfigHandler(c *gin.Context, registryURL string) {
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
		return rewriteCargoConfig(b, registryURL)
	})
	if !ok {
		return
	}

	c.Data(http.StatusOK, "application/json", rewritten)
}

// rewriteCargoConfig points "dl" and "api" at the registry (registryURL is its
// public URL) and forces "auth-required" — see cargoConfigHandler.
func rewriteCargoConfig(body []byte, registryURL string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	doc["dl"] = registryURL + "/api/v1/crates"
	doc["auth-required"] = true
	doc["api"] = registryURL

	return json.Marshal(doc)
}

// cargoExpectedCksum returns the sparse-index cksum a not-yet-cached .crate
// must hash to, or "" when there is nothing to verify against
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

	// A hosted registry answers from the crates published to it, never from
	// the mirror's live proxy; cargoHandler has checked deps.CargoHosted.
	if reg := RegistryFrom(c); reg.Kind == registries.KindHosted {
		deps.CargoHosted.ServeIndex(c, reg, name)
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
