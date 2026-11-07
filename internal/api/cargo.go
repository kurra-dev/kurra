package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	cargoreg "github.com/kurra-dev/kurra/internal/registry/cargo"
)

// withCargoAuth requires a token as cargo's raw Authorization header value
// — see cargoAuthToken for why this isn't bearerToken.
//
// Every 401 carries `WWW-Authenticate: Cargo login_url="<base URL>"`, the
// challenge Cargo's authenticated registries answer with: cargo hands it to
// the credential provider, which can show the URL where a token is obtained.
// https://doc.rust-lang.org/cargo/reference/credential-provider-protocol.html
func withCargoAuth(tokens auth.TokenStore, resolver *PermissionResolver, baseURL string) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, cargoAuthToken, cargoChallenge(baseURL))
}

// cargoChallenge is the WWW-Authenticate value of a 401, naming baseURL as
// where a token is obtained when one is configured.
func cargoChallenge(baseURL string) string {
	if baseURL == "" {
		return "Cargo"
	}
	return `Cargo login_url="` + strings.TrimRight(baseURL, "/") + `/"`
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
	// Writes check cargo:publish (yank and unyank: cargo:delete) in the
	// handler, so a refused attempt is audited with the crate it named.
	cargo := engine.Group("/cargo/:slug",
		withCargoAuth(deps.Tokens, deps.PermissionResolver, deps.BaseURL),
		ResolveRegistry(deps.RegistryResolver, ecosystem.Cargo, "slug", asCargo, WithHandlerWritePermissions()),
		TenantRateLimit(deps))
	// The registry root itself is a route too, so a request for a path of the
	// earlier unprefixed scheme (/cargo/config.json) is answered by the slug
	// lookup, not redirected to a trailing-slash path.
	cargo.GET("", cargoHandler(deps))
	cargo.GET("/*path", cargoHandler(deps))
	cargo.HEAD("", cargoHandler(deps))
	cargo.HEAD("/*path", cargoHandler(deps))
	cargo.PUT("/*path", cargoWriteHandler(deps))
	cargo.DELETE("/*path", cargoDeleteHandler(deps))
}

// requireHostedCargo reports whether the resolved registry is a hosted Cargo
// registry this build can serve writes for; otherwise it has answered 405.
// perm is the permission the write needs.
func requireHostedCargo(c *gin.Context, deps Deps, perm rbac.Permission) bool {
	if RegistryFrom(c).Kind != registries.KindHosted || deps.CargoHosted == nil {
		// Nothing is audited for a mirror, but the permission still decides
		// between 403 and 405. A hosted registry's handler checks it itself.
		if !HasPermission(PrincipalFrom(c), perm) {
			cargoError(c, http.StatusForbidden, "this token lacks the "+string(perm)+" permission")
			return false
		}
		cargoError(c, http.StatusMethodNotAllowed, "this registry is a mirror and cannot be published to")
		return false
	}
	return true
}

// cargoHandler serves the read side of the Cargo registry protocol for the
// resolved registry: a hosted registry answers from what was published to it
// (a miss is a 404, never a fetch from upstream); a mirror proxies the sparse
// index of its own upstream and caches the crates it announces.
//
// @Summary		Cargo sparse registry protocol
// @Description	https://doc.rust-lang.org/cargo/reference/registry-index.html. path
// @Description	captures the whole remaining path: "config.json", "api/v1/crates/{crate}/{version}/download"
// @Description	(.crate download), "api/v1/crates/{crate}/owners" or a sparse-index file path.
// @Description	On a hosted registry config.json is generated (dl and api under the registry's own
// @Description	URL, auth-required true), the index is built from the crates published to it and a
// @Description	crate it does not have is a 404 that never reaches an upstream. On a mirror
// @Description	config.json is the upstream's with dl and api rewritten to the registry's URL (the
// @Description	token cargo sends is never directed at the upstream), downloads are cache-through
// @Description	from the location the upstream's config.json announces (the registry's credential
// @Description	is sent to the index host only) and verified against the index checksum, and index
// @Description	files are live-proxied and served stale when the upstream is down. A crate name
// @Description	reserved by a hosted registry, or ever published to one, is a 403 with a plain-text
// @Description	reason on index and download requests, also when a copy is cached. A mirror takes
// @Description	no writes.
// @Tags			cargo
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"config.json, a download path, an owners path, or a sparse-index path"
// @Success		200	{object}	object	"config.json document, .crate bytes, or an index file"
// @Failure		403	{string}	string	"crate name reserved by a hosted registry"
// @Failure		404	{object}	object	"{errors: [{detail}]}: unknown registry, crate or path"
// @Failure		502	{string}	string	"upstream unavailable, or its credential could not be resolved"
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
		if c.Request.Method == http.MethodHead && !hosted {
			// A mirror's answers come from the upstream; a HEAD would fetch
			// the whole object just to discard it.
			c.Header("Allow", http.MethodGet)
			c.Status(http.StatusMethodNotAllowed)
			return
		}
		registryURL := RegistryPublicURL(c, deps.BaseURL, reg)

		if path == "api/v1/crates" {
			// `cargo search`: hosted registries keep no search index and a
			// mirror proxies none, so a mirror answers an empty result.
			if hosted {
				deps.CargoHosted.HandleSearch(c)
				return
			}
			c.JSON(http.StatusOK, gin.H{"crates": []any{}, "meta": gin.H{"total": 0}})
			return
		}

		if path == "config.json" {
			if hosted {
				c.JSON(http.StatusOK, cargoHostedConfig(registryURL))
				return
			}
			cargoConfigHandler(c, deps, reg, registryURL)
			return
		}
		if crate, version, ok := cargoParseDownloadPath(path); ok {
			if hosted {
				deps.CargoHosted.ServeDownload(c, reg, crate, version)
				return
			}
			serveCargoMirrorDownload(c, deps, reg, crate, version)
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
		path := strings.TrimPrefix(c.Param("path"), "/")
		perm := rbac.PermissionCargoPublish
		if _, _, ok := cargoParseYankPath(path, "unyank"); ok {
			perm = rbac.PermissionCargoDelete
		}
		if !requireHostedCargo(c, deps, perm) {
			return
		}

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
		path := strings.TrimPrefix(c.Param("path"), "/")
		perm := rbac.PermissionCargoPublish
		if _, _, ok := cargoParseYankPath(path, "yank"); ok {
			perm = rbac.PermissionCargoDelete
		}
		if !requireHostedCargo(c, deps, perm) {
			return
		}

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
//
// The upstream's config.json comes through the gateway like an index file: with
// the registry's credential, inside the upstream's rate limit, and served stale
// when the upstream is down. One that cannot be read or rewritten is a 502,
// never the upstream's own document (its "dl" and "api" would send cargo, and
// the token, straight to the upstream).
func cargoConfigHandler(c *gin.Context, deps Deps, reg registries.Registry, registryURL string) {
	principal := PrincipalFrom(c)
	art := cargoMirrorArtifact(reg, "")
	art.Path = cargoreg.ConfigPath
	if !checkEcosystemEnabled(c, deps, principal, art) {
		return
	}
	adapter, ok := cargoMirrorAdapter(deps, reg)
	if !ok {
		cargoError(c, http.StatusBadGateway, "mirror has no upstream")
		return
	}
	res, ok := cargoMirrorMetadata(c, principal, deps, art, adapter)
	if !ok {
		return
	}
	if res.StatusCode != http.StatusOK {
		slog.WarnContext(c.Request.Context(), "cargo upstream config.json unusable", "status", res.StatusCode)
		cargoError(c, http.StatusBadGateway, "upstream config.json unavailable")
		return
	}

	rewritten, ok := rewriteOrFail(c, "cargo", res.Body, func(b []byte) ([]byte, error) {
		return rewriteCargoConfig(b, registryURL)
	})
	if !ok {
		return
	}
	setStaleHeaders(c, res)
	c.Data(http.StatusOK, "application/json", rewritten)
}

// cargoMirrorArtifact is the artifact a mirror fetches name's index file
// through: scoped to the registry for the cache key and carrying the
// registry's own upstream credential.
func cargoMirrorArtifact(reg registries.Registry, name string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:            "cargo",
		Name:                 name,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
	}
}

// cargoMirrorAdapter builds the adapter for reg's own sparse index. The URL
// was validated when the registry was written and again at dial time by the
// upstream HTTP client.
func cargoMirrorAdapter(deps Deps, reg registries.Registry) (*cargoreg.Adapter, bool) {
	if cargoreg.NormalizeIndexURL(reg.UpstreamURL) == "" {
		return nil, false
	}
	return cargoreg.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient), true
}

// cargoMirrorMetadata fetches an index file or config.json through the
// gateway. On failure (no response at all, including an unresolvable
// credential) it has answered 502 in cargo's error shape and returns false.
func cargoMirrorMetadata(c *gin.Context, principal auth.Principal, deps Deps, art registry.Artifact, adapter *cargoreg.Adapter) (cache.MetadataResponse, bool) {
	res, err := deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, art, adapter)
	if err != nil {
		if errors.Is(err, cache.ErrCredentialUnavailable) {
			logCredentialUnavailable(c, art, err)
			cargoError(c, http.StatusBadGateway, "upstream credential unavailable")
			return res, false
		}
		slog.WarnContext(c.Request.Context(), "cargo upstream fetch failed", "name", art.Name, "path", art.Path, "err", err)
		cargoError(c, http.StatusBadGateway, "upstream unavailable")
		return res, false
	}
	return res, true
}

// checkCargoMirrorDenied refuses (the denial's status, plain text: cargo
// prints the body of a failed index or download request) a crate the tenant's
// hosted registries reserve or have ever hosted, and reports whether the
// request may continue. It runs before any cache or upstream access, so a copy
// cached earlier, or a stale index file, is not served either. A failed lookup
// refuses too (502): a name that might be hosted here is not worth serving.
// The reason does not say which registry or tenant reserved the name.
func checkCargoMirrorDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, name string) bool {
	if deps.MirrorDenier == nil {
		return true
	}
	den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, ecosystem.Cargo, name, reg.Addressing)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "cargo mirror deny lookup failed", "name", name, "err", err)
		c.String(http.StatusBadGateway, "could not check whether this crate name is reserved")
		return false
	}
	if den.Denied {
		writeRefusal(c, registry.Artifact{Ecosystem: string(ecosystem.Cargo)}, den.Status, reservedMessage(fmt.Sprintf("crate %q", name)))
		return false
	}
	return true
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

// serveCargoMirrorDownload serves a .crate through the cache. A crate that is
// not cached yet is fetched from the location the upstream's config.json
// announces for it (the index host's credential goes only to that host) and
// stored only if its sha256 is the index's cksum. A crate the upstream does
// not have is a 404.
func serveCargoMirrorDownload(c *gin.Context, deps Deps, reg registries.Registry, crate, version string) {
	if !cargoreg.ValidName(crate) || !cargoreg.ValidVersion(version) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	principal := PrincipalFrom(c)
	if !checkCargoMirrorDenied(c, deps, principal, reg, crate) {
		return
	}
	adapter, ok := cargoMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}

	art := cargoMirrorArtifact(reg, crate)
	art.Version = version
	art.Path = crate + "-" + version + ".crate"
	// The object lives under the registry's own prefix, so removing the
	// registry removes it.
	art.StorageKey = registries.MirrorPrefix(reg) + registry.Artifact{Ecosystem: art.Ecosystem, Name: crate, Version: version, Path: art.Path}.CacheKey()

	ctx := c.Request.Context()
	if !checkEcosystemEnabled(c, deps, principal, art) {
		return
	}
	// A hit is served as-is; a storage error surfaces in the fetch.
	if cached, err := deps.Gateway.ExistsDirect(ctx, principal, art); err == nil && !cached {
		// Learning the checksum and download location reads the upstream;
		// a crate that is refused by name or age must not cost that.
		if !checkReputationGate(c, deps, principal, art) ||
			!handleFetchError(c, deps, art, deps.Gateway.CheckNameGates(ctx, principal, art, adapter), http.StatusNotFound, http.StatusGone) {
			return
		}
		cksum, dl, ok := cargoMirrorDownloadSource(c, deps, principal, reg, adapter, crate, version)
		if !ok {
			return
		}
		art.ExpectedSHA256 = cksum
		adapter = adapter.WithDownload(dl)
	}
	serveArtifactWithAdapter(c, deps, art, adapter, registries.RouteArtifact, http.StatusNotFound, http.StatusGone)
}

// cargoMirrorDownloadSource finds what a not-yet-cached crate is fetched
// with: the index's cksum for the version ("" when the index has none) and
// the upstream's download location. ok is false when either cannot be had; the
// response has been written. Unverifiable bytes are refused, not cached.
func cargoMirrorDownloadSource(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *cargoreg.Adapter, crate, version string) (cksum, dl string, ok bool) {
	ctx := c.Request.Context()
	idx, ok := cargoMirrorMetadata(c, principal, deps, cargoMirrorArtifact(reg, crate), adapter)
	if !ok {
		return "", "", false
	}
	switch idx.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		c.String(http.StatusNotFound, "not found")
		return "", "", false
	default:
		slog.WarnContext(ctx, "cargo index fetch for cksum failed", "name", crate, "status", idx.StatusCode)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return "", "", false
	}
	cksum = cargoIndexCksum(idx.Body, version)

	cfgArt := cargoMirrorArtifact(reg, "")
	cfgArt.Path = cargoreg.ConfigPath
	cfg, ok := cargoMirrorMetadata(c, principal, deps, cfgArt, adapter)
	if !ok {
		return "", "", false
	}
	dl, err := cargoUpstreamDownload(cfg)
	if err != nil {
		slog.WarnContext(ctx, "cargo upstream config.json unusable for downloads", "status", cfg.StatusCode, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return "", "", false
	}
	return cksum, dl, true
}

// cargoUpstreamDownload reads the "dl" of an upstream config.json response.
func cargoUpstreamDownload(cfg cache.MetadataResponse) (string, error) {
	if cfg.StatusCode != http.StatusOK {
		return "", fmt.Errorf("config.json status %d", cfg.StatusCode)
	}
	var doc struct {
		DL string `json:"dl"`
	}
	if err := json.Unmarshal(cfg.Body, &doc); err != nil {
		return "", err
	}
	if doc.DL == "" {
		return "", errors.New("config.json has no dl")
	}
	return doc.DL, nil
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

// cargoYankBlocked marks every version of the crate the blocklist blocks as
// yanked in the index body, so cargo does not pick it for a new resolution;
// a lockfile pin still reaches the download, which is refused with the
// reason. Only the lines changed are rewritten.
func cargoYankBlocked(ctx context.Context, gw *cache.Gateway, principal auth.Principal, art registry.Artifact, body []byte) []byte {
	lines := bytes.Split(body, []byte("\n"))
	type entry struct {
		line int
		vers string
	}
	var entries []entry
	var versions []string
	for i, line := range lines {
		var e struct {
			Vers string `json:"vers"`
		}
		if json.Unmarshal(line, &e) == nil && e.Vers != "" {
			entries = append(entries, entry{i, e.Vers})
			versions = append(versions, e.Vers)
		}
	}
	mark, _ := BlocklistMarks(ctx, gw, principal, art, versions)
	if mark == nil {
		return body
	}
	for _, e := range entries {
		if mark(e.vers) == "" {
			continue
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(lines[e.line], &obj) != nil {
			continue
		}
		obj["yanked"] = json.RawMessage("true")
		if out, err := json.Marshal(obj); err == nil {
			lines[e.line] = out
		}
	}
	return bytes.Join(lines, []byte("\n"))
}

// cargoIndexHandler answers a per-crate sparse-index file. A mirror
// live-proxies its upstream's file through cache.Gateway.FetchMetadataLiveStale:
// credentialed, rate-limited against the upstream's own budget, coalesced,
// reputation-checked and served stale when the upstream is down. Index lines
// carry no upstream URLs, so there is nothing to rewrite. path is already
// trimmed of its leading slash.
func cargoIndexHandler(c *gin.Context, deps Deps, path string) {
	segments := strings.Split(path, "/")
	name := segments[len(segments)-1]
	if name == "" || cargoreg.IndexPath(name) != path {
		cargoError(c, http.StatusNotFound, "not found")
		return
	}

	// A hosted registry answers from the crates published to it, never from
	// the mirror's live proxy; cargoHandler has checked deps.CargoHosted.
	reg := RegistryFrom(c)
	if reg.Kind == registries.KindHosted {
		deps.CargoHosted.ServeIndex(c, reg, name)
		return
	}
	if !cargoreg.ValidName(name) {
		c.String(http.StatusNotFound, "not found")
		return
	}

	principal := PrincipalFrom(c)
	if !checkCargoMirrorDenied(c, deps, principal, reg, name) {
		return
	}
	art := cargoMirrorArtifact(reg, name)
	if !checkEcosystemEnabled(c, deps, principal, art) {
		return
	}
	if !checkReputationGate(c, deps, principal, art) {
		return
	}
	adapter, ok := cargoMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}

	res, ok := cargoMirrorMetadata(c, principal, deps, art, adapter)
	if !ok {
		return
	}
	switch res.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		// The upstream refused kurra's credential; relaying that would tell
		// cargo its own token is bad.
		slog.ErrorContext(c.Request.Context(), "cargo upstream refused the index request", "name", name, "tenant_id", principal.TenantID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream refused the request")
		return
	case http.StatusOK:
		body := res.Body
		if deps.Gateway.HasBlocklist() {
			body = cargoYankBlocked(c.Request.Context(), deps.Gateway, principal, art, body)
		}
		// The upstream's own ETag is not passed through, so one derived from
		// the bytes served lets cargo's If-None-Match be answered with a 304.
		setStaleHeaders(c, res)
		sum := sha256.Sum256(body)
		c.Header("Cache-Control", "private, no-cache")
		ServeBuffered(c, res.ContentType, `"`+hex.EncodeToString(sum[:16])+`"`, time.Time{}, body)
		return
	}
	c.Data(res.StatusCode, res.ContentType, res.Body)
}
