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
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
)

// npmUpstream is the public npm registry. Only a mirror of exactly this
// upstream may use the shared advisory cache, whose contents are public
// advisory data.
const npmUpstream = "https://registry.npmjs.org"

// npmSecurityMaxBodyBytes bounds a security-advisory POST body — a large
// monorepo lockfile's dependency tree is still well under this.
const npmSecurityMaxBodyBytes = 10 << 20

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
	engine.HEAD("/npm/:slug/*pkg", authenticate, resolve, TenantRateLimit(deps), npmHandler(deps))
	engine.POST("/npm/:slug/*pkg", authenticate, resolveForAudit, TenantRateLimit(deps), npmSecurityHandler(deps))
	// Which permission a write needs (publish, unpublish) depends on what
	// the request turns out to do, so the hosted handler classifies it and
	// checks the permission itself. The hosted-registry license is checked
	// per write there too, since unpublish must keep working when it lapses.
	resolveForWrite := ResolveRegistry(deps.RegistryResolver, registries.NPM, "slug", errorsAsNpm, WithHandlerPermissions())
	engine.PUT("/npm/:slug/*pkg", authenticate, resolveForWrite, TenantRateLimit(deps), npmWriteHandler(deps, NpmHosted.HandlePublish))
	engine.DELETE("/npm/:slug/*pkg", authenticate, resolveForWrite, TenantRateLimit(deps), npmWriteHandler(deps, NpmHosted.HandleDelete))
}

// npmWriteHandler runs write on hosted registries; a mirror cannot be
// published to.
func npmWriteHandler(deps Deps, write func(NpmHosted, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		if reg.Kind != registries.KindHosted || deps.NpmHosted == nil {
			// The route does not check the write permission (the hosted
			// handler does), so a mirror checks that the caller may write at all.
			principal := PrincipalFrom(c)
			if !HasPermission(principal, rbac.PermissionNPMPublish) && !HasPermission(principal, rbac.PermissionNPMDelete) {
				npmError(c, http.StatusForbidden, "insufficient permission")
				return
			}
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
// @Description	fetch when it does; name/version returns one version's document (on a
// @Description	hosted registry a dist-tag such as latest works too). A hosted registry
// @Description	serves what was published to it: the full packument with publish times,
// @Description	or the abbreviated install document for the application/vnd.npm.install-v1+json
// @Description	Accept (Vary: Accept), with an ETag and 304 for If-None-Match. It also
// @Description	answers -/ping, -/package/{name}/visibility and -/package/{name}/dist-tags.
// @Description	A mirror proxies the
// @Description	upstream URL of its registry row (with the registry's upstream
// @Description	credential, if any) and rewrites dist.tarball URLs to point back here.
// @Description	A mirror answers 403 for a name reserved by a hosted registry or ever
// @Description	published to one in this tenant, including content it has cached. pkg
// @Description	captures the whole remaining path; it's not a single path segment.
// @Tags			npm
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			pkg	path	string	true	"Package name, name/version, or name/-/tarball for a tarball fetch"
// @Success		200	{object}	object	"npm package metadata document, or tarball bytes"
// @Failure		401	{object}	object	"missing/invalid token"
// @Failure		403	{object}	object	"mirror: name reserved by a hosted registry"
// @Failure		404	{object}	object	"unknown registry or package"
// @Failure		502	{string}	string	"upstream unavailable, or the reserved-name check could not run"
// @Router			/npm/{slug}/{pkg} [get]
func npmHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Trim every leading slash: npm joins a trailing-slash registry URL
		// to "/-/package/..." and sends "//-/package/...".
		pkgPath := strings.TrimLeft(c.Param("pkg"), "/")
		principal := PrincipalFrom(c)
		reg := RegistryFrom(c)
		hosted := reg.Kind == registries.KindHosted

		// `npm owner add/rm` looks the user up before it writes anything.
		// Answering that here tells the user at once that owners are not
		// supported, instead of a misleading "not found" for the package.
		if hosted && deps.NpmHosted != nil && strings.HasPrefix(pkgPath, "-/user/") {
			deps.NpmHosted.HandleUserLookup(c)
			return
		}

		switch pkgPath {
		case "-/whoami":
			npmWhoami(c, deps)
			return
		case "-/ping":
			// A mirror's ping goes on to the upstream below.
			if hosted && deps.NpmHosted != nil {
				deps.NpmHosted.ServePing(c)
				return
			}
		}

		if name, ok := parseNpmVisibilityPath(pkgPath); ok && hosted && deps.NpmHosted != nil {
			deps.NpmHosted.ServeVisibility(c, reg, name)
			return
		}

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
				serveNpmTarball(c, deps, principal, reg, name, tarball)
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

// parseNpmVisibilityPath parses "-/package/<name>/visibility".
func parseNpmVisibilityPath(pkgPath string) (name string, ok bool) {
	rest, ok := strings.CutPrefix(pkgPath, "-/package/")
	if !ok {
		return "", false
	}
	encodedName, found := strings.CutSuffix(rest, "/visibility")
	if !found || encodedName == "" {
		return "", false
	}
	decoded, err := url.PathUnescape(encodedName)
	if err != nil || strings.Contains(decoded, "..") {
		return "", false
	}
	return decoded, true
}

// npmWhoami answers `npm whoami` (GET -/whoami) with the caller's own
// identity, for hosted registries and mirrors alike: it is about the kurra
// token in use, never the upstream credential a mirror fetches with. The
// name is the user's login or display name when kurra has one; a token with
// no user is named after the token itself.
//
// @Summary		npm whoami
// @Description	Served at /npm/{slug}/-/whoami as part of the npm registry protocol
// @Description	route; answers {"username": ...} for the calling token.
// @Tags			npm
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Success		200	{object}	object	"{username}"
// @Router			/npm/{slug}/-/whoami [get]
func npmWhoami(c *gin.Context, deps Deps) {
	principal := PrincipalFrom(c)
	username := ""
	if principal.UserID != "" && deps.Profile != nil {
		p, ok, err := deps.Profile.ResolveProfile(c.Request.Context(), principal.UserID)
		if err != nil {
			slog.WarnContext(c.Request.Context(), "npm whoami profile lookup failed", "user_id", principal.UserID, "err", err)
		} else if ok {
			username = p.Login
			if username == "" {
				username = p.Name
			}
		}
	}
	if username == "" {
		switch {
		case principal.UserID != "":
			username = "user:" + principal.UserID
		case principal.ServicePrincipalID != "":
			username = principal.Actor()
		case principal.TokenID != "":
			username = "token:" + principal.TokenID
		default:
			username = "kurra"
		}
	}
	c.JSON(http.StatusOK, gin.H{"username": username})
}

// npmMirrorArtifact is the artifact a mirror fetches name through: scoped to
// the registry for the cache key and the registry's own upstream credential.
func npmMirrorArtifact(reg registries.Registry, name string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:            "npm",
		Name:                 name,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
		UpstreamURL:          reg.UpstreamURL,
	}
}

// checkNpmMirrorDenied refuses (403, npm JSON error) a name the tenant's
// hosted registries reserve or have ever hosted, and reports whether the
// request may continue. It runs before any cache or upstream access, so
// content cached earlier is not served either. A failed lookup refuses too:
// a name that might be hosted here is not worth serving.
func checkNpmMirrorDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, name string) bool {
	if deps.MirrorDenier == nil {
		return true
	}
	den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, registries.NPM, name, reg.Addressing)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "npm mirror deny lookup failed", "name", name, "err", err)
		npmError(c, http.StatusBadGateway, "could not check whether this package name is reserved")
		return false
	}
	if den.Denied {
		npmError(c, den.Status, fmt.Sprintf("package %q is reserved by a hosted registry and is not served by mirror registries", name))
		return false
	}
	return true
}

// parseNpmMirrorPath splits a packument path into the package name and an
// optional version ("name", "@scope/name", "name/1.2.3", "@scope/name/1.2.3").
// Any other shape is not a package path.
func parseNpmMirrorPath(pkgPath string) (name, version string, ok bool) {
	parts := strings.Split(pkgPath, "/")
	n := 1
	if strings.HasPrefix(pkgPath, "@") {
		n = 2
	}
	if len(parts) < n || len(parts) > n+1 {
		return "", "", false
	}
	name = strings.Join(parts[:n], "/")
	if !validNpmPackageName(name) {
		return "", "", false
	}
	if len(parts) == n+1 {
		version = parts[n]
		if !validNpmFileSegment(version) {
			return "", "", false
		}
	}
	return name, version, true
}

// validNpmNamePart reports whether s is one name component (an unscoped name
// or a scope without its "@"): npm name characters only, no leading "." or "-".
func validNpmNamePart(s string) bool {
	if s == "" || s[0] == '.' || s[0] == '-' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '.', c == '_', c == '~':
		default:
			return false
		}
	}
	return !strings.Contains(s, "..")
}

// validNpmPackageName reports whether name is an unscoped name or exactly
// "@scope/name".
func validNpmPackageName(name string) bool {
	if rest, scoped := strings.CutPrefix(name, "@"); scoped {
		scope, base, ok := strings.Cut(rest, "/")
		return ok && validNpmNamePart(scope) && validNpmNamePart(base)
	}
	return validNpmNamePart(name)
}

// validNpmFileSegment reports whether s is a single path segment of version
// or tarball-file characters.
func validNpmFileSegment(s string) bool {
	if s == "" || s == "." || strings.Contains(s, "..") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '.', c == '_', c == '~', c == '+':
		default:
			return false
		}
	}
	return true
}

// validNpmTarball reports whether tarball is the file of a package named
// name: one segment, "<unscoped name>-<rest>.tgz".
func validNpmTarball(name, tarball string) bool {
	if !validNpmPackageName(name) || !validNpmFileSegment(tarball) {
		return false
	}
	base := name[strings.LastIndexByte(name, '/')+1:]
	rest, ok := strings.CutPrefix(tarball, base+"-")
	return ok && len(rest) > len(".tgz") && strings.HasSuffix(rest, ".tgz")
}

// npmMirrorPassthrough is the set of "-/" paths a mirror forwards to its
// upstream with the registry's credential. Anything else under "-/" is not
// package data and is never sent upstream.
var npmMirrorPassthrough = map[string]bool{"-/ping": true}

// npmMirrorAdapter builds the adapter for reg's own upstream. The upstream
// URL was validated when the registry was written and again at dial time by
// the upstream HTTP client.
func npmMirrorAdapter(deps Deps, reg registries.Registry) (*npm.Adapter, string, bool) {
	upstream := strings.TrimRight(reg.UpstreamURL, "/")
	if upstream == "" {
		return nil, "", false
	}
	adapter := npm.NewForUpstream(upstream, deps.UpstreamHTTPClient)
	adapter.MaxMetadataBytes = deps.NpmMaxMetadataBytes
	return adapter, upstream, true
}

// serveNpmTarball serves a mirror registry's tarball fetch from the
// registry's upstream, cache-through. The cached object lives under the
// registry's own storage prefix, so removing the registry removes it.
func serveNpmTarball(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, name, tarball string) {
	// name and tarball together form the cache key, so they must split
	// unambiguously: "/@s/p/-/p-1.0.tgz" is the only way to ask for @s/p.
	if !validNpmTarball(name, tarball) {
		npmError(c, http.StatusNotFound, "not found")
		return
	}
	if !checkNpmMirrorDenied(c, deps, principal, reg, name) {
		return
	}
	adapter, _, ok := npmMirrorAdapter(deps, reg)
	if !ok {
		npmError(c, http.StatusBadGateway, "mirror has no upstream")
		return
	}
	art := npmMirrorArtifact(reg, name)
	art.Path = tarball
	art.StorageKey = registries.MirrorPrefix(reg) + art.Ecosystem + "/" + name + "/" + tarball
	serveArtifactWithAdapter(c, deps, art, adapter, registries.RouteArtifact)
}

// serveNpmMetadata serves a mirror registry's metadata GET
// (Gateway.FetchMetadataLive) through the registry's own upstream and
// credential. A name hosted or reserved in this tenant is refused first, then
// checkReputationGate runs before the live fetch, same as every download path
// (serveArtifact/serveArtifactWithAdapter) — see the typosquatting design.
func serveNpmMetadata(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, pkgPath string) {
	name, version := pkgPath, ""
	// Paths under "-/" are not package names; only the allowlisted ones go
	// upstream, and only if they carry nothing that escapes the path.
	if strings.HasPrefix(pkgPath, "-/") {
		if !npmMirrorPassthrough[pkgPath] || !npm.SafePath(pkgPath) {
			npmError(c, http.StatusNotFound, "not found")
			return
		}
	} else {
		var ok bool
		name, version, ok = parseNpmMirrorPath(pkgPath)
		if !ok {
			npmError(c, http.StatusNotFound, "not found")
			return
		}
		if !checkNpmMirrorDenied(c, deps, principal, reg, name) {
			return
		}
	}
	adapter, upstreamBase, ok := npmMirrorAdapter(deps, reg)
	if !ok {
		npmError(c, http.StatusBadGateway, "mirror has no upstream")
		return
	}

	art := npmMirrorArtifact(reg, name)
	art.Version = version
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}

	res, err := deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "npm metadata fetch failed", "name", name, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	statusCode, body := res.StatusCode, res.Body
	setStaleHeaders(c, res)

	if statusCode != http.StatusOK {
		c.Data(statusCode, "application/json", body)
		return
	}

	rewritten, ok := rewriteOrFail(c, "npm", body, func(b []byte) ([]byte, error) {
		return rewriteNpmTarballURLs(b, RegistryPublicURL(c, deps.BaseURL, reg), upstreamBase, name)
	})
	if !ok {
		return
	}

	// A version the download gates will refuse (blocked by a gate, or inside
	// the minimum release age) stays listed, marked deprecated with the
	// reason: npm and pnpm prefer a version that is not deprecated for a
	// range, and a client that asked for exactly it reaches the download and
	// reads the refusal. Only the body is relayed, so no upstream validator or
	// length can go stale.
	if version == "" {
		ctx := c.Request.Context()
		if marks := newListingMarks(ctx, deps, principal, art, adapter); marks.Active() {
			marked, changed, merr := npm.MarkPackument(rewritten, marks.Times, marks.Mark)
			if merr != nil {
				slog.WarnContext(ctx, "npm packument marking failed; serving unmarked", "name", name, "err", merr)
			} else if changed {
				rewritten = marked
			}
		}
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
// @Description	Serves npm audit's two bulk-advisory endpoints. A mirror of the public
// @Description	npm registry answers through a shared, non-tenant-scoped advisory
// @Description	cache; a mirror of any other upstream live-proxies to that upstream
// @Description	(with its credential), uncached, status and body relayed as upstream
// @Description	sent them. Package names that are hosted in this tenant or reserved by
// @Description	a hosted registry are removed from the request before any upstream or
// @Description	cache call and are answered with no advisories. A hosted registry has
// @Description	no advisory source and answers with none.
// @Tags			npm
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			pkg	path	string	true	"-/npm/v1/security/advisories/bulk or -/npm/v1/security/audits/quick"
// @Success		200	{object}	object	"advisory/audit response: cache-composed or relayed verbatim"
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		404	{string}	string	"unknown subpath"
// @Failure		413	{string}	string	"body too large"
// @Failure		501	{object}	object	"hosted registry, -/package/{name}/access or -/stage/package/{name}: not supported, nothing changed (needs a write permission)"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/npm/{slug}/{pkg} [post]
func npmSecurityHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		pkgPath := strings.TrimPrefix(c.Param("pkg"), "/")
		// npm access and npm stage are POSTs the hosted registry answers
		// itself (not supported); they are not advisory requests.
		if reg := RegistryFrom(c); reg.Kind == registries.KindHosted && deps.NpmHosted != nil && isNpmUnsupportedPost(pkgPath) {
			deps.NpmHosted.HandlePost(c)
			return
		}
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

// isNpmUnsupportedPost reports whether pkgPath is one of the POST routes of
// npm access ("-/package/<name>/access...") and npm stage ("-/stage/...").
func isNpmUnsupportedPost(pkgPath string) bool {
	if strings.HasPrefix(pkgPath, "-/stage/") || strings.HasPrefix(pkgPath, "-/team/") {
		return true
	}
	rest, ok := strings.CutPrefix(pkgPath, "-/package/")
	return ok && (strings.HasSuffix(rest, "/access") || strings.Contains(rest, "/access/"))
}

// proxyNpmSecurity dispatches one security-advisory POST to the cache-
// aware path (proxyNpmSecurityCached) when deps.Advisory is configured
// and the registry is a mirror of the public npm registry — otherwise
// (deps.Advisory is nil, or the mirror's upstream is another registry) it
// live-proxies straight to the adapter, uncached. A private upstream's
// advisory data isn't safe to fold into the shared cache, so this is a real
// correctness boundary, not a fallback of convenience — see Deps.Advisory's
// doc.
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
	reg := RegistryFrom(c)
	if reg.Kind == registries.KindHosted {
		// A hosted registry has no advisory source, and npm sends every name
		// in the tree here, so nothing may be forwarded to a third party.
		writeNpmNoAdvisories(c, subpath)
		return
	}
	adapter, upstreamBase, ok := npmMirrorAdapter(deps, reg)
	if !ok {
		npmError(c, http.StatusBadGateway, "mirror has no upstream")
		return
	}

	if deps.NpmHosted != nil || deps.MirrorDenier != nil {
		var empty bool
		body, empty, err = stripNpmAuditNames(ctx, deps, principal.TenantID, reg, subpath, body)
		if err != nil {
			slog.WarnContext(ctx, "npm audit name filter failed", "subpath", subpath, "err", err)
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}
		if empty {
			writeNpmNoAdvisories(c, subpath)
			return
		}
	}

	// Only a mirror of the public registry may use the shared advisory
	// cache: another upstream's advisory data is not safe to fold into it.
	if deps.Advisory != nil && strings.EqualFold(upstreamBase, npmUpstream) {
		proxyNpmSecurityCached(c, deps.Advisory, subpath, body)
		return
	}

	proxyNpmSecurityLive(c, deps, principal, reg, adapter, subpath, body)
}

// writeNpmNoAdvisories answers an audit request with an empty advisory set
// in the shape of subpath's response.
func writeNpmNoAdvisories(c *gin.Context, subpath string) {
	if subpath == "audits/quick" {
		c.Data(http.StatusOK, "application/json", []byte(`{"actions":[],"advisories":{},"muted":[],"metadata":{"vulnerabilities":{"info":0,"low":0,"moderate":0,"high":0,"critical":0},"dependencies":0,"devDependencies":0,"optionalDependencies":0,"totalDependencies":0}}`))
		return
	}
	c.Data(http.StatusOK, "application/json", []byte(`{}`))
}

// npmReservedNames returns the subset of names a mirror must not look up
// upstream: the tenant's own hosted packages and the names its hosted
// registries reserve or ever hosted.
func npmReservedNames(ctx context.Context, deps Deps, tenantID string, reg registries.Registry, names []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if deps.NpmHosted != nil {
		hosted, err := deps.NpmHosted.HostedNames(ctx, tenantID, names)
		if err != nil {
			return nil, err
		}
		for n := range hosted {
			out[n] = true
		}
	}
	if deps.MirrorDenier != nil {
		for _, n := range names {
			if out[n] {
				continue
			}
			den, err := deps.MirrorDenier.MirrorDenied(ctx, tenantID, registries.NPM, n, reg.Addressing)
			if err != nil {
				return nil, err
			}
			if den.Denied {
				out[n] = true
			}
		}
	}
	return out, nil
}

// stripNpmAuditNames removes names the tenant hosts or a hosted registry
// reserves from an audit body before it reaches any upstream or the shared
// advisory cache: npm sends every name in the tree to the audit registry.
// Those names are answered with no advisories by omission. body is returned
// unchanged when nothing is reserved; empty is true when a bulk body has no
// names left, so the caller can answer without any lookup.
func stripNpmAuditNames(ctx context.Context, deps Deps, tenantID string, reg registries.Registry, subpath string, body []byte) (out []byte, empty bool, err error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, false, fmt.Errorf("parse audit body: %w", err)
	}

	names := make(map[string]bool)
	switch subpath {
	case "advisories/bulk":
		for name := range doc {
			names[name] = true
		}
	case "audits/quick":
		collectNpmQuickNames(doc, names)
		// The root project's own name is sent too.
		if root, ok := doc["name"].(string); ok && root != "" {
			names[root] = true
		}
	}
	if len(names) == 0 {
		return body, false, nil
	}
	list := make([]string, 0, len(names))
	for name := range names {
		list = append(list, name)
	}
	reserved, err := npmReservedNames(ctx, deps, tenantID, reg, list)
	if err != nil {
		return nil, false, err
	}
	if len(reserved) == 0 {
		return body, false, nil
	}

	switch subpath {
	case "advisories/bulk":
		for name := range reserved {
			delete(doc, name)
		}
		empty = len(doc) == 0
	case "audits/quick":
		if root, ok := doc["name"].(string); ok && reserved[root] {
			delete(doc, "name")
			delete(doc, "version")
		}
		pruneNpmQuickNode(doc, reserved)
	}
	out, err = json.Marshal(doc)
	return out, empty, err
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
func proxyNpmSecurityLive(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *npm.Adapter, subpath string, body []byte) {
	ctx := c.Request.Context()

	art := npmMirrorArtifact(reg, "")
	call := cache.UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Throttled: true}
	result, err := cache.CallUpstream(ctx, deps.Gateway, call, func(ctx context.Context, cred *registry.Credential) (registry.MetadataResult, error) {
		return adapter.FetchSecurityJSON(ctx, cred, subpath, body)
	})
	if err != nil {
		slog.WarnContext(ctx, "npm security fetch failed", "subpath", subpath, "err", err)
		handleFetchError(c, deps, art, err)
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

// rewriteNpmTarballURLs points every dist.tarball in a packument (each
// version's) or a per-version document (its own) at kurra's registry URL
// (registryURL, ending in /npm/<slug>) instead of the upstream's.
// upstreamBase is the registry's upstream URL; name is the package the
// document describes.
func rewriteNpmTarballURLs(body []byte, registryURL, upstreamBase, name string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	base := registryURL + "/"
	rewrite := func(node map[string]any) {
		dist, ok := node["dist"].(map[string]any)
		if !ok {
			return
		}
		if tarball, ok := dist["tarball"].(string); ok {
			if rel, found := npmTarballRelPath(tarball, upstreamBase, name); found {
				dist["tarball"] = base + rel
			}
		}
	}

	rewrite(doc)
	if versions, ok := doc["versions"].(map[string]any); ok {
		for _, v := range versions {
			if version, ok := v.(map[string]any); ok {
				rewrite(version)
			}
		}
	}

	return json.Marshal(doc)
}

// npmTarballRelPath returns the "<name>/-/<file>" part of an upstream
// tarball URL, or false when the URL is not one of this upstream's. It
// accepts the upstream's own prefix (whatever the scheme: upstreams behind
// a proxy often advertise http), and a different host as long as the path is
// the package's own tarball path, which is the common case of an upstream
// that serves tarballs from a CDN. Kurra always fetches the tarball from the
// registry's own upstream, so a foreign host here is never contacted.
func npmTarballRelPath(tarball, upstreamBase, name string) (string, bool) {
	trimScheme := func(s string) string {
		if _, rest, ok := strings.Cut(s, "://"); ok {
			return rest
		}
		return s
	}
	if rel, found := strings.CutPrefix(trimScheme(tarball), trimScheme(upstreamBase)+"/"); found {
		return rel, true
	}
	u, err := url.Parse(tarball)
	if err != nil || u.Host == "" {
		return "", false
	}
	path := strings.TrimPrefix(u.Path, "/")
	if strings.HasPrefix(path, name+"/-/") {
		return path, true
	}
	return "", false
}
