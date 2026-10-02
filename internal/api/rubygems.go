package api

import (
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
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

// rubygemsMirrorDocument live-proxies one of the compact index's global,
// gem-agnostic documents (`versions`, `names`) through
// cache.Gateway.FetchMetadataLive — credentialed, rate-limited, and coalesced
// like every other ecosystem's metadata path — with an empty-Name
// registry.Artifact, the same convention nugetIndexHandler's doc names for
// NuGet's own service index. checkReputationGate is deliberately not called:
// there's no single package name to check a verdict against. Contains no URLs
// to rewrite — see internal/registry/rubygems's package doc.
func rubygemsMirrorDocument(c *gin.Context, deps Deps, path string) {
	principal := PrincipalFrom(c)
	art := registry.Artifact{Ecosystem: "rubygems", Path: path}

	adapter, ok := deps.Registry.Adapter("rubygems")
	if !ok {
		c.String(http.StatusNotFound, "unknown ecosystem")
		return
	}

	statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "rubygems index fetch failed", "path", path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	if contentType == "" {
		contentType = "text/plain; charset=utf-8"
	}
	c.Data(statusCode, contentType, body)
}

// rubygemsVersionsHandler serves the compact index's `versions` document of
// the resolved registry: a hosted registry builds it from the gems pushed to
// it; a mirror live-proxies rubygems.org's.
//
// @Summary		RubyGems compact index: versions
// @Description	The compact index's `versions` document — one flat file listing every
// @Description	gem's known versions and a checksum of each gem's info document. A hosted
// @Description	registry builds it from the gems pushed to it (an ETag of the body's md5,
// @Description	as Bundler checks); a mirror live-proxies rubygems.org's.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Success		200		{string}	string	"compact-index versions document"
// @Failure		404		{string}	string	"unknown registry"
// @Failure		502		{string}	string	"upstream unavailable"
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
		rubygemsMirrorDocument(c, deps, "versions")
	}
}

// rubygemsNamesHandler serves the compact index's `names` document of the
// resolved registry.
//
// @Summary		RubyGems compact index: names
// @Description	The compact index's `names` document: "---" and every gem name, one per line.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Success		200		{string}	string	"compact-index names document"
// @Failure		404		{string}	string	"unknown registry"
// @Failure		502		{string}	string	"upstream unavailable"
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
		rubygemsMirrorDocument(c, deps, "names")
	}
}

// rubygemsInfoHandler serves one gem's compact-index `info/<gem>` dependency
// document: a hosted registry answers from the gems pushed to it (a miss is a
// 404, never a fetch from upstream); a mirror live-proxies rubygems.org's —
// credentialed, rate-limited against the same per-upstream budget as a .gem
// download, coalesced, and reputation-checked, same as every other
// ecosystem's metadata path. Contains no URLs to rewrite — see
// internal/registry/rubygems's package doc.
//
// @Summary		RubyGems compact index: gem info
// @Description	The compact index's `info/{name}` dependency document for name. A hosted
// @Description	registry builds it from the versions pushed to it (yanked versions are
// @Description	left out) and answers 404 for a gem it does not have; a mirror live-proxies
// @Description	rubygems.org's.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			name	path	string	true	"Gem name"
// @Success		200		{string}	string	"compact-index info document"
// @Failure		404		{string}	string	"unknown registry or gem"
// @Failure		502		{string}	string	"upstream unavailable"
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

		principal := PrincipalFrom(c)
		art := registry.Artifact{Ecosystem: "rubygems", Name: name, Path: "info/" + name}
		if !checkReputationGate(c, deps, principal, art) {
			return
		}

		adapter, ok := deps.Registry.Adapter("rubygems")
		if !ok {
			c.String(http.StatusNotFound, "unknown ecosystem")
			return
		}

		statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
		if err != nil {
			slog.WarnContext(c.Request.Context(), "rubygems info fetch failed", "name", name, "err", err)
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}

		if contentType == "" {
			contentType = "text/plain; charset=utf-8"
		}
		c.Data(statusCode, contentType, body)
	}
}

var rubygemsNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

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

// rubygemsExpectedChecksum finds the compact-index checksum an uncached
// .gem must hash to, or "" when there is nothing to verify
// against. The gem name isn't derivable from filename (hyphens), so each
// prefix ending before a digit-led segment is tried against the live
// info document until a line matches. ok is false when an index fetch
// fails outright: unverifiable bytes are refused, not cached.
func rubygemsExpectedChecksum(c *gin.Context, deps Deps, filename string) (checksum string, ok bool) {
	ctx := c.Request.Context()
	principal := PrincipalFrom(c)
	base, isGem := strings.CutSuffix(filename, ".gem")
	if !isGem {
		return "", true
	}
	if cached, err := deps.Gateway.ExistsDirect(ctx, principal, registry.Artifact{Ecosystem: "rubygems", Path: filename}); err != nil || cached {
		return "", true // a hit is served as-is; a storage error surfaces in the fetch
	}
	adapter, found := deps.Registry.Adapter("rubygems")
	if !found {
		return "", true // the fetch reports the unknown ecosystem
	}
	for i := 1; i+1 < len(base); i++ {
		if base[i] != '-' || base[i+1] < '0' || base[i+1] > '9' {
			continue
		}
		name := base[:i]
		if !rubygemsNamePattern.MatchString(name) {
			continue
		}
		art := registry.Artifact{Ecosystem: "rubygems", Name: name, Path: "info/" + name}
		status, body, _, err := deps.Gateway.FetchMetadataLive(ctx, principal, art, adapter)
		if err != nil || (status != http.StatusOK && status != http.StatusNotFound) {
			slog.WarnContext(ctx, "rubygems info fetch for checksum failed", "name", name, "status", status, "err", err)
			return "", false
		}
		if status == http.StatusOK {
			if sum := rubygemsChecksumFor(body, name, filename); sum != "" {
				return sum, true
			}
		}
	}
	return "", true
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
// @Description	checksum in the info document.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			slug		path	string	true	"Registry slug"
// @Param			filename	path	string	true	"Gem file name"
// @Success		200			{file}		binary
// @Failure		404			{string}	string	"unknown registry, gem or yanked version"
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

		checksum, ok := rubygemsExpectedChecksum(c, deps, filename)
		if !ok {
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}
		serveArtifact(c, deps, registry.Artifact{Ecosystem: "rubygems", Path: filename, ExpectedSHA256: checksum})
	}
}
