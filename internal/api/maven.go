package api

import (
	"log/slog"
	"net/http"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// withMavenAuth requires a token as the HTTP Basic password — the
// ~/.m2/settings.xml <server><username>/<password> convention that
// Maven's wagon-http transport sends for a private repository. Unlike
// nuget.go's bearer choice (see tests/nuget/README.md's caveat), this one
// is a well-established convention; still unverified against a real `mvn`
// in this environment (see tests/maven/README.md). Maven and Gradle send
// GET credentials only after a challenge, so 401s carry one (UP-MVN-02).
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

// mavenHandler serves the Maven 2 repository layout: maven-metadata.xml
// (and its checksums) live-proxied, everything else — a specific version's
// jar/pom/checksum, immutable once published — cache-through.
//
// @Summary		Maven 2 repository protocol
// @Description	path captures the whole remaining Maven 2 layout path
// @Description	(groupPath/artifactId/version/filename). maven-metadata.xml (and its
// @Description	checksums) are live-proxied, mutable; everything else (a specific
// @Description	version's jar/pom/checksum) is cache-through, immutable once published.
// @Tags			maven
// @Security		BasicAuth
// @Param			path	path	string	true	"Maven 2 repository layout path"
// @Success		200	{object}	object	"maven-metadata.xml, or the requested jar/pom/checksum bytes"
// @Failure		400	{string}	string	"invalid maven path"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/maven/{path} [get]
func mavenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := strings.Trim(c.Param("path"), "/")
		if !mavenValidPath(path) {
			c.String(http.StatusBadRequest, "invalid maven path")
			return
		}
		principal := PrincipalFrom(c)

		if mavenIsMetadataPath(path) {
			// A tenant's own deployed package's maven-metadata.xml is
			// server-built from Store rows (see MavenPublishExtension's
			// doc) — checked first, same split npm.go makes for its own
			// packument, before falling through to the live-proxied
			// mirror document.
			if deps.MavenPublish != nil && deps.MavenPublish.ServeMetadata(c, principal, path) {
				return
			}
			mavenProxyMetadata(c, deps, path)
			return
		}

		name, version, ok := mavenParsePath(path)
		if !ok {
			c.String(http.StatusBadRequest, "invalid maven artifact path")
			return
		}

		// Try a tenant's own deployed package first (an enterprise-only
		// capability — see MavenPublishExtension), falling through to
		// the repo1.maven.org mirror only if no file exists by this
		// exact path.
		if deps.MavenPublish != nil && deps.MavenPublish.ServeArtifact(c, principal, path) {
			return
		}

		// Maven and Gradle probe optional files and repositories (UP-MVN-01).
		serveArtifactRelaying(c, deps, registry.Artifact{
			Ecosystem: "maven",
			Name:      name,
			Version:   version,
			Path:      path,
		}, http.StatusNotFound)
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
