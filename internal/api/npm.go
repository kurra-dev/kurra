package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const npmUpstream = "https://registry.npmjs.org"

// npmSecurityMaxBodyBytes bounds a security-advisory POST body — a large
// monorepo lockfile's dependency tree is still well under this.
const npmSecurityMaxBodyBytes = 10 << 20

// npmUpstreamSettingsKey is the tenancy.EffectiveSettings key a tenant's
// own private npm upstream URL lives under — see resolveNpmAdapter and
// cache.ResolveFetchMode's "New settings key" pattern
// (the architecture doc's "Extending kurra" section). Aliases
// tenancy.NpmUpstreamSettingsKey rather than redefining the string —
// enterprise/advisoryquarantine needs the same key and can't import this
// package, so the value now lives in internal/tenancy; this local name is
// kept so every existing call site/test here is unaffected.
const npmUpstreamSettingsKey = tenancy.NpmUpstreamSettingsKey

// withNpmAuth requires a bearer token — npm's own _authToken convention.
func withNpmAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, bearerToken)
}

// npmError writes an error in the {"error": "..."} shape the npm client
// prints, and aborts.
func npmError(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": message})
}

// registerNpmRoutes mounts the npm protocol under /npm/<slug>/: every
// request is authenticated, then resolved to one of the tenant's npm
// registries (404 for an unknown or removed slug), then served by that
// registry's kind. Nothing is registered without Deps.RegistryResolver.
func registerNpmRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	authenticate := withNpmAuth(deps.Tokens, deps.PermissionResolver)
	errorsAsNpm := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { npmError(c, status, message) })
	resolve := ResolveRegistry(deps.RegistryResolver, registries.NPM, "slug", errorsAsNpm)
	// npm audit POSTs, but only reads advisory data, so it needs the read
	// permission rather than the publish one.
	resolveForAudit := ResolveRegistry(deps.RegistryResolver, registries.NPM, "slug", errorsAsNpm, AsReadRequest())

	engine.GET("/npm/:slug/*pkg", authenticate, resolve, TenantRateLimit(deps), npmHandler(deps))
	engine.POST("/npm/:slug/*pkg", authenticate, resolveForAudit, TenantRateLimit(deps), npmSecurityHandler(deps))
	// Writing packages needs the publish permission (checked by resolve for
	// PUT and DELETE). The hosted-registry license is checked per write
	// inside the handlers, since unpublish must keep working when it lapses.
	engine.PUT("/npm/:slug/*pkg", authenticate, resolve, TenantRateLimit(deps), npmWriteHandler(deps, NpmHosted.HandlePublish))
	engine.DELETE("/npm/:slug/*pkg", authenticate, resolve, TenantRateLimit(deps), npmWriteHandler(deps, NpmHosted.HandleDelete))
}

// npmWriteHandler runs write on hosted registries; a mirror cannot be
// published to.
func npmWriteHandler(deps Deps, write func(NpmHosted, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		if reg.Kind != registries.KindHosted || deps.NpmHosted == nil {
			npmError(c, http.StatusMethodNotAllowed, "this registry is a mirror and cannot be published to")
			return
		}
		write(deps.NpmHosted, c)
	}
}

// npmHandler serves the npm registry protocol's read side for the resolved
// registry: a hosted registry answers from what was published to it (a miss
// is a 404, never a fetch from upstream); a mirror proxies the upstream. See
// the architecture doc for why the mirror's metadata is proxied+rewritten
// rather than cached, and docs/npm/README.md.
//
// @Summary		npm registry protocol
// @Description	Package metadata when pkg has no "/-/" tarball segment, or a tarball
// @Description	fetch when it does. A hosted registry serves what was published to it;
// @Description	a mirror proxies registry.npmjs.org (or a tenant's configured private
// @Description	upstream) with dist.tarball URLs rewritten to point back here. pkg
// @Description	captures the whole remaining path; it's not a single path segment.
// @Tags			npm
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			pkg	path	string	true	"Package name, or name/-/tarball for a tarball fetch"
// @Success		200	{object}	object	"npm package metadata document, or tarball bytes"
// @Failure		401	{object}	object	"missing/invalid token"
// @Failure		404	{object}	object	"unknown registry or package"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/npm/{slug}/{pkg} [get]
func npmHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		pkgPath := strings.TrimPrefix(c.Param("pkg"), "/")
		principal := PrincipalFrom(c)
		reg := RegistryFrom(c)
		hosted := reg.Kind == registries.KindHosted

		if strings.HasPrefix(pkgPath, "-/package/") {
			name, tag, ok := parseNpmDistTagsPath(pkgPath)
			if !ok || tag != "" { // GET of one dist-tag isn't a real npm route
				npmError(c, http.StatusNotFound, "not found")
				return
			}
			if !hosted || deps.NpmHosted == nil {
				npmError(c, http.StatusNotFound, "package not found")
				return
			}
			deps.NpmHosted.ServeDistTagsList(c, reg, name)
			return
		}

		if name, tarball, ok := strings.Cut(pkgPath, "/-/"); ok {
			// name/tarball come straight off the *pkg wildcard route with
			// no traversal check, and flow into a storage key.
			if strings.Contains(name, "..") || strings.Contains(tarball, "..") {
				c.String(http.StatusBadRequest, "invalid npm tarball path")
				return
			}
			switch {
			case !hosted:
				serveNpmTarball(c, deps, principal, name, tarball)
			case deps.NpmHosted == nil:
				npmError(c, http.StatusNotFound, "not found")
			default:
				deps.NpmHosted.ServeTarball(c, reg, name, tarball)
			}
			return
		}

		switch {
		case !hosted:
			serveNpmMetadata(c, deps, principal, reg, pkgPath)
		case deps.NpmHosted == nil:
			npmError(c, http.StatusNotFound, "not found")
		default:
			deps.NpmHosted.ServeMetadata(c, reg, pkgPath)
		}
	}
}

// parseNpmDistTagsPath parses "-/package/<name>/dist-tags[/<tag>]" into
// (name, tag, true) — tag is "" for the list/add-target-unspecified form.
// name is percent-decoded: a scoped package's "/" is encoded by real npm
// tooling here to keep the name one path segment, distinct from what
// follows it (this route has trailing segments after the name; a bare
// GET .../{pkg} packument fetch doesn't, so it never needs to). Kept here
// (not internal/npmhosted, which imports this package) since the GET
// dispatch above needs it.
func parseNpmDistTagsPath(pkgPath string) (name, tag string, ok bool) {
	rest, ok := strings.CutPrefix(pkgPath, "-/package/")
	if !ok {
		return "", "", false
	}
	encodedName, tagPart, found := strings.Cut(rest, "/dist-tags")
	if !found || encodedName == "" {
		return "", "", false
	}
	decoded, err := url.PathUnescape(encodedName)
	if err != nil {
		return "", "", false
	}
	return decoded, strings.TrimPrefix(tagPart, "/"), true
}

// serveNpmTarball serves a mirror registry's tarball fetch from the
// registry.npmjs.org (or configured private upstream) mirror, cache-through.
func serveNpmTarball(c *gin.Context, deps Deps, principal auth.Principal, name, tarball string) {
	ctx := c.Request.Context()
	adapter, _, _ := resolveNpmAdapter(ctx, deps, principal.TenantID)
	if adapter == nil {
		c.String(http.StatusNotFound, "unknown ecosystem")
		return
	}
	serveArtifactWithAdapter(c, deps, registry.Artifact{Ecosystem: "npm", Name: name, Path: tarball}, adapter)
}

// serveNpmMetadata serves a mirror registry's metadata GET
// (Gateway.FetchMetadataLive), through whichever upstream this tenant is
// configured to use — see resolveNpmAdapter. checkReputationGate runs
// before the live fetch, same as every download path
// (serveArtifact/serveArtifactWithAdapter) — see the typosquatting design.
func serveNpmMetadata(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, name string) {
	adapter, upstreamBase, _ := resolveNpmAdapter(c.Request.Context(), deps, principal.TenantID)
	if adapter == nil {
		c.String(http.StatusNotFound, "unknown ecosystem")
		return
	}

	art := registry.Artifact{Ecosystem: "npm", Name: name}
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	statusCode, body, _, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "npm metadata fetch failed", "name", name, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	if statusCode != http.StatusOK {
		c.Data(statusCode, "application/json", body)
		return
	}

	rewritten, ok := rewriteOrFail(c, "npm", body, func(b []byte) ([]byte, error) {
		return rewriteNpmTarballURLs(b, RegistryPublicURL(c, deps.BaseURL, reg), upstreamBase)
	})
	if !ok {
		return
	}

	c.Data(http.StatusOK, "application/json", rewritten)
}

// npmSecurityHandler serves npm's security-advisory protocol — POST
// `-/npm/v1/security/advisories/bulk` and `-/npm/v1/security/audits/quick`,
// the two real registry.npmjs.org endpoints `npm audit` calls. Both are
// served through the shared advisory cache (deps.Advisory) whenever it's
// configured and this tenant is on the shared default npm upstream — see
// proxyNpmSecurity's doc — and live-proxied uncached otherwise. pkg
// carries the whole remaining path the same way it does for the GET side
// (npmHandler) — dispatch here is an exact match against the two known
// subpaths, not a further wildcard split, since npm's security API has
// exactly these two routes.
//
// @Summary		npm security-advisory protocol
// @Description	Serves npm audit's two bulk-advisory endpoints through a shared,
// @Description	non-tenant-scoped advisory cache whenever this tenant is on the shared
// @Description	default upstream; a tenant with their own npm_upstream_url configured
// @Description	always live-proxies straight to it instead, uncached, status and body
// @Description	relayed as upstream sent them.
// @Tags			npm
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			pkg	path	string	true	"-/npm/v1/security/advisories/bulk or -/npm/v1/security/audits/quick"
// @Success		200	{object}	object	"advisory/audit response: cache-composed or relayed verbatim"
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		404	{string}	string	"unknown subpath"
// @Failure		413	{string}	string	"body too large"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/npm/{slug}/{pkg} [post]
func npmSecurityHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		pkgPath := strings.TrimPrefix(c.Param("pkg"), "/")
		switch pkgPath {
		case "-/npm/v1/security/advisories/bulk":
			proxyNpmSecurity(c, deps, "advisories/bulk")
		case "-/npm/v1/security/audits/quick":
			proxyNpmSecurity(c, deps, "audits/quick")
		default:
			c.String(http.StatusNotFound, "not found")
		}
	}
}

// proxyNpmSecurity dispatches one security-advisory POST to the cache-
// aware path (proxyNpmSecurityCached) when deps.Advisory is configured
// and resolveNpmAdapter resolved this tenant to the shared default npm
// upstream (isDefault) — otherwise (deps.Advisory is nil, or this tenant
// has their own npm_upstream_url configured) it live-proxies straight to
// adapter, uncached, exactly as before the shared advisory cache
// existed. A private upstream's advisory data isn't safe to fold into
// the shared cache, so isDefault is a real correctness boundary here,
// not a fallback of convenience — see Deps.Advisory's doc.
func proxyNpmSecurity(c *gin.Context, deps Deps, subpath string) {
	principal := PrincipalFrom(c)

	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, npmSecurityMaxBodyBytes))
	if err != nil {
		c.String(http.StatusRequestEntityTooLarge, "request body too large")
		return
	}

	// Real npm clients gzip this POST body under some conditions (confirmed
	// against npm 11.x) — decode once, here, so every path below always
	// sees plain JSON, whether it parses the body itself or just relays it
	// on to upstream.
	if strings.EqualFold(c.Request.Header.Get("Content-Encoding"), "gzip") {
		decoded, err := gunzipBounded(body, npmSecurityMaxBodyBytes)
		if err != nil {
			if errors.Is(err, errGzipBodyTooLarge) {
				c.String(http.StatusRequestEntityTooLarge, "request body too large")
			} else {
				c.String(http.StatusBadRequest, "invalid gzip body")
			}
			return
		}
		body = decoded
	}

	ctx := c.Request.Context()
	adapter, _, isDefault := resolveNpmAdapter(ctx, deps, principal.TenantID)
	if adapter == nil {
		c.String(http.StatusNotFound, "unknown ecosystem")
		return
	}

	if deps.NpmHosted != nil {
		body, err = stripNpmHostedAuditNames(ctx, deps.NpmHosted, principal.TenantID, subpath, body)
		if err != nil {
			slog.WarnContext(ctx, "npm audit hosted-name filter failed", "subpath", subpath, "err", err)
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}
	}

	if deps.Advisory != nil && isDefault {
		proxyNpmSecurityCached(c, deps.Advisory, subpath, body)
		return
	}

	proxyNpmSecurityLive(c, deps, principal, adapter, subpath, body)
}

// stripNpmHostedAuditNames removes the tenant's own hosted package names
// from an audit body before it reaches any upstream or the shared
// advisory cache: npm sends every name in the tree to the
// audit registry. Hosted names are answered with no advisories by
// omission. body is returned unchanged when nothing is hosted.
func stripNpmHostedAuditNames(ctx context.Context, ext NpmHosted, tenantID, subpath string, body []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse audit body: %w", err)
	}

	names := make(map[string]bool)
	switch subpath {
	case "advisories/bulk":
		for name := range doc {
			names[name] = true
		}
	case "audits/quick":
		collectNpmQuickNames(doc, names)
	}
	if len(names) == 0 {
		return body, nil
	}
	list := make([]string, 0, len(names))
	for name := range names {
		list = append(list, name)
	}
	hosted, err := ext.HostedNames(ctx, tenantID, list)
	if err != nil {
		return nil, err
	}
	if len(hosted) == 0 {
		return body, nil
	}

	switch subpath {
	case "advisories/bulk":
		for name := range hosted {
			delete(doc, name)
		}
	case "audits/quick":
		pruneNpmQuickNode(doc, hosted)
	}
	return json.Marshal(doc)
}

// collectNpmQuickNames gathers every "requires" and "dependencies" key
// in an audits/quick tree, at any depth.
func collectNpmQuickNames(node map[string]any, names map[string]bool) {
	if req, ok := node["requires"].(map[string]any); ok {
		for name := range req {
			names[name] = true
		}
	}
	deps, _ := node["dependencies"].(map[string]any)
	for name, child := range deps {
		names[name] = true
		if m, ok := child.(map[string]any); ok {
			collectNpmQuickNames(m, names)
		}
	}
}

// pruneNpmQuickNode drops hosted names from node's "requires" and
// "dependencies". A dropped dependency's own nested dependencies are
// lifted into its parent (where no sibling of that name exists), so
// public packages below a hosted one are still audited.
func pruneNpmQuickNode(node map[string]any, hosted map[string]bool) {
	if req, ok := node["requires"].(map[string]any); ok {
		for name := range req {
			if hosted[name] {
				delete(req, name)
			}
		}
	}
	deps, ok := node["dependencies"].(map[string]any)
	if !ok {
		return
	}
	for {
		lifted := make(map[string]any)
		for name, child := range deps {
			if !hosted[name] {
				continue
			}
			delete(deps, name)
			m, _ := child.(map[string]any)
			nested, _ := m["dependencies"].(map[string]any)
			for k, v := range nested {
				if _, exists := deps[k]; !exists {
					lifted[k] = v
				}
			}
		}
		if len(lifted) == 0 {
			break
		}
		for k, v := range lifted {
			if _, exists := deps[k]; !exists {
				deps[k] = v
			}
		}
	}
	for _, child := range deps {
		if m, ok := child.(map[string]any); ok {
			pruneNpmQuickNode(m, hosted)
		}
	}
}

// errGzipBodyTooLarge is gunzipBounded's sentinel for a decompressed body
// past max — distinguished from a plain decode error so the caller can
// report 413 instead of 400.
var errGzipBodyTooLarge = errors.New("gzip body exceeds max size")

// gunzipBounded decompresses body, capping the decompressed size at max
// bytes so a small gzip-bombed body can't be amplified into an oversized
// one downstream.
func gunzipBounded(body []byte, max int64) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer func() { _ = zr.Close() }()

	decoded, err := io.ReadAll(io.LimitReader(zr, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(decoded)) > max {
		return nil, errGzipBodyTooLarge
	}
	return decoded, nil
}

// proxyNpmSecurityLive relays subpath's POST body straight to adapter,
// rate-limited and credentialed the same way a metadata fetch is
// (Gateway.WaitUpstream/ResolveCredential) — there's no artifact-shaped
// cache key here, just a synthetic npm-ecosystem Artifact to bucket the
// rate limit and credential lookup under. The behavior every
// /npm/<slug>/-/npm/v1/security/* call had before the shared advisory cache
// existed — see proxyNpmSecurity's doc for when this still applies.
func proxyNpmSecurityLive(c *gin.Context, deps Deps, principal auth.Principal, adapter *npm.Adapter, subpath string, body []byte) {
	ctx := c.Request.Context()

	art := registry.Artifact{Ecosystem: "npm"}
	if err := deps.Gateway.WaitUpstream(ctx, principal, art, adapter); err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	cred, err := deps.Gateway.ResolveCredential(ctx, principal, art)
	if err != nil {
		logCredentialUnavailable(c, art, err)
		c.String(http.StatusBadGateway, "upstream credential unavailable")
		return
	}
	result, err := adapter.FetchSecurityJSON(ctx, cred, subpath, body)
	if err != nil {
		slog.WarnContext(ctx, "npm security fetch failed", "subpath", subpath, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	c.Data(result.StatusCode, "application/json", result.Body)
}

// proxyNpmSecurityCached serves subpath through the shared advisory
// cache — only reached when proxyNpmSecurity's isDefault check passes.
// Parses body into per-package-version pairs, resolves them through
// resolver (cache hits skip upstream; misses batch through the
// BatchFetchFunc cmd/kurra wired resolver with — see internal/advisory's
// package doc), and reassembles subpath's own response shape. Any error
// here (a malformed body, or an upstream/cache failure surfaced from
// Resolve) reports 502, matching proxyNpmSecurityLive's own posture on
// an upstream failure — this path has no live upstream response to
// relay verbatim on a parse failure the way the uncached path does.
func proxyNpmSecurityCached(c *gin.Context, resolver *advisory.Resolver, subpath string, body []byte) {
	ctx := c.Request.Context()

	var respBody []byte
	var err error
	switch subpath {
	case "advisories/bulk":
		respBody, err = resolveNpmAdvisoryBulk(ctx, resolver, body)
	case "audits/quick":
		respBody, err = resolveNpmAdvisoryQuick(ctx, resolver, body)
	default:
		// Unreachable: npmSecurityHandler only ever dispatches these two
		// subpaths to proxyNpmSecurity.
		c.String(http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		slog.WarnContext(ctx, "npm advisory cache resolve failed", "subpath", subpath, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	c.Data(http.StatusOK, "application/json", respBody)
}

func resolveNpmAdvisoryBulk(ctx context.Context, resolver *advisory.Resolver, body []byte) ([]byte, error) {
	pairs, passthrough, err := advisory.ParseBulkRequest(body)
	if err != nil {
		return nil, err
	}
	resolved, err := resolver.Resolve(ctx, advisory.EcosystemNPM, pairs, passthrough)
	if err != nil {
		return nil, err
	}
	return advisory.BuildBulkResponse(pairs, passthrough, resolved)
}

func resolveNpmAdvisoryQuick(ctx context.Context, resolver *advisory.Resolver, body []byte) ([]byte, error) {
	pairs, counts, err := advisory.ParseQuickRequest(body)
	if err != nil {
		return nil, err
	}
	resolved, err := resolver.Resolve(ctx, advisory.EcosystemNPM, pairs, nil)
	if err != nil {
		return nil, err
	}
	return advisory.BuildQuickResponse(pairs, resolved, counts)
}

// resolveNpmAdapter returns the *npm.Adapter this tenant's mirror
// requests should fetch through — a tenant's own configured private npm
// registry (npmUpstreamSettingsKey), or the shared default pointed at
// registry.npmjs.org if none is configured or the settings lookup fails
// — along with that adapter's upstream base URL (for
// rewriteNpmTarballURLs; the tarball leg doesn't need it) and whether the
// returned adapter is that shared default (isDefault) — proxyNpmSecurity
// uses this to decide whether the shared advisory cache may be consulted
// at all (see its doc). The default adapter is Registry's registered
// singleton, shared across every tenant exactly as before this existed;
// a configured upstream gets its own *npm.Adapter built per request
// instead, for the same reason registry/oci.Adapter is constructed per-
// request rather than registered once — see
// cache.Gateway.FetchWithAdapter's doc comment. Returns (nil, "", false)
// only if npm has no registered adapter at all (misconfiguration).
func resolveNpmAdapter(ctx context.Context, deps Deps, tenantID string) (adapter *npm.Adapter, upstreamBase string, isDefault bool) {
	def, _ := deps.Registry.Adapter("npm")
	defAdapter, _ := def.(*npm.Adapter)

	settingsResolver := deps.Gateway.Settings
	if settingsResolver == nil {
		return defAdapter, npmUpstream, true
	}
	settings, err := settingsResolver.EffectiveSettings(ctx, tenantID)
	if err != nil {
		return defAdapter, npmUpstream, true
	}
	upstreamURL, ok := settings[npmUpstreamSettingsKey].(string)
	if !ok || upstreamURL == "" {
		return defAdapter, npmUpstream, true
	}
	upstreamURL = strings.TrimSuffix(upstreamURL, "/")
	// Built per request, unlike the shared default adapter above (which
	// cmd/kurra already sets Client on) — see
	// the 2026-09-22 performance audit Finding 2. Falls back to
	// http.DefaultClient only in a test Deps with no UpstreamHTTPClient
	// wired, same posture as before this field existed.
	client := deps.UpstreamHTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	return &npm.Adapter{Upstream: upstreamURL, Client: client}, upstreamURL, false
}

// rewriteNpmTarballURLs points every version's dist.tarball at kurra's
// own registry URL (registryURL, ending in /npm/<slug>) instead of
// upstreamBase (registry.npmjs.org, or a tenant's configured private
// upstream — see resolveNpmAdapter).
func rewriteNpmTarballURLs(body []byte, registryURL, upstreamBase string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	base := registryURL + "/"

	if versions, ok := doc["versions"].(map[string]any); ok {
		for _, v := range versions {
			version, ok := v.(map[string]any)
			if !ok {
				continue
			}
			dist, ok := version["dist"].(map[string]any)
			if !ok {
				continue
			}
			tarball, ok := dist["tarball"].(string)
			if !ok {
				continue
			}
			if rel, found := strings.CutPrefix(tarball, upstreamBase+"/"); found {
				dist["tarball"] = base + rel
			}
		}
	}

	return json.Marshal(doc)
}
