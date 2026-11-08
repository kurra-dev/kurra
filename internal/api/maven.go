package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	mavenreg "github.com/kurra-dev/kurra/internal/registry/maven"
)

// mavenToken extracts the token a Maven or Gradle client sends: the HTTP
// Basic password (the ~/.m2/settings.xml <server><username>/<password> pair
// and Gradle's credentials block), a Bearer header (Gradle's
// HttpHeaderCredentials, Maven's <httpHeaders> configuration), or, for tools
// that put a token in the user name, a Basic header with an empty password.
func mavenToken(r *http.Request) (string, bool) {
	if token, ok := bearerToken(r); ok {
		return token, true
	}
	user, password, ok := r.BasicAuth()
	if ok && password == "" {
		return user, true
	}
	return password, ok
}

// withMavenAuth requires a token per mavenToken. Maven and Gradle send GET
// credentials only after a challenge, so 401s carry a Basic one; a Bearer
// header is sent without one.
func withMavenAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, mavenToken, basicChallenge)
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

// mavenMetadataName is the groupId:artifactId a maven-metadata.xml path (or one
// of its checksum files) describes, "" for any other path. The file sits in the
// artifact's directory, or for a snapshot in its version directory below. A
// plugin group's metadata, which sits in the group's own directory, reads as
// the group's last segment being an artifact: its name is a guess, used only to
// judge the name's reputation.
func mavenMetadataName(path string) string {
	dir, file := cutLastSlash(path)
	if !strings.HasPrefix(file, "maven-metadata.xml") {
		return ""
	}
	segs := strings.Split(dir, "/")
	if n := len(segs); n >= 3 && strings.HasSuffix(segs[n-1], "-SNAPSHOT") {
		segs = segs[:n-1]
	}
	if len(segs) < 2 {
		return ""
	}
	return strings.Join(segs[:len(segs)-1], ".") + ":" + segs[len(segs)-1]
}

func cutLastSlash(s string) (before, after string) {
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[:i], s[i+1:]
	}
	return "", s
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
		ResolveRegistry(deps.RegistryResolver, ecosystem.Maven, "slug", asText, WithHandlerWritePermissions()),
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
// @Description	still being deployed is invisible (404). `.meta/prefixes.txt` is a 404. Every
// @Description	response carries a strong ETag (a file's sha256; the digest of a generated
// @Description	document, or of a checksum, with its own tag) and Last-Modified, so
// @Description	If-None-Match and If-Modified-Since answer 304; a file answers Range and
// @Description	If-Range with 206 (Accept-Ranges: bytes). HEAD is answered with the same
// @Description	headers. The token is the Basic password, a Bearer header, or the user name of a
// @Description	Basic header with an empty password; a 401 carries a Basic challenge. A mirror works from its own upstream URL and
// @Description	upstream credential: maven-metadata.xml (and its checksums) and `.meta/` files
// @Description	are live-proxied unmodified (denied prefixes stay listed in a passed-through
// @Description	prefixes.txt, and are refused when requested), served stale when the upstream is
// @Description	down, and answered with the upstream's own 429 or 503 and Retry-After when it
// @Description	is throttling and no copy exists; everything else (a specific version's
// @Description	jar/pom/checksum) is cache-through under the registry's own prefix, immutable
// @Description	once published. An upstream 404 or 410 is answered as it is; a 401 or 403 from
// @Description	the upstream is a 502. A group or artifact reserved by a hosted registry, or ever
// @Description	deployed to one, is a 403 on a mirror (also when a copy is cached), checked on
// @Description	every reading of the path: com/acme/billing is the group com.acme.billing and the
// @Description	artifact billing of com.acme.
// @Tags			maven
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"Maven 2 repository layout path"
// @Success		200	{object}	object	"maven-metadata.xml, or the requested jar/pom/checksum bytes"
// @Success		206	{object}	object	"the requested range of a hosted file"
// @Success		304	"not modified: the validators match"
// @Failure		400	{string}	string	"invalid maven path"
// @Failure		401	{string}	string	"missing or invalid token; carries a Basic challenge"
// @Failure		403	{string}	string	"group or artifact reserved by a hosted registry"
// @Failure		404	{string}	string	"unknown registry, or nothing at the path"
// @Failure		429	{string}	string	"the upstream is throttling kurra; carries Retry-After"
// @Failure		502	{string}	string	"upstream or storage unavailable, or the upstream credential could not be resolved"
// @Router			/maven/{slug}/{path} [get]
func mavenHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := strings.Trim(c.Param("path"), "/")
		if !mavenValidPath(path) {
			c.String(http.StatusBadRequest, "invalid maven path")
			return
		}
		reg := RegistryFrom(c)
		if reg.Kind == registries.KindHosted {
			if deps.MavenHosted == nil {
				c.String(http.StatusNotFound, "not found")
				return
			}
			deps.MavenHosted.ServeFile(c, reg, path)
			return
		}
		serveMavenMirror(c, deps, reg, path)
	}
}

// mavenIsMetaPath reports whether path is under .meta/, where Maven 4 looks for
// the repository's prefixes.txt. A mirror passes these files through.
func mavenIsMetaPath(path string) bool {
	return strings.HasPrefix(path, ".meta/")
}

// mavenDenyNames returns the names a mirror asks the deny list about for a
// layout path, read from its raw directory segments. A directory is ambiguous:
// com/acme/billing is the group com.acme.billing, the artifact billing of
// com.acme, and (one level further down) a version directory, so every reading
// is asked about and the path is refused if any of them is denied. The group
// reading is a bare groupId, matched against reservations; the others are
// groupId:artifactId, matched against reservations and the ever-hosted record.
// A name is therefore bound to the path it is fetched through, whatever file
// name follows.
func mavenDenyNames(path string) []string {
	segs := strings.Split(path, "/")
	dirs := segs[:len(segs)-1]
	n := len(dirs)
	if n == 0 {
		return nil
	}
	names := []string{strings.Join(dirs, ".")}
	if n >= 2 {
		names = append(names, strings.Join(dirs[:n-1], ".")+":"+dirs[n-1])
	}
	if n >= 3 {
		names = append(names, strings.Join(dirs[:n-2], ".")+":"+dirs[n-2])
	}
	return names
}

// checkMavenMirrorDenied refuses (the denial's status, plain text) a path whose
// group or artifact the tenant's hosted registries reserve or have ever hosted,
// and reports whether the request may continue. It runs before any cache or
// upstream access, so a copy cached earlier, or a stale metadata file, is not
// served either. A failed lookup refuses too (502): a name that might be hosted
// here is not worth serving. The reason does not say which registry or tenant
// reserved the name.
func checkMavenMirrorDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, path string) bool {
	if deps.MirrorDenier == nil {
		return true
	}
	for _, name := range mavenDenyNames(path) {
		den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, ecosystem.Maven, name, reg.Addressing)
		if err != nil {
			slog.WarnContext(c.Request.Context(), "maven mirror deny lookup failed", "name", name, "err", err)
			c.String(http.StatusBadGateway, "could not check whether this group or artifact is reserved")
			return false
		}
		if den.Denied {
			writeRefusal(c, registry.Artifact{Ecosystem: string(ecosystem.Maven)}, den.Status, reservedMessage("this group or artifact"))
			return false
		}
	}
	return true
}

// mavenMirrorArtifact is the artifact a mirror fetches path through: scoped to
// the registry for the cache key and carrying the registry's own upstream
// credential.
func mavenMirrorArtifact(reg registries.Registry, path string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:            "maven",
		Path:                 path,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
	}
}

// mavenMirrorAdapter builds the adapter for reg's own repository. The URL was
// validated when the registry was written and again at dial time by the
// upstream HTTP client.
func mavenMirrorAdapter(deps Deps, reg registries.Registry) (*mavenreg.Adapter, bool) {
	if strings.TrimSpace(reg.UpstreamURL) == "" {
		return nil, false
	}
	a := mavenreg.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient)
	a.MaxMetadataBytes = deps.MavenMaxMetadataBytes
	a.Keys = mirrorKeyProvider(deps, reg)
	return a, true
}

// serveMavenMirror serves a layout path from the mirror's own upstream: the
// deny list first, then maven-metadata.xml (and its checksums) and .meta files
// live-proxied, and everything else cache-through under the registry's prefix.
func serveMavenMirror(c *gin.Context, deps Deps, reg registries.Registry, path string) {
	principal := PrincipalFrom(c)
	meta := mavenIsMetaPath(path)
	if !meta && !checkMavenMirrorDenied(c, deps, principal, reg, path) {
		return
	}
	adapter, ok := mavenMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	if meta || mavenIsMetadataPath(path) {
		mavenProxyMetadata(c, deps, reg, adapter, path)
		return
	}

	name, version, ok := mavenParsePath(path)
	if !ok {
		c.String(http.StatusBadRequest, "invalid maven artifact path")
		return
	}
	art := mavenMirrorArtifact(reg, path)
	art.Name, art.Version = name, version
	// The object lives under the registry's own prefix, so removing the
	// registry removes it.
	art.StorageKey = registries.MirrorPrefix(reg) + registry.Artifact{Ecosystem: art.Ecosystem, Name: name, Version: version, Path: path}.CacheKey()

	// Maven and Gradle probe optional files and repositories, and treat a 404
	// or 410 as "not in this repository".
	serveArtifactWithAdapter(c, deps, art, adapter, mavenRouteClass(path), http.StatusNotFound, http.StatusGone)
}

// mavenRouteClass is the delivery class of a repository file: checksum
// sidecars, signatures and POMs always stream; other files (jars and the
// like) may redirect.
func mavenRouteClass(path string) registries.RouteClass {
	lower := strings.ToLower(path)
	for _, suffix := range []string{".sha1", ".md5", ".sha256", ".sha512", ".asc", ".pom"} {
		if strings.HasSuffix(lower, suffix) {
			return registries.RouteMetadata
		}
	}
	return registries.RouteArtifact
}

// mavenHeadHandler serves HEAD, which Maven and Gradle send to check that a
// file exists: GET's answer without the body.
//
// @Summary		Maven 2 repository protocol, headers only
// @Description	On a hosted registry the same headers as GET (Content-Length, Content-Type,
// @Description	ETag, Last-Modified, Accept-Ranges and the x-checksum headers) without the body,
// @Description	and 304 for matching validators. On a mirror the same status and refusals as GET,
// @Description	after the same checks. A cached file is answered from storage with the headers
// @Description	GET sends (Content-Length, Last-Modified, Accept-Ranges); a file not cached is
// @Description	answered from a HEAD to the upstream, with its Content-Length, and nothing is
// @Description	downloaded or cached. A 404 or 410 from the upstream is answered as it is. When
// @Description	the upstream does not answer HEAD, or a signature or attestation policy that
// @Description	judges the file's bytes is in force, the file is fetched and cached as GET would.
// @Description	maven-metadata.xml, its checksums and `.meta/` files are answered from the same
// @Description	live, in-memory copy GET serves.
// @Tags			maven
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"Maven 2 repository layout path"
// @Success		200	{string}	string	"headers only"
// @Success		304	"not modified: the validators match"
// @Failure		400	{string}	string	"invalid maven path"
// @Failure		401	{string}	string	"missing or invalid token; carries a Basic challenge"
// @Failure		403	{string}	string	"group or artifact reserved by a hosted registry"
// @Failure		404	{string}	string	"unknown registry, or nothing at the path"
// @Failure		429	{string}	string	"the upstream is throttling kurra; carries Retry-After"
// @Failure		502	{string}	string	"upstream or storage unavailable, or the upstream credential could not be resolved"
// @Router			/maven/{slug}/{path} [head]
func mavenHeadHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		if reg.Kind == registries.KindHosted && deps.MavenHosted == nil {
			c.String(http.StatusNotFound, "not found")
			return
		}
		path := strings.Trim(c.Param("path"), "/")
		if !mavenValidPath(path) {
			c.String(http.StatusBadRequest, "invalid maven path")
			return
		}
		if reg.Kind == registries.KindHosted {
			deps.MavenHosted.ServeFile(c, reg, path)
			return
		}
		serveMavenMirror(c, deps, reg, path)
	}
}

// mavenMirrorAllow is the Allow header of a mirror's 405.
const mavenMirrorAllow = "GET, HEAD"

// mavenPutHandler dispatches a deploy to the hosted registry's handler, which
// checks the maven:publish permission itself so a refused deploy is audited. A
// mirror takes no writes: nothing is audited for it, but the permission still
// decides between 403 and 405.
func mavenPutHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if RegistryFrom(c).Kind != registries.KindHosted || deps.MavenHosted == nil {
			if !HasPermission(PrincipalFrom(c), rbac.PermissionMavenPublish) {
				c.String(http.StatusForbidden, "this token lacks the "+string(rbac.PermissionMavenPublish)+" permission")
				return
			}
			c.Header("Allow", mavenMirrorAllow)
			c.String(http.StatusMethodNotAllowed, "this registry is a mirror and cannot be deployed to")
			return
		}
		deps.MavenHosted.HandlePut(c)
	}
}

// mavenUnsupportedHandler answers a method the Maven layout does not use with
// a 405 that names the ones the registry has. A hosted registry audits the
// attempt; on a mirror the permission still decides between 403 and 405.
func mavenUnsupportedHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		if reg.Kind == registries.KindHosted && deps.MavenHosted != nil {
			deps.MavenHosted.ServeUnsupported(c, reg)
			return
		}
		if !HasPermission(PrincipalFrom(c), rbac.PermissionMavenPublish) {
			c.String(http.StatusForbidden, "this token lacks the "+string(rbac.PermissionMavenPublish)+" permission")
			return
		}
		c.Header("Allow", mavenMirrorAllow)
		c.String(http.StatusMethodNotAllowed, "this registry is a mirror and takes no writes")
	}
}

// mavenProxyMetadata live-proxies maven-metadata.xml (and its checksums) and
// the .meta files of a mirror through cache.Gateway.FetchMetadataLiveThrottled:
// credentialed, rate-limited against the upstream's own budget, coalesced,
// reputation-checked, served stale when the upstream is down or throttling, and
// kept away from the upstream while it asks for time (429/503 with
// Retry-After). The files are passed through unmodified. An upstream 404 or 410
// is answered as it is, because Maven and Gradle read it as "not in this
// repository"; a 401 or 403 is a 502, so the client does not conclude its own
// token is bad.
func mavenProxyMetadata(c *gin.Context, deps Deps, reg registries.Registry, adapter *mavenreg.Adapter, path string) {
	principal := PrincipalFrom(c)
	art := mavenMirrorArtifact(reg, path)
	if !checkEcosystemEnabled(c, deps, principal, art) {
		return
	}
	// The reputation check judges the artifact's name. It is given on a copy:
	// the metadata cache is keyed by the artifact.
	named := art
	named.Name = mavenMetadataName(path)
	if !checkReputationGate(c, deps, principal, named) {
		return
	}

	res, err := deps.Gateway.FetchMetadataLiveThrottled(c.Request.Context(), principal, art, adapter)
	if err != nil {
		mavenMetadataFailed(c, art, err)
		return
	}
	switch res.StatusCode {
	case http.StatusOK:
		res = mavenHideBlocked(c, deps, reg, adapter, path, res)
		setStaleHeaders(c, res)
		writeMavenDocument(c, res)
	case http.StatusNotFound, http.StatusGone:
		writeMavenDocument(c, res)
	case http.StatusUnauthorized, http.StatusForbidden:
		slog.ErrorContext(c.Request.Context(), "maven upstream refused the metadata request", "path", path, "tenant_id", principal.TenantID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream refused the request")
	default:
		slog.WarnContext(c.Request.Context(), "maven upstream metadata unusable", "path", path, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
}

// mavenHideBlocked takes the versions the governance blocklist blocks out of an
// artifact's maven-metadata.xml, and answers its checksum files with the
// checksum of the XML as served, so a version range or LATEST/RELEASE never
// selects a blocked version. Any other document, and any listing with nothing
// blocked, is returned as it is.
func mavenHideBlocked(c *gin.Context, deps Deps, reg registries.Registry, adapter *mavenreg.Adapter, path string, res cache.MetadataResponse) cache.MetadataResponse {
	if !deps.Gateway.HasBlocklist() {
		return res
	}
	xmlPath, sum, ok := mavenArtifactMetadataPath(path)
	if !ok {
		return res
	}
	ctx, principal := c.Request.Context(), PrincipalFrom(c)
	xml := res
	if sum != "" {
		var err error
		xml, err = deps.Gateway.FetchMetadataLiveThrottled(ctx, principal, mavenMirrorArtifact(reg, xmlPath), adapter)
		if err != nil || xml.StatusCode != http.StatusOK {
			return res
		}
	}
	body, changed := mavenWithoutBlocked(ctx, deps.Gateway, principal, reg, xmlPath, xml.Body)
	if !changed {
		return res
	}
	if sum != "" {
		body = []byte(mavenChecksumOf(sum, body) + "\n")
	}
	res.Body = body
	return res
}

// writeMavenDocument writes a live-proxied document with its length; a HEAD
// gets the headers alone.
func writeMavenDocument(c *gin.Context, res cache.MetadataResponse) {
	c.Header("Content-Length", strconv.Itoa(len(res.Body)))
	if c.Request.Method == http.MethodHead {
		if res.ContentType != "" {
			c.Header("Content-Type", res.ContentType)
		}
		c.Status(res.StatusCode)
		c.Writer.WriteHeaderNow()
		return
	}
	c.Data(res.StatusCode, res.ContentType, res.Body)
}

// mavenMetadataFailed answers a metadata fetch that produced no response: a
// credential that cannot be resolved is a 502 before any request is made, an
// upstream that is throttling is its 429 or 503 with Retry-After, anything
// else a 502.
func mavenMetadataFailed(c *gin.Context, art registry.Artifact, err error) {
	var backoff *cache.ErrUpstreamBackoff
	var upstream *registry.ErrUpstreamStatus
	switch {
	case errors.Is(err, cache.ErrCredentialUnavailable):
		logCredentialUnavailable(c, art, err)
		c.String(http.StatusBadGateway, "upstream credential unavailable")
	case errors.As(err, &backoff):
		writeUpstreamThrottled(c, backoff.StatusCode, backoff.RetryAfter)
	case errors.As(err, &upstream) && (upstream.StatusCode == http.StatusTooManyRequests || upstream.StatusCode == http.StatusServiceUnavailable):
		writeUpstreamThrottled(c, upstream.StatusCode, upstream.RetryAfter)
	default:
		slog.WarnContext(c.Request.Context(), "maven metadata fetch failed", "path", art.Path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
}
