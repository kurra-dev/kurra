package api

import (
	"log/slog"
	"net/http"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// withMavenAuth requires a token as the HTTP Basic password — the
// ~/.m2/settings.xml <server><username>/<password> convention that
// Maven's wagon-http transport sends for a private repository. Unlike
// nuget.go's bearer choice (see tests/nuget/README.md's caveat), this one
// is a well-established convention; still unverified against a real `mvn`
// in this environment (see tests/maven/README.md). Maven and Gradle send
// GET credentials only after a challenge, so 401s carry one.
func withMavenAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, basicPasswordToken, basicChallenge)
}

// mavenIsMetadataPath reports whether path's filename is maven-metadata.xml
// or one of its checksum siblings (.sha1/.md5/.sha256/...). Metadata lists
// available versions and is updated as new versions publish, so it's
// live-proxied rather than cached — same reasoning as npm's package doc.
func mavenIsMetadataPath(path string) bool {
	filename := path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		filename = path[i+1:]
	}
	return filename == "maven-metadata.xml" || strings.HasPrefix(filename, "maven-metadata.xml.")
}

// mavenUnsafeChars are Maven's illegal version characters
// (DefaultModelValidator.ILLEGAL_VERSION_CHARS, `\/:"<>|?*`, minus the "/"
// separator) plus the URL delimiters "#" and "%". groupId and artifactId
// ([A-Za-z0-9_\-.]+, DefaultModelValidator.ID_REGEX) never contain them.
const mavenUnsafeChars = `\:"<>|?*#%`

// mavenValidPath reports whether path is safe to use as an upstream URL
// path and a storage key: no empty, "." or ".." segments, and no
// whitespace, control or unsafe characters.
func mavenValidPath(path string) bool {
	if path == "" {
		return false
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		for _, r := range seg {
			if unicode.IsControl(r) || unicode.IsSpace(r) || strings.ContainsRune(mavenUnsafeChars, r) {
				return false
			}
		}
	}
	return true
}

// mavenParsePath splits a Maven 2 layout path (groupPath/artifactId/version/
// filename) into an Artifact's Name (groupId:artifactId) and Version. Only
// called for non-metadata paths, which always have a version directory.
func mavenParsePath(path string) (name, version string, ok bool) {
	segs := strings.Split(path, "/")
	if len(segs) < 4 {
		return "", "", false
	}
	version = segs[len(segs)-2]
	artifactID := segs[len(segs)-3]
	groupID := strings.Join(segs[:len(segs)-3], ".")
	if groupID == "" || artifactID == "" || version == "" {
		return "", "", false
	}
	return groupID + ":" + artifactID, version, true
}

// registerMavenRoutes mounts the Maven 2 repository layout under
// /maven/<slug>/: every request is authenticated (HTTP Basic, the token as the
// password, with a challenge on 401 because Maven and Gradle send credentials
// only after one), then resolved to one of the tenant's Maven registries (404
// for an unknown or removed slug), then served by that registry's kind. Errors
// are plain text. Nothing is registered without Deps.RegistryResolver.
func registerMavenRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
	g := engine.Group("/maven/:slug",
		withMavenAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, registries.Maven, "slug", asText),
		TenantRateLimit(deps))
	// The registry root is a route too, so /maven/<slug> is answered by the
	// slug lookup and not redirected to a trailing-slash path.
	g.GET("", mavenHandler(deps))
	g.GET("/*path", mavenHandler(deps))
	g.HEAD("", mavenHeadHandler(deps))
	g.HEAD("/*path", mavenHeadHandler(deps))
	g.PUT("/*path", mavenPutHandler(deps))
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		g.Handle(method, "/*path", mavenUnsupportedHandler(deps))
	}
}

// mavenHandler serves GET of the Maven 2 repository layout for the resolved
// registry. A hosted registry answers from what was deployed to it (a miss is a
// 404, never a fetch from an upstream). A mirror live-proxies
// maven-metadata.xml (and its checksums) and serves everything else — a
// specific version's jar/pom/checksum, immutable once published —
// cache-through.
//
// @Summary		Maven 2 repository protocol
// @Description	path captures the whole remaining Maven 2 layout path
// @Description	(groupPath/artifactId/version/filename). On a hosted registry a file, its
// @Description	checksums (.sha1, .md5, .sha256, .sha512) and signature (.asc) are served as
// @Description	deployed, with x-checksum headers, and maven-metadata.xml is generated from the
// @Description	versions that are available: versions of the artifact in Maven's version order,
// @Description	the latest ready build of a snapshot, the plugin prefixes of a group. A version
// @Description	still being deployed is invisible (404). `.meta/prefixes.txt` is a 404. HEAD is
// @Description	answered with the same headers. On a mirror maven-metadata.xml (and its
// @Description	checksums) are live-proxied, mutable; everything else (a specific version's
// @Description	jar/pom/checksum) is cache-through, immutable once published.
// @Tags			maven
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"Maven 2 repository layout path"
// @Success		200	{object}	object	"maven-metadata.xml, or the requested jar/pom/checksum bytes"
// @Failure		400	{string}	string	"invalid maven path"
// @Failure		401	{string}	string	"missing or invalid token; carries a Basic challenge"
// @Failure		404	{string}	string	"unknown registry, or nothing at the path"
// @Failure		502	{string}	string	"upstream or storage unavailable"
// @Router			/maven/{slug}/{path} [get]
func mavenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := strings.Trim(c.Param("path"), "/")
		if !mavenValidPath(path) {
			c.String(http.StatusBadRequest, "invalid maven path")
			return
		}
		if reg := RegistryFrom(c); reg.Kind == registries.KindHosted {
			if deps.MavenHosted == nil {
				c.String(http.StatusNotFound, "not found")
				return
			}
			deps.MavenHosted.ServeFile(c, reg, path)
			return
		}

		if mavenIsMetadataPath(path) {
			mavenProxyMetadata(c, deps, path)
			return
		}

		name, version, ok := mavenParsePath(path)
		if !ok {
			c.String(http.StatusBadRequest, "invalid maven artifact path")
			return
		}

		// Maven and Gradle probe optional files and repositories.
		serveArtifactRelaying(c, deps, registry.Artifact{
			Ecosystem: "maven",
			Name:      name,
			Version:   version,
			Path:      path,
		}, http.StatusNotFound)
	}
}

// mavenHeadHandler serves HEAD, which only a hosted registry answers: it is
// the same as GET without the body. A mirror has no HEAD route.
//
// @Summary		Maven 2 repository protocol, headers only
// @Description	On a hosted registry the same headers as GET (Content-Length, Content-Type,
// @Description	ETag and the x-checksum headers) without the body. A mirror answers 404.
// @Tags			maven
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"Maven 2 repository layout path"
// @Success		200	{string}	string	"headers only"
// @Failure		400	{string}	string	"invalid maven path"
// @Failure		404	{string}	string	"unknown registry, or nothing at the path"
// @Router			/maven/{slug}/{path} [head]
func mavenHeadHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		if reg.Kind != registries.KindHosted || deps.MavenHosted == nil {
			c.String(http.StatusNotFound, "not found")
			return
		}
		path := strings.Trim(c.Param("path"), "/")
		if !mavenValidPath(path) {
			c.String(http.StatusBadRequest, "invalid maven path")
			return
		}
		deps.MavenHosted.ServeFile(c, reg, path)
	}
}

// mavenPutHandler dispatches a deploy to the hosted registry's handler. A
// mirror takes no writes. The maven:publish permission was already checked by
// ResolveRegistry.
func mavenPutHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if RegistryFrom(c).Kind != registries.KindHosted || deps.MavenHosted == nil {
			c.Header("Allow", "GET")
			c.String(http.StatusMethodNotAllowed, "this registry is a mirror and cannot be deployed to")
			return
		}
		deps.MavenHosted.HandlePut(c)
	}
}

// mavenUnsupportedHandler answers a method the Maven layout does not use with
// a 405 that names the ones the registry has.
func mavenUnsupportedHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if RegistryFrom(c).Kind == registries.KindHosted && deps.MavenHosted != nil {
			c.Header("Allow", "GET, HEAD, PUT")
		} else {
			c.Header("Allow", "GET")
		}
		c.String(http.StatusMethodNotAllowed, "method not allowed")
	}
}

// mavenProxyMetadata live-proxies maven-metadata.xml (and its checksums)
// through cache.Gateway.FetchMetadataLive — credentialed, rate-limited
// against the same per-upstream budget as a jar/pom download, coalesced,
// and reputation-checked, same as every other ecosystem's metadata path
// (see the gateway standardisation plan) — with no caching,
// see mavenIsMetadataPath.
func mavenProxyMetadata(c *gin.Context, deps Deps, path string) {
	principal := PrincipalFrom(c)
	art := registry.Artifact{Ecosystem: "maven", Path: path}
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	adapter, ok := deps.Registry.Adapter("maven")
	if !ok {
		c.String(http.StatusNotFound, "unknown ecosystem")
		return
	}

	statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "maven metadata fetch failed", "path", path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	c.Data(statusCode, contentType, body)
}
