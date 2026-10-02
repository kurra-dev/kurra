package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
)

// withRubyGemsAuth requires a token, accepted two ways because the two
// real clients disagree: `gem push`/`gem yank` send the API key as the
// raw, unprefixed Authorization header (the same shape Cargo uses — see
// cargoAuthToken's doc), while bundler sends credentials configured for a
// source (`bundle config set <source> user:token`) as HTTP Basic, with the
// token as the password. Verified against real bundler 2.x (Basic) —
// see tests/rubygems/README.md.
func withRubyGemsAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, rubygemsAuthToken)
}

// rubygemsAuthToken extracts the token from HTTP Basic's password if the
// Authorization header is a Basic one, else the header verbatim (no
// scheme prefix to strip) — see withRubyGemsAuth's doc.
func rubygemsAuthToken(r *http.Request) (string, bool) {
	if _, password, ok := r.BasicAuth(); ok {
		return password, true
	}
	token := r.Header.Get("Authorization")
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
	g := engine.Group("/rubygems/:slug",
		withRubyGemsAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, registries.RubyGems, "slug", asText),
		TenantRateLimit(deps))
	g.GET("/versions", rubygemsVersionsHandler(deps))
	g.GET("/names", rubygemsNamesHandler(deps))
	g.GET("/info/:name", rubygemsInfoHandler(deps))
	g.GET("/gems/:filename", rubygemsGemFileHandler(deps))
	// The legacy Marshal indexes and the dependencies API belong to clients
	// older than the compact index and to `gem install --source`.
	g.GET("/specs.4.8.gz", rubygemsLegacyHandler)
	g.GET("/latest_specs.4.8.gz", rubygemsLegacyHandler)
	g.GET("/prerelease_specs.4.8.gz", rubygemsLegacyHandler)
	g.GET("/quick/*path", rubygemsLegacyHandler)
	g.GET("/api/v1/dependencies", rubygemsLegacyHandler)
	g.GET("/api/v1/dependencies.json", rubygemsLegacyHandler)
	// Writes need rubygems:publish, which ResolveRegistry checks; the
	// hosted-registry license is checked per push in the handler.
	g.POST("/api/v1/gems", rubygemsWriteHandler(deps, func(h RubyGemsHosted) gin.HandlerFunc { return h.HandlePush }))
	g.DELETE("/api/v1/gems/yank", rubygemsWriteHandler(deps, func(h RubyGemsHosted) gin.HandlerFunc { return h.HandleYank }))
	g.PUT("/api/v1/gems/unyank", rubygemsWriteHandler(deps, func(h RubyGemsHosted) gin.HandlerFunc { return h.HandleUnyank }))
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

// rubygemsWriteHandler dispatches a write (push, yank, unyank) to the hosted
// registry's handler. A mirror takes no writes: 405.
func rubygemsWriteHandler(deps Deps, pick func(RubyGemsHosted) gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if RegistryFrom(c).Kind != registries.KindHosted || deps.RubyGemsHosted == nil {
			c.String(http.StatusMethodNotAllowed, "this registry is a mirror and cannot be published to")
			return
		}
		pick(deps.RubyGemsHosted)(c)
	}
}

// rubygemsLegacyHandler answers the Marshal-era routes. A hosted registry
// serves Bundler only, and says so; a mirror has never served them.
//
// @Summary		RubyGems legacy indexes (not served)
// @Description	specs.4.8.gz, latest_specs.4.8.gz, prerelease_specs.4.8.gz, quick/Marshal.4.8/*
// @Description	and api/v1/dependencies are Ruby Marshal-era formats that kurra does not
// @Description	implement. A hosted registry answers 404 with a plain-text explanation that
// @Description	the registry serves Bundler (the compact index) only.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Failure		404		{string}	string	"not served"
// @Router			/rubygems/{slug}/specs.4.8.gz [get]
func rubygemsLegacyHandler(c *gin.Context) {
	if RegistryFrom(c).Kind == registries.KindHosted {
		c.String(http.StatusNotFound, "this registry serves Bundler only: use `bundle install` with the registry as a source; `gem install --source` needs the legacy index, which kurra does not serve")
		return
	}
	c.String(http.StatusNotFound, "not found")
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
// @Description	registry reserves or has hosted removed. The ETag is the quoted md5 of the body
// @Description	served, as Bundler checks, and If-None-Match is honoured.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Success		200		{string}	string	"compact-index versions document"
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

// rubygemsChecksumFor returns the compact-index `checksum:` (sha256 hex) of
// the line in info whose NAME-VERSION[-PLATFORM].gem equals filename, or ""
// when there is none. The line is matched on its own VERSION[-PLATFORM]
// token, never by splitting filename (CVE-2022-29176 class).
func rubygemsChecksumFor(info []byte, name, filename string) string {
	for _, line := range strings.Split(string(info), "\n") {
		token, rest, _ := strings.Cut(line, " ")
		if token == "" || token == "---" || name+"-"+token+".gem" != filename {
			continue
		}
		_, reqs, _ := strings.Cut(rest, "|")
		for _, kv := range strings.Split(reqs, ",") {
			if v, ok := strings.CutPrefix(kv, "checksum:"); ok {
				return v
			}
		}
	}
	return ""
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
// @Description	A hosted registry serves the .gem pushed to it; a mirror does a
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

		serveRubyGemsMirrorGem(c, deps, filename)
	}
}
