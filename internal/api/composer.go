package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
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

// registerComposerRoutes mounts the Composer repository protocol under
// /composer/<slug>/: every request is authenticated with the HTTP Basic
// password, then resolved to one of the tenant's Composer registries (404 for
// an unknown or removed slug), then served by that registry's kind. Errors are
// plain text. Nothing is registered without Deps.RegistryResolver.
//
// The POST route is Composer's security-advisory API, which only reads, so
// it needs the read permission like a GET.
func registerComposerRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
	g := engine.Group("/composer/:slug",
		withComposerAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, registries.Composer, "slug", asText, AsReadRequest()),
		TenantRateLimit(deps))
	// The registry root is a route too, so a request without a path is
	// answered by the slug lookup instead of a trailing-slash redirect.
	g.GET("", composerHandler(deps))
	g.GET("/*path", composerHandler(deps))
	g.POST("/*path", composerHandler(deps))
}

// composerHandler serves the Composer repository protocol of the resolved
// registry: the path after the slug is either packages.json, a
// p2/{vendor}/{package}[~dev].json provider document (Packagist's "provider
// v2" protocol — the only one this handler implements; v1's
// providers-url/provider-includes are stripped from a mirror's packages.json,
// see rewriteComposerPackagesRoot), or, on a mirror, an opaque dist/{token}
// download this handler itself minted while rewriting a p2 document's
// dist.url fields.
//
// A hosted registry answers from the packages uploaded to it, a miss is a 404
// and never reaches an upstream, and its stored zips are served under
// files/... instead of through the token mechanism. A mirror proxies its
// upstream. See docs/composer/README.md.
//
// @Summary		Composer repository protocol
// @Description	path is the part after the registry slug: packages.json and
// @Description	p2/{vendor}/{package}[~dev].json. A hosted registry answers from its
// @Description	uploaded packages (p2 documents with version_normalized and dist URLs
// @Description	under its own prefix, zips under files/{vendor}/{package}/{version}.zip),
// @Description	and a package or version it does not have is a 404 that never reaches
// @Description	an upstream. A mirror live-proxies packages.json and the p2 documents
// @Description	(mutable, never cached) with every dist.url rewritten to its own
// @Description	dist/{token} download; dist/{token} is cache-through, decoding the signed
// @Description	token to recover the real (often third-party, GitHub/GitLab) dist URL.
// @Tags			composer
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"packages.json, a p2 document, a files path, or dist/{token}"
// @Success		200	{object}	object	"packages.json/p2 JSON, or the requested archive"
// @Failure		400	{string}	string	"invalid composer path"
// @Failure		404	{string}	string	"unknown registry, package, version or route"
// @Failure		502	{string}	string	"upstream or storage unavailable"
// @Router			/composer/{slug}/{path} [get]
func composerHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		rest := strings.Trim(c.Param("path"), "/")
		if strings.Contains(rest, "..") {
			c.String(http.StatusBadRequest, "invalid composer path")
			return
		}
		if c.Request.Method != http.MethodGet && rest != composerAdvisoryPath {
			c.String(http.StatusNotFound, "unknown composer route")
			return
		}

		reg := RegistryFrom(c)
		principal := PrincipalFrom(c)
		if reg.Kind == registries.KindHosted {
			if c.Request.Method != http.MethodGet || deps.ComposerHosted == nil || !deps.ComposerHosted.ServePath(c, reg, rest) {
				c.String(http.StatusNotFound, "unknown composer route")
			}
			return
		}

		// A registry row carries its upstream URL; the URL was validated when
		// the registry was written and again at dial time by the upstream
		// HTTP client.
		if reg.UpstreamURL == "" {
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}

		// dist/{token} needs no repository lookup: the token itself carries
		// the real (already resolved, possibly third-party) URL — see
		// composerServeDist's doc.
		if rest == "dist" || strings.HasPrefix(rest, "dist/") {
			composerServeDist(c, deps, reg, principal, rest)
			return
		}

		adapter := composerregistry.New(reg.UpstreamURL)
		// Built per request, unlike every centrally-registered ecosystem
		// (cmd/kurra sets Client on those directly).
		if deps.UpstreamHTTPClient != nil {
			adapter.Client = deps.UpstreamHTTPClient
		}

		switch {
		case rest == "packages.json":
			composerProxyPackagesRoot(c, deps, adapter, reg)
		case strings.HasPrefix(rest, "p2/") && strings.HasSuffix(rest, ".json"):
			composerProxyP2(c, deps, adapter, reg, rest)
		case rest == composerAdvisoryPath:
			composerServeAdvisories(c, deps, adapter, reg)
		default:
			c.String(http.StatusNotFound, "unknown composer route")
		}
	}
}

// composerMirrorArtifact is the artifact a mirror fetches path through:
// scoped to the registry for the cache key and carrying the registry's own
// upstream credential.
func composerMirrorArtifact(reg registries.Registry, path string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:            "composer",
		Path:                 path,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
	}
}

// composerProxyPackagesRoot live-proxies a repo's root packages.json
// through cache.Gateway.FetchMetadataLive, then rewrites it to point at
// this handler's own p2 route — see rewriteComposerPackagesRoot.
func composerProxyPackagesRoot(c *gin.Context, deps Deps, adapter registry.Adapter, reg registries.Registry) {
	principal := PrincipalFrom(c)
	art := composerMirrorArtifact(reg, "packages.json")
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "composer packages.json fetch failed", "registry", reg.Slug, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	if statusCode != http.StatusOK {
		c.Data(statusCode, contentType, body)
		return
	}

	rewritten, ok := rewriteOrFail(c, "composer", body, func(b []byte) ([]byte, error) {
		return rewriteComposerPackagesRoot(b, RegistryPublicURL(c, deps.BaseURL, reg))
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
// the upstream's advertised api-url.
func composerServeAdvisories(c *gin.Context, deps Deps, adapter *composerregistry.Adapter, reg registries.Registry) {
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

	if deps.ComposerHosted != nil && len(names) > 0 {
		hosted, err := deps.ComposerHosted.HostedNames(ctx, principal.TenantID, names)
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

	apiURL, ok := composerUpstreamAdvisoryURL(c, deps, adapter, reg)
	if !ok {
		return
	}
	if apiURL == "" {
		c.JSON(http.StatusOK, gin.H{"advisories": gin.H{}})
		return
	}

	art := composerMirrorArtifact(reg, composerAdvisoryPath)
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
func composerUpstreamAdvisoryURL(c *gin.Context, deps Deps, adapter *composerregistry.Adapter, reg registries.Registry) (apiURL string, ok bool) {
	ctx := c.Request.Context()
	art := composerMirrorArtifact(reg, "packages.json")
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
	base, err := url.Parse(strings.TrimSuffix(reg.UpstreamURL, "/") + "/packages.json")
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
func composerProxyP2(c *gin.Context, deps Deps, adapter registry.Adapter, reg registries.Registry, path string) {
	principal := PrincipalFrom(c)
	art := composerMirrorArtifact(reg, path)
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
		return rewriteComposerP2DistURLs(b, RegistryPublicURL(c, deps.BaseURL, reg), principal.TenantID)
	})
	if !ok {
		return
	}
	c.Data(http.StatusOK, "application/json", rewritten)
}

// composerServeDist decodes the opaque dist/{token} download route
// rewriteComposerP2DistURLs minted, recovers the real (already-resolved,
// possibly third-party) dist URL, and serves it through the cache. The
// artifact is scoped to the registry for its cache key but carries no
// credential: the registry's own upstream credential must never go to the
// third-party host a dist URL names.
//
// The token's own embedded tenantID is cross-checked against the
// request's authenticated principal — belt and suspenders against a
// token copied out of one tenant's rewritten response and replayed by
// another. Unlike internal/registry/terraform's archive route (which has
// no bearer/basic check at all and authenticates purely off the token),
// this route sits under withComposerAuth like every other composer
// route, so an ordinary principal already exists to check against — see
// withComposerAuth's doc on why that's safe to require here.
func composerServeDist(c *gin.Context, deps Deps, reg registries.Registry, principal auth.Principal, rest string) {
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

	serveArtifactWithAdapter(c, deps, registry.Artifact{Ecosystem: "composer", Path: upstreamURL, RegistryID: reg.ID}, adapter)
}

// rewriteComposerPackagesRoot points a repo's root packages.json's
// metadata lookup at kurra's own p2 route, and strips the v1
// provider-lookup fields (providers-url/provider-includes/
// providers-lazy-url) this package doesn't implement — modern Composer
// (2.x, the overwhelming majority of real clients) only ever consults
// metadata-url; only ancient (Composer 1.x) clients fall back to those,
// a documented, deliberate v1 gap (same "documented, deliberate gaps"
// posture as internal/registry/apt's own doc).
func rewriteComposerPackagesRoot(body []byte, registryURL string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	doc["metadata-url"] = registryURL + "/p2/%package%.json"
	delete(doc, "providers-url")
	delete(doc, "provider-includes")
	delete(doc, "providers-lazy-url")
	// Composer POSTs every required name to api-url.
	if sa, ok := doc["security-advisories"].(map[string]any); ok {
		if _, ok := sa["api-url"]; ok {
			sa["api-url"] = registryURL + "/" + composerAdvisoryPath + "/"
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
func rewriteComposerP2DistURLs(body []byte, registryURL, tenantID string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	base := registryURL + "/dist/"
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
