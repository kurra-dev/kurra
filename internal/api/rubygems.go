package api

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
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

// rubygemsVersionsHandler live-proxies the compact index's `versions`
// document through cache.Gateway.FetchMetadataLive — credentialed,
// rate-limited, and coalesced like every other ecosystem's metadata
// path (see the gateway standardisation plan). This is one
// fixed, gem-agnostic document (every gem's versions in one file),
// unlike every other live-proxied route in this file — an empty-Name
// registry.Artifact, the same convention nugetIndexHandler's doc names
// for NuGet's own service index. checkReputationGate is deliberately
// not called here, same reason: there's no single package name to check
// a verdict against. Contains no URLs to rewrite — see
// internal/registry/rubygems's package doc.
//
// @Summary		RubyGems compact index: versions
// @Description	Live-proxies rubygems.org's compact-index `versions` document — one
// @Description	global, gem-agnostic flat file listing every gem's known versions and a
// @Description	checksum of them.
// @Tags			rubygems
// @Security		BearerAuth
// @Success		200	{string}	string	"compact-index versions document"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/rubygems/versions [get]
func rubygemsVersionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		art := registry.Artifact{Ecosystem: "rubygems", Path: "versions"}

		adapter, ok := deps.Registry.Adapter("rubygems")
		if !ok {
			c.String(http.StatusNotFound, "unknown ecosystem")
			return
		}

		statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
		if err != nil {
			slog.WarnContext(c.Request.Context(), "rubygems versions fetch failed", "err", err)
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}

		if statusCode == http.StatusOK && deps.RubyGemsPublish != nil {
			merged, err := deps.RubyGemsPublish.AppendPublishedVersionLines(c.Request.Context(), principal, body)
			if err != nil {
				slog.WarnContext(c.Request.Context(), "rubygems merge published versions failed", "err", err)
			} else {
				body = merged
			}
		}

		if contentType == "" {
			contentType = "text/plain; charset=utf-8"
		}
		c.Data(statusCode, contentType, body)
	}
}

// rubygemsInfoHandler live-proxies one gem's compact-index `info/<gem>`
// dependency document — credentialed, rate-limited against the same
// per-upstream budget as a .gem download, coalesced, and
// reputation-checked, same as every other ecosystem's metadata path.
// Contains no URLs to rewrite — see internal/registry/rubygems's
// package doc.
//
// @Summary		RubyGems compact index: gem info
// @Description	Live-proxies rubygems.org's compact-index `info/{name}` dependency
// @Description	document for name.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			name	path	string	true	"Gem name"
// @Success		200	{string}	string	"compact-index info document"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/rubygems/info/{name} [get]
func rubygemsInfoHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		name := c.Param("name")

		principal := PrincipalFrom(c)

		// Try a tenant's own pushed gem first (an enterprise-only
		// capability — see RubyGemsPublishExtension), falling through to
		// the rubygems.org mirror if nothing's been pushed by this name.
		if deps.RubyGemsPublish != nil && deps.RubyGemsPublish.ServeInfo(c, principal, name) {
			return
		}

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

// rubygemsGemFileHandler serves a .gem file through the cache. filename
// is the whole "{name}-{version}[-{platform}].gem" — deliberately not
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
// @Description	Cache-through fetch of an immutable .gem file.
// @Tags			rubygems
// @Security		BearerAuth
// @Param			filename	path	string	true	"Gem file name"
// @Success		200	{file}		binary
// @Router			/rubygems/gems/{filename} [get]
func rubygemsGemFileHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		filename := c.Param("filename")

		// Try a tenant's own pushed gem first — see rubygemsInfoHandler.
		if deps.RubyGemsPublish != nil && deps.RubyGemsPublish.ServeGemFile(c, PrincipalFrom(c), filename) {
			return
		}

		serveArtifact(c, deps, registry.Artifact{Ecosystem: "rubygems", Path: filename})
	}
}
