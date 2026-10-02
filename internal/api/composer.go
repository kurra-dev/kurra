package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/composerupstream"
	"github.com/kurra-dev/kurra/internal/registry"
	composerregistry "github.com/kurra-dev/kurra/internal/registry/composer"
)

// composerDistURLPurpose scopes this file's opaque dist-download tokens
// — see registry.EncodeOpaqueUpstreamURL's doc on why a fixed,
// ecosystem-specific purpose string matters (the same mechanism backs
// internal/registry/terraform's archive downloads, under its own
// "terraform-archive" purpose).
const composerDistURLPurpose = "composer-dist"

// composerAdvisoryPath is the repo-relative route kurra serves Composer's
// security-advisory API on — see composerServeAdvisories.
const composerAdvisoryPath = "api/security-advisories"

const (
	composerAdvisoryMaxRequest  = 1 << 20
	composerAdvisoryMaxResponse = 16 << 20
)

// withComposerAuth requires a token as the HTTP Basic password —
// Composer's own auth.json "http-basic": {host: {username, password}}
// convention
// (https://getcomposer.org/doc/articles/http-basic-authentication.md).
// Composer has no native bearer convention. Applies uniformly across
// this whole ecosystem's routes, dist/{token} download included: unlike
// internal/registry/terraform's archive route (which authenticates
// purely off its own signed token, since a real `terraform` client never
// forwards registry credentials to an opaque download_url even when
// it's rewritten to the registry's own host), a real Composer client's
// auth.json is matched by host, not by path — since dist.url gets
// rewritten to this same host, the client sends the same Basic
// credentials for it automatically. Verified against real Composer 2 (dist
// download included) — see tests/composer/README.md.
func withComposerAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, basicPasswordToken)
}

// composerHandler serves a tenant-configured Composer repository: the
// first path segment is the upstream's slug (see
// internal/composerupstream), the rest is either packages.json, a
// p2/{vendor}/{package}[~dev].json provider document (Packagist's
// "provider v2" protocol — the only one this handler implements; v1's
// providers-url/provider-includes are stripped from packages.json, see
// rewriteComposerPackagesRoot), or an opaque dist/{token} download this
// handler itself minted while rewriting a p2 document's dist.url fields.
// A resolved upstream with Kind=="published" (see
// composerupstream.Upstream.Kind's doc) skips all of that and dispatches
// unconditionally to Deps.ComposerPublish.ServePath instead — there's no
// mirror to proxy for that row at all. dist/{token} is dispatched before
// any upstream lookup since the token alone (not a slug) already
// identifies exactly what to fetch — see composerServeDist's doc; a
// published upstream's own stored files are served under a different
// path shape (ServePath's own "files/..." case), not through this token
// mechanism. See docs/composer/README.md.
//
// @Summary		Composer repository protocol
// @Description	path is "{upstream_slug}/{rest}": packages.json and
// @Description	p2/{vendor}/{package}[~dev].json are live-proxied, mutable, and never
// @Description	cached, with every dist.url rewritten to this route's own dist/{token}
// @Description	download; dist/{token} is cache-through, decoding the signed token to
// @Description	recover the real (often third-party — GitHub/GitLab, not Packagist
// @Description	itself) dist URL.
// @Tags			composer
// @Security		BasicAuth
// @Param			path	path	string	true	"{upstream_slug}/{rest}"
// @Success		200	{object}	object	"packages.json/p2 JSON, or the requested dist archive"
// @Failure		400	{string}	string	"invalid composer path"
// @Failure		404	{string}	string	"unknown composer upstream, or unrecognized route"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/composer/{path} [get]
func composerHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := strings.Trim(c.Param("path"), "/")
		if raw == "" || strings.Contains(raw, "..") {
			c.String(http.StatusBadRequest, "invalid composer path")
			return
		}
		slug, rest, ok := strings.Cut(raw, "/")
		if !ok || slug == "" || rest == "" {
			c.String(http.StatusBadRequest, "invalid composer path")
			return
		}

		if c.Request.Method != http.MethodGet && rest != composerAdvisoryPath {
			c.String(http.StatusNotFound, "unknown composer route")
			return
		}

		principal := PrincipalFrom(c)

		// dist/{token} needs no upstream lookup at all: the token itself
		// carries the real (already resolved, possibly third-party) URL
		// — see composerServeDist's doc.
		if rest == "dist" || strings.HasPrefix(rest, "dist/") {
			composerServeDist(c, deps, principal, rest)
			return
		}

		up, err := deps.ComposerUpstreams.GetUpstreamBySlug(c.Request.Context(), principal.TenantID, slug)
		if errors.Is(err, composerupstream.ErrNotFound) {
			c.String(http.StatusNotFound, "unknown composer upstream")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "composer upstream lookup")
			return
		}

		if up.Kind == composerupstream.KindPublished {
			if deps.ComposerPublish == nil || !deps.ComposerPublish.ServePath(c, principal, up.ID, slug, rest) {
				c.String(http.StatusNotFound, "unknown composer route")
			}
			return
		}

		adapter := composerregistry.New(up.UpstreamBase)
		// Built per request, unlike every centrally-registered ecosystem
		// (cmd/kurra sets Client on those directly) — see apt.go's
		// aptHandler's identical comment and
		// the 2026-09-22 performance audit Finding 2.
		if deps.UpstreamHTTPClient != nil {
			adapter.Client = deps.UpstreamHTTPClient
		}

		switch {
		case rest == "packages.json":
			composerProxyPackagesRoot(c, deps, adapter, up, slug)
		case strings.HasPrefix(rest, "p2/") && strings.HasSuffix(rest, ".json"):
			composerProxyP2(c, deps, adapter, up, slug, rest, principal.TenantID)
		case rest == composerAdvisoryPath:
			composerServeAdvisories(c, deps, adapter, up)
		default:
			c.String(http.StatusNotFound, "unknown composer route")
		}
	}
}

// composerProxyPackagesRoot live-proxies a repo's root packages.json
// through cache.Gateway.FetchMetadataLive, then rewrites it to point at
// this handler's own p2 route — see rewriteComposerPackagesRoot.
func composerProxyPackagesRoot(c *gin.Context, deps Deps, adapter registry.Adapter, up composerupstream.Upstream, slug string) {
	principal := PrincipalFrom(c)
	art := registry.Artifact{Ecosystem: "composer", UpstreamID: up.ID, Path: "packages.json"}
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "composer packages.json fetch failed", "slug", slug, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	if statusCode != http.StatusOK {
		c.Data(statusCode, contentType, body)
		return
	}

	rewritten, ok := rewriteOrFail(c, "composer", body, func(b []byte) ([]byte, error) {
		return rewriteComposerPackagesRoot(b, c, slug)
	})
	if !ok {
		return
	}
	c.Data(http.StatusOK, "application/json", rewritten)
}

// composerServeAdvisories serves Composer's security-advisory API
// (packages[] by GET or form POST) in place of the upstream's own
// api-url, which rewriteComposerPackagesRoot points here: Composer sends
// every required name to that URL, so the tenant's hosted names are
// dropped (answered with no advisories) before the rest are POSTed to
// the upstream's advertised api-url (UP-CP-14).
func composerServeAdvisories(c *gin.Context, deps Deps, adapter *composerregistry.Adapter, up composerupstream.Upstream) {
	ctx := c.Request.Context()
	principal := PrincipalFrom(c)

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, composerAdvisoryMaxRequest)
	if err := c.Request.ParseForm(); err != nil {
		c.String(http.StatusBadRequest, "invalid advisory request")
		return
	}
	seen := make(map[string]bool)
	var names []string
	for key, values := range c.Request.Form {
		if key != "packages" && !strings.HasPrefix(key, "packages[") {
			continue
		}
		for _, name := range values {
			if name != "" && !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}

	if deps.ComposerPublish != nil && len(names) > 0 {
		hosted, err := deps.ComposerPublish.HostedNames(ctx, principal.TenantID, names)
		if err != nil {
			slog.WarnContext(ctx, "composer advisory hosted-name lookup failed", "err", err)
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}
		kept := names[:0]
		for _, name := range names {
			if !hosted[name] {
				kept = append(kept, name)
			}
		}
		names = kept
	}
	if len(names) == 0 {
		c.JSON(http.StatusOK, gin.H{"advisories": gin.H{}})
		return
	}

	apiURL, ok := composerUpstreamAdvisoryURL(c, deps, adapter, up)
	if !ok {
		return
	}
	if apiURL == "" {
		c.JSON(http.StatusOK, gin.H{"advisories": gin.H{}})
		return
	}

	art := registry.Artifact{Ecosystem: "composer", UpstreamID: up.ID, Path: composerAdvisoryPath}
	if err := deps.Gateway.WaitUpstream(ctx, principal, art, adapter); err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	form := url.Values{"packages[]": names}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, strings.NewReader(form.Encode()))
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// The api-url can name another host; the registry credential only
	// goes to the registry's own host.
	if req.URL.Host == adapter.UpstreamHost() {
		cred, err := deps.Gateway.ResolveCredential(ctx, principal, art)
		if err != nil {
			logCredentialUnavailable(c, art, err)
			c.String(http.StatusBadGateway, "upstream credential unavailable")
			return
		}
		if cred != nil {
			registry.ApplyCredential(req, *cred)
		}
	}
	resp, err := adapter.Client.Do(req)
	if err != nil {
		slog.WarnContext(ctx, "composer advisory fetch failed", "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, composerAdvisoryMaxResponse+1))
	if err != nil || resp.StatusCode != http.StatusOK || len(body) > composerAdvisoryMaxResponse || !json.Valid(body) {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	c.Data(http.StatusOK, "application/json", body)
}

// composerUpstreamAdvisoryURL reads the upstream packages.json's
// security-advisories api-url, resolved against the upstream base. ""
// means the upstream advertises none; ok=false means a response was
// already written.
func composerUpstreamAdvisoryURL(c *gin.Context, deps Deps, adapter *composerregistry.Adapter, up composerupstream.Upstream) (apiURL string, ok bool) {
	ctx := c.Request.Context()
	art := registry.Artifact{Ecosystem: "composer", UpstreamID: up.ID, Path: "packages.json"}
	statusCode, body, _, err := deps.Gateway.FetchMetadataLive(ctx, PrincipalFrom(c), art, adapter)
	if err != nil || statusCode != http.StatusOK {
		slog.WarnContext(ctx, "composer packages.json fetch for advisories failed", "status", statusCode, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return "", false
	}
	var doc struct {
		SecurityAdvisories struct {
			APIURL string `json:"api-url"`
		} `json:"security-advisories"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return "", false
	}
	if doc.SecurityAdvisories.APIURL == "" {
		return "", true
	}
	base, err := url.Parse(strings.TrimSuffix(up.UpstreamBase, "/") + "/packages.json")
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return "", false
	}
	resolved, err := base.Parse(doc.SecurityAdvisories.APIURL)
	if err != nil || (resolved.Scheme != "http" && resolved.Scheme != "https") {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return "", false
	}
	return resolved.String(), true
}

// composerProxyP2 live-proxies a p2/{vendor}/{package}[~dev].json
// provider document, then rewrites every dist.url it contains — see
// rewriteComposerP2DistURLs.
func composerProxyP2(c *gin.Context, deps Deps, adapter registry.Adapter, up composerupstream.Upstream, slug, path, tenantID string) {
	principal := PrincipalFrom(c)
	art := registry.Artifact{Ecosystem: "composer", UpstreamID: up.ID, Path: path}
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "composer p2 fetch failed", "path", path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	if statusCode != http.StatusOK {
		c.Data(statusCode, contentType, body)
		return
	}

	rewritten, ok := rewriteOrFail(c, "composer", body, func(b []byte) ([]byte, error) {
		return rewriteComposerP2DistURLs(b, c, slug, tenantID)
	})
	if !ok {
		return
	}
	c.Data(http.StatusOK, "application/json", rewritten)
}

// composerServeDist decodes the opaque dist/{token} download route
// rewriteComposerP2DistURLs minted, recovers the real (already-resolved,
// possibly third-party) dist URL, and serves it through the cache.
// UpstreamID is deliberately left empty on the constructed Artifact — the
// token's URL is already fully qualified and globally unique, unlike a
// repo-relative metadata path (packages.json/p2/...), which needs
// UpstreamID to disambiguate between different tenant-configured
// upstreams that might otherwise collide at the same relative path.
//
// The token's own embedded tenantID is cross-checked against the
// request's authenticated principal — belt and suspenders against a
// token copied out of one tenant's rewritten response and replayed by
// another. Unlike internal/registry/terraform's archive route (which has
// no bearer/basic check at all and authenticates purely off the token),
// this route sits under withComposerAuth like every other composer
// route, so an ordinary principal already exists to check against — see
// withComposerAuth's doc on why that's safe to require here.
func composerServeDist(c *gin.Context, deps Deps, principal auth.Principal, rest string) {
	token := strings.TrimPrefix(rest, "dist/")
	if token == "" {
		c.String(http.StatusBadRequest, "invalid composer path")
		return
	}

	upstreamURL, tenantID, err := registry.DecodeOpaqueUpstreamURL(composerDistURLPurpose, token)
	if err != nil {
		c.String(http.StatusUnauthorized, "invalid or expired dist token")
		return
	}
	if tenantID != principal.TenantID {
		c.String(http.StatusForbidden, "dist token issued for a different tenant")
		return
	}

	// Upstream is irrelevant here — Fetch ignores it entirely and just
	// requests upstreamURL verbatim, see composerregistry.Adapter.Fetch's
	// doc.
	adapter := composerregistry.New("")
	if deps.UpstreamHTTPClient != nil {
		adapter.Client = deps.UpstreamHTTPClient
	}

	serveArtifactWithAdapter(c, deps, registry.Artifact{Ecosystem: "composer", Path: upstreamURL}, adapter)
}

// rewriteComposerPackagesRoot points a repo's root packages.json's
// metadata lookup at kurra's own p2 route, and strips the v1
// provider-lookup fields (providers-url/provider-includes/
// providers-lazy-url) this package doesn't implement — modern Composer
// (2.x, the overwhelming majority of real clients) only ever consults
// metadata-url; only ancient (Composer 1.x) clients fall back to those,
// a documented, deliberate v1 gap (same "documented, deliberate gaps"
// posture as internal/registry/apt's own doc).
func rewriteComposerPackagesRoot(body []byte, c *gin.Context, slug string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	doc["metadata-url"] = SelfBaseURL(c) + "/composer/" + slug + "/p2/%package%.json"
	delete(doc, "providers-url")
	delete(doc, "provider-includes")
	delete(doc, "providers-lazy-url")
	// Composer POSTs every required name to api-url (UP-CP-14).
	if sa, ok := doc["security-advisories"].(map[string]any); ok {
		if _, ok := sa["api-url"]; ok {
			sa["api-url"] = SelfBaseURL(c) + "/composer/" + slug + "/" + composerAdvisoryPath + "/"
		}
	}

	return json.Marshal(doc)
}

// rewriteComposerP2DistURLs points every version entry's dist.url at
// kurra's own opaque dist/{token} download route, recovering the real
// URL only when that route is actually fetched — see
// registry.EncodeOpaqueUpstreamURL's doc on why the URL travels signed
// rather than in the clear. Walks the whole decoded document rather than
// assuming a fixed {"packages": {name: [...]}} shape, since a p2
// response may be Packagist's "minified" composer/2.0 variant.
// Verified with a real `composer install` against Packagist's psr/log.
func rewriteComposerP2DistURLs(body []byte, c *gin.Context, slug, tenantID string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	base := SelfBaseURL(c) + "/composer/" + slug + "/dist/"
	rewriteComposerDistURLsIn(doc, base, tenantID)

	return json.Marshal(doc)
}

func rewriteComposerDistURLsIn(v any, base, tenantID string) {
	switch val := v.(type) {
	case map[string]any:
		if dist, ok := val["dist"].(map[string]any); ok {
			if u, ok := dist["url"].(string); ok && u != "" {
				dist["url"] = base + registry.EncodeOpaqueUpstreamURL(composerDistURLPurpose, u, tenantID)
			}
		}
		for _, child := range val {
			rewriteComposerDistURLsIn(child, base, tenantID)
		}
	case []any:
		for _, child := range val {
			rewriteComposerDistURLsIn(child, base, tenantID)
		}
	}
}
