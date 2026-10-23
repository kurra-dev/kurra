package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

// withRubyGemsAuth requires a token, accepted in the shapes the real clients
// send it (see rubygemsAuthToken). A 401 carries a Basic challenge, as
// RFC 7235 requires of one.
func withRubyGemsAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, rubygemsAuthToken, basicChallenge)
}

// rubygemsAuthToken extracts the token from the three shapes clients send it
// in. `gem push` and `gem yank` send the API key as the raw, unprefixed
// Authorization header (a key stored as "Bearer <token>" in ~/.gem/credentials
// is sent as it is, so that prefix is stripped). Bundler sends the credentials
// configured for a source as HTTP Basic: "user:token" puts the token in the
// password, and a lone token in a source URL (https://TOKEN@host/...) or in
// `bundle config` puts it in the user name with an empty password.
// https://bundler.io/man/bundle-config.1.html#CREDENTIALS-FOR-GEM-SOURCES
func rubygemsAuthToken(r *http.Request) (string, bool) {
	if user, password, ok := r.BasicAuth(); ok {
		if password != "" {
			return password, true
		}
		return user, user != ""
	}
	token := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.EqualFold(token, "Bearer") {
		return "", false
	}
	if len(token) > len("Bearer ") && strings.EqualFold(token[:len("Bearer ")], "Bearer ") {
		token = strings.TrimSpace(token[len("Bearer "):])
	}
	return token, token != ""
}

// registerRubyGemsRoutes mounts the RubyGems registry protocol under
// /rubygems/<slug>/: every request is authenticated, then resolved to one of
// the tenant's RubyGems registries (404 for an unknown or removed slug), then
// served by that registry's kind. Errors are plain text, which `gem` and
// bundler print. Nothing is registered without Deps.RegistryResolver.
func registerRubyGemsRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
	// Writes check rubygems:publish (yank: rubygems:delete) in the handler,
	// so a refused attempt is audited with the gem it named; the
	// hosted-registry license is checked per push there too.
	g := engine.Group("/rubygems/:slug",
		withRubyGemsAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, ecosystem.RubyGems, "slug", asText, WithHandlerWritePermissions()),
		TenantRateLimit(deps))
	// HEAD is answered on every read route: `gem install` probes /versions
	// with it to choose between the compact index and the legacy indexes.
	reads := map[string]gin.HandlerFunc{
		"/versions":       rubygemsVersionsHandler(deps),
		"/names":          rubygemsNamesHandler(deps),
		"/info/:name":     rubygemsInfoHandler(deps),
		"/gems/:filename": rubygemsGemFileHandler(deps),
		// The legacy Marshal indexes and the dependencies API belong to clients
		// older than the compact index and to `gem install --source`.
		"/specs.4.8.gz":             rubygemsLegacyHandler(deps),
		"/latest_specs.4.8.gz":      rubygemsLegacyHandler(deps),
		"/prerelease_specs.4.8.gz":  rubygemsLegacyHandler(deps),
		"/quick/*path":              rubygemsLegacyHandler(deps),
		"/api/v1/dependencies":      rubygemsLegacyHandler(deps),
		"/api/v1/dependencies.json": rubygemsLegacyHandler(deps),
	}
	for path, h := range reads {
		g.GET(path, h)
		g.HEAD(path, h)
	}
	publish := rbac.PermissionRubyGemsPublish
	g.POST("/api/v1/gems", rubygemsWriteHandler(deps, publish, func(h RubyGemsHosted, c *gin.Context) { h.HandlePush(c) }))
	g.DELETE("/api/v1/gems/yank", rubygemsWriteHandler(deps, rbac.PermissionRubyGemsDelete, func(h RubyGemsHosted, c *gin.Context) { h.HandleYank(c) }))
	// `gem owner` and `gem signin` are answered with a clear refusal rather
	// than a bare 404.
	owners := func(h RubyGemsHosted, c *gin.Context) { h.HandleOwnersMutate(c, c.Param("name")) }
	g.GET("/api/v1/gems/:name/owners.yaml", rubygemsOwnersListHandler(deps))
	g.GET("/api/v1/gems/:name/owners.json", rubygemsOwnersListHandler(deps))
	g.POST("/api/v1/gems/:name/owners", rubygemsWriteHandler(deps, publish, owners))
	g.DELETE("/api/v1/gems/:name/owners", rubygemsWriteHandler(deps, publish, owners))
	apiKey := rubygemsWriteHandler(deps, publish, func(h RubyGemsHosted, c *gin.Context) { h.HandleAPIKey(c) })
	g.GET("/api/v1/api_key", apiKey)
	g.POST("/api/v1/api_key", apiKey)
}

// rubygemsHostedFor reports whether the resolved registry is a hosted one this
// build can serve. For a hosted registry without a handler it has answered 404.
func rubygemsHostedFor(c *gin.Context, deps Deps) (hosted, ok bool) {
	if RegistryFrom(c).Kind != registries.KindHosted {
		return false, true
	}
	if deps.RubyGemsHosted == nil {
		c.String(http.StatusNotFound, "not found")
		return true, false
	}
	return true, true
}

// rubygemsWriteHandler dispatches a write (push, yank, owner changes, key
// requests) to the hosted registry's handler, which checks the permission and
// audits the attempt. A mirror takes no writes: 405, or 403 first when the
// token lacks perm anyway.
func rubygemsWriteHandler(deps Deps, perm rbac.Permission, pick func(RubyGemsHosted, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if RegistryFrom(c).Kind != registries.KindHosted || deps.RubyGemsHosted == nil {
			if !HasPermission(PrincipalFrom(c), perm) {
				c.String(http.StatusForbidden, "this token lacks the "+string(perm)+" permission")
				return
			}
			c.String(http.StatusMethodNotAllowed, "this registry is a mirror and cannot be published to")
			return
		}
		pick(deps.RubyGemsHosted, c)
	}
}

// rubygemsOwnersListHandler answers `gem owner --list`: a hosted registry
// reports that owners are not modelled; a mirror has no such route.
//
// @Summary		gem owner --list
// @Description	Not supported: who may publish is managed with kurra's roles, not per gem.
// @Description	A gem the registry does not have is a 404, any other is a 501.
// @Description	https://guides.rubygems.org/rubygems-org-api/
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			name	path	string	true	"Gem name"
// @Failure		404		{string}	string	"unknown registry or gem"
// @Failure		501		{string}	string	"owners are managed in kurra roles"
// @Router			/rubygems/{slug}/api/v1/gems/{name}/owners.yaml [get]
func rubygemsOwnersListHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if RegistryFrom(c).Kind != registries.KindHosted || deps.RubyGemsHosted == nil {
			c.String(http.StatusNotFound, "not found")
			return
		}
		deps.RubyGemsHosted.HandleOwnersList(c, c.Param("name"))
	}
}

// rubygemsLegacyHandler answers the Marshal-era routes. A hosted registry
// serves Bundler only, and says so; a mirror has never served them.
//
// @Summary		RubyGems legacy indexes (not served)
// @Description	specs.4.8.gz, latest_specs.4.8.gz, prerelease_specs.4.8.gz, quick/Marshal.4.8/*
// @Description	and api/v1/dependencies are Ruby Marshal-era formats that kurra does not
// @Description	implement. A hosted registry answers 404 with a plain-text explanation that
// @Description	the registry serves Bundler (the compact index) only, or that it has no gems
// @Description	yet when it is empty. HEAD is answered like GET.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Failure		404		{string}	string	"not served"
// @Router			/rubygems/{slug}/specs.4.8.gz [get]
func rubygemsLegacyHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if RegistryFrom(c).Kind == registries.KindHosted && deps.RubyGemsHosted != nil {
			deps.RubyGemsHosted.ServeLegacy(c, RegistryFrom(c))
			return
		}
		c.String(http.StatusNotFound, "not found")
	}
}

// rubygemsVersionsHandler serves the compact index's `versions` document of
// the resolved registry: a hosted registry builds it from the gems pushed to
// it; a mirror live-proxies its upstream's, without the gems a hosted registry
// of the tenant reserves or has hosted.
//
// @Summary		RubyGems compact index: versions
// @Description	The compact index's `versions` document — one flat file listing every
// @Description	gem's known versions and a checksum of each gem's info document. A hosted
// @Description	registry builds it from the gems pushed to it; a mirror live-proxies its
// @Description	upstream's, served stale when the upstream is down, with the gems that a hosted
// @Description	registry reserves or has hosted removed. A hosted registry lists a removed
// @Description	(yanked) version with a "-" prefix. Every document carries an ETag that is the
// @Description	quoted md5 of the whole body, a Repr-Digest (sha-256) of the whole body and
// @Description	Accept-Ranges; If-None-Match (304), Range (206, 416 past the end) and HEAD are
// @Description	answered, as Bundler uses them.
// @Description	https://guides.rubygems.org/rubygems-org-compact-index-api/
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Success		200		{string}	string	"compact-index versions document"
// @Success		206		{string}	string	"the requested range of the document"
// @Success		304		{string}	string	"the client already has this document"
// @Failure		404		{string}	string	"unknown registry"
// @Failure		502		{string}	string	"upstream unavailable, or its credential could not be resolved"
// @Router			/rubygems/{slug}/versions [get]
func rubygemsVersionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		hosted, ok := rubygemsHostedFor(c, deps)
		if !ok {
			return
		}
		if hosted {
			deps.RubyGemsHosted.ServeVersions(c, RegistryFrom(c))
			return
		}
		rubygemsMirrorIndex(c, deps, "versions", "")
	}
}

// rubygemsNamesHandler serves the compact index's `names` document of the
// resolved registry.
//
// @Summary		RubyGems compact index: names
// @Description	The compact index's `names` document: "---" and every gem name, one per line.
// @Description	A mirror's has the gems that a hosted registry of the tenant reserves or has
// @Description	hosted removed.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Success		200		{string}	string	"compact-index names document"
// @Success		304		{string}	string	"the client already has this document"
// @Failure		404		{string}	string	"unknown registry"
// @Failure		502		{string}	string	"upstream unavailable, or its credential could not be resolved"
// @Router			/rubygems/{slug}/names [get]
func rubygemsNamesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		hosted, ok := rubygemsHostedFor(c, deps)
		if !ok {
			return
		}
		if hosted {
			deps.RubyGemsHosted.ServeNames(c, RegistryFrom(c))
			return
		}
		rubygemsMirrorIndex(c, deps, "names", "")
	}
}

// rubygemsInfoHandler serves one gem's compact-index `info/<gem>` dependency
// document: a hosted registry answers from the gems pushed to it (a miss is a
// 404, never a fetch from upstream); a mirror live-proxies its upstream's —
// credentialed, rate-limited against the upstream's own budget, coalesced,
// reputation-checked and served stale when the upstream is down. Contains no
// URLs to rewrite — see internal/registry/rubygems's package doc.
//
// @Summary		RubyGems compact index: gem info
// @Description	The compact index's `info/{name}` dependency document for name. A hosted
// @Description	registry builds it from the versions pushed to it (yanked versions are
// @Description	left out) and answers 404 for a gem it does not have; a mirror live-proxies
// @Description	its upstream's. A gem that a hosted registry of the tenant reserves or has
// @Description	hosted is a 403 on a mirror, also when a copy is cached.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			name	path	string	true	"Gem name"
// @Success		200		{string}	string	"compact-index info document"
// @Success		304		{string}	string	"the client already has this document"
// @Failure		403		{string}	string	"gem name reserved by a hosted registry"
// @Failure		404		{string}	string	"unknown registry or gem"
// @Failure		502		{string}	string	"upstream unavailable, or its credential could not be resolved"
// @Router			/rubygems/{slug}/info/{name} [get]
func rubygemsInfoHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		name := c.Param("name")

		hosted, ok := rubygemsHostedFor(c, deps)
		if !ok {
			return
		}
		if hosted {
			deps.RubyGemsHosted.ServeInfo(c, RegistryFrom(c), name)
			return
		}

		rubygemsMirrorIndex(c, deps, "info", name)
	}
}

// rubygemsInfoLine finds the line in info whose NAME-VERSION[-PLATFORM].gem
// equals filename. listed is whether there is one; checksum is its compact-index
// `checksum:` (sha256 hex), "" when the line states none. The line is matched on
// its own VERSION[-PLATFORM] token, never by splitting filename (CVE-2022-29176
// class).
func rubygemsInfoLine(info []byte, name, filename string) (checksum string, listed bool) {
	for _, line := range strings.Split(string(info), "\n") {
		token, rest, _ := strings.Cut(line, " ")
		if token == "" || token == "---" || name+"-"+token+".gem" != filename {
			continue
		}
		_, reqs, _ := strings.Cut(rest, "|")
		for _, kv := range strings.Split(reqs, ",") {
			if v, ok := strings.CutPrefix(kv, "checksum:"); ok {
				return v, true
			}
		}
		return "", true
	}
	return "", false
}

// rubygemsChecksumFor is rubygemsInfoLine's checksum: "" when the file has no
// line or its line states none.
func rubygemsChecksumFor(info []byte, name, filename string) string {
	sum, _ := rubygemsInfoLine(info, name, filename)
	return sum
}

// rubygemsGemFileHandler serves a .gem file of the resolved registry. A hosted
// registry answers from the gems pushed to it (a miss, or a yanked version, is
// a 404, never a fetch from upstream); a mirror serves it through the cache.
// filename is the whole "{name}-{version}[-{platform}].gem" — deliberately not
// split into a parsed Name/Version the way apt's/rpm's pool filenames
// are: a platform suffix can itself contain a hyphen (e.g.
// "x86_64-linux", "universal-darwin-20"), so unlike apt's/rpm's own
// filename conventions (where packaging policy makes the separator
// unambiguous — see aptParsePoolFilename's/rpmParsePackageFilename's
// docs), there's no safe way to split a RubyGems filename without
// risking a wrong answer. registry.Artifact.CacheKey() doesn't need
// one — Path alone already uniquely identifies the file.
//
// @Summary		Fetch a RubyGems .gem file
// @Description	A hosted registry serves the .gem pushed to it, with a strong ETag (its
// @Description	sha256, the checksum of the info document), Last-Modified, Accept-Ranges,
// @Description	conditional GET, HEAD and Range; a mirror does a
// @Description	cache-through fetch of an immutable .gem file, verified against the
// @Description	checksum in the info document and stored under the registry's own prefix. A
// @Description	cached gem that the upstream has since yanked is a 404. A gem name that a hosted
// @Description	registry of the tenant reserves or has hosted is a 403, also when a copy is
// @Description	cached.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug		path	string	true	"Registry slug"
// @Param			filename	path	string	true	"Gem file name"
// @Success		200			{file}		binary
// @Failure		403			{string}	string	"gem name reserved by a hosted registry"
// @Failure		404			{string}	string	"unknown registry, gem or yanked version"
// @Failure		502			{string}	string	"upstream unavailable, or its credential could not be resolved"
// @Success		206			{file}		binary	"the requested range"
// @Success		304			{string}	string	"the client already has this file"
// @Failure		405			{string}	string	"HEAD on a mirror"
// @Router			/rubygems/{slug}/gems/{filename} [get]
func rubygemsGemFileHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		filename := c.Param("filename")

		hosted, ok := rubygemsHostedFor(c, deps)
		if !ok {
			return
		}
		if hosted {
			deps.RubyGemsHosted.ServeGemFile(c, RegistryFrom(c), filename)
			return
		}

		// A mirror fills its cache on a GET; a HEAD must not.
		if c.Request.Method == http.MethodHead {
			c.Header("Allow", http.MethodGet)
			c.String(http.StatusMethodNotAllowed, "HEAD is not supported on a mirror's gem files")
			return
		}
		serveRubyGemsMirrorGem(c, deps, filename)
	}
}
