package api

import (
	"crypto/md5"  //nolint:gosec // Maven publishes .md5 and .sha1 checksums; not a security boundary
	"crypto/sha1" //nolint:gosec // see the md5 import
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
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
		ResolveRegistry(deps.RegistryResolver, registries.Maven, "slug", asText, WithHandlerWritePermissions()),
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
		den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, registries.Maven, name, reg.Addressing)
		if err != nil {
			slog.WarnContext(c.Request.Context(), "maven mirror deny lookup failed", "name", name, "err", err)
			c.String(http.StatusBadGateway, "could not check whether this group or artifact is reserved")
			return false
		}
		if den.Denied {
			c.String(den.Status, "this group or artifact is reserved by a hosted registry and is not served by mirror registries")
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

// mavenHeadHandler serves HEAD, which only a hosted registry answers: it is
// the same as GET without the body. A mirror has no HEAD route.
//
// @Summary		Maven 2 repository protocol, headers only
// @Description	On a hosted registry the same headers as GET (Content-Length, Content-Type,
// @Description	ETag, Last-Modified, Accept-Ranges and the x-checksum headers) without the body,
// @Description	and 304 for matching validators. A mirror answers 404.
// @Tags			maven
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"Maven 2 repository layout path"
// @Success		200	{string}	string	"headers only"
// @Success		304	"not modified: the validators match"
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
			c.Header("Allow", "GET")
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
		c.Header("Allow", "GET")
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
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	res, err := deps.Gateway.FetchMetadataLiveThrottled(c.Request.Context(), principal, art, adapter)
	if err != nil {
		mavenMetadataFailed(c, art, err)
		return
	}
	switch res.StatusCode {
	case http.StatusOK:
		setStaleHeaders(c, res)
		// Only the body, content type and stale headers are relayed, so no
		// upstream validator outlives a rewritten document.
		res = mavenAgeRewrite(c, deps, principal, reg, adapter, path, res)
		c.Data(res.StatusCode, res.ContentType, res.Body)
	case http.StatusNotFound, http.StatusGone:
		c.Data(res.StatusCode, res.ContentType, res.Body)
	case http.StatusUnauthorized, http.StatusForbidden:
		slog.ErrorContext(c.Request.Context(), "maven upstream refused the metadata request", "path", path, "tenant_id", principal.TenantID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream refused the request")
	default:
		slog.WarnContext(c.Request.Context(), "maven upstream metadata unusable", "path", path, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
}

// mavenAgeResolveCap bounds how many versions of one artifact have their
// publish times resolved (one upstream HEAD each): the newest ones in
// document order. Older versions stay listed; the download gate still
// refuses any file that is too new.
const mavenAgeResolveCap = 200

// mavenSplitMetadata splits a path ending in maven-metadata.xml or one of its
// checksum or signature siblings into the document's own path and the
// sibling's suffix ("" for the document itself). base is "" for any other
// path.
func mavenSplitMetadata(path string) (base, suffix string) {
	dir, file := "", path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		dir, file = path[:i+1], path[i+1:]
	}
	switch {
	case file == "maven-metadata.xml":
		return path, ""
	case strings.HasPrefix(file, "maven-metadata.xml."):
		return dir + "maven-metadata.xml", strings.TrimPrefix(file, "maven-metadata.xml.")
	}
	return "", ""
}

// mavenChecksum is the hex digest of body under a Maven checksum suffix.
func mavenChecksum(suffix string, body []byte) (string, bool) {
	var sum []byte
	switch suffix {
	case "sha1":
		s := sha1.Sum(body) //nolint:gosec // see the sha1 import // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
		sum = s[:]
	case "md5":
		s := md5.Sum(body) //nolint:gosec // see the md5 import // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-md5
		sum = s[:]
	case "sha256":
		s := sha256.Sum256(body)
		sum = s[:]
	case "sha512":
		s := sha512.Sum512(body)
		sum = s[:]
	default:
		return "", false
	}
	return hex.EncodeToString(sum), true
}

// mavenAgeRewrite hides too-new versions from an artifact-level
// maven-metadata.xml (the group-level plugin list and snapshot metadata are
// never changed). A checksum sibling of a document that gets rewritten is
// computed from the rewritten body, because Maven and Gradle verify it
// against the document they received: the upstream's would not match. A
// signature (.asc) of a rewritten document cannot be valid, so it is a 404.
// Any other case, and any failure, serves res as it came.
func mavenAgeRewrite(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *mavenreg.Adapter, path string, res cache.MetadataResponse) cache.MetadataResponse {
	base, suffix := mavenSplitMetadata(path)
	if base == "" {
		return res
	}
	ctx := c.Request.Context()
	docArt := mavenMirrorArtifact(reg, base)
	doc := res
	if suffix != "" {
		var err error
		doc, err = deps.Gateway.FetchMetadataLiveThrottled(ctx, principal, docArt, adapter)
		if err != nil || doc.StatusCode != http.StatusOK {
			return res
		}
	}
	versions := mavenreg.MetadataVersions(doc.Body)
	if len(versions) == 0 {
		return res
	}
	dirs := strings.Split(base, "/")
	dirs = dirs[:len(dirs)-1]
	if len(dirs) < 2 {
		return res
	}
	docArt.Name = strings.Join(dirs[:len(dirs)-1], ".") + ":" + dirs[len(dirs)-1]
	f := newListingFilter(ctx, deps, principal, docArt, adapter)
	if !f.Active() {
		return res
	}

	// SNAPSHOT versions are outside the policy: never hidden, never resolved.
	candidates := make([]string, 0, mavenAgeResolveCap)
	for i := len(versions) - 1; i >= 0 && len(candidates) < mavenAgeResolveCap; i-- {
		if !strings.HasSuffix(versions[i], "-SNAPSHOT") {
			candidates = append(candidates, versions[i])
		}
	}
	times := f.Times(candidates)
	if ctx.Err() != nil {
		slog.WarnContext(ctx, "maven metadata not age-filtered: request ended", "name", docArt.Name)
		return res
	}
	resolved := make(map[string]bool, len(candidates))
	for _, v := range candidates {
		resolved[v] = true
	}
	body, changed := mavenreg.FilterMetadata(doc.Body, func(v string) bool {
		return resolved[v] && f.Hides(v, times[v])
	})
	if !changed {
		return res
	}
	if suffix == "" {
		res.Body = body
		return res
	}
	sum, ok := mavenChecksum(suffix, body)
	if !ok {
		return cache.MetadataResponse{StatusCode: http.StatusNotFound, Body: []byte("not found"), ContentType: "text/plain; charset=utf-8"}
	}
	res.Body = []byte(sum)
	res.ContentType = "text/plain; charset=utf-8"
	return res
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
