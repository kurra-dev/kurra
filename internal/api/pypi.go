package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/pypiindex"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	pypireg "github.com/kurra-dev/kurra/internal/registry/pypi"
)

// pypiPep503NonAlnum is an unexported copy of pypipackage.NormalizeName's
// regexp: internal/pypihosted imports this package, so this one cannot
// import it back.
var pypiPep503NonAlnum = regexp.MustCompile(`[-_.]+`)

// pypiNormalizeName applies PEP 503's project-name normalization: PyPI
// treats two names differing only in case or separator choice as the same
// project.
func pypiNormalizeName(name string) string {
	return pypiPep503NonAlnum.ReplaceAllString(strings.ToLower(name), "-")
}

// pypiNormalizedNamePattern is a valid project name after PEP 503
// normalization: the PEP 508 name grammar
// (https://peps.python.org/pep-0508/#names) lowercased with every
// separator run collapsed to "-".
var pypiNormalizedNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// pypiValidNormalizedName returns name's PEP 503 normalized form and
// whether that form is a valid project name.
func pypiValidNormalizedName(name string) (string, bool) {
	normalized := pypiNormalizeName(name)
	return normalized, pypiNormalizedNamePattern.MatchString(normalized)
}

// pypiFileHostPattern is a host (and optional port) a rewritten file URL may
// name: no userinfo, brackets or anything else that is not a plain host.
var pypiFileHostPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?(:[0-9]{1,5})?$`)

// withPypiAuth requires a token as the HTTP Basic password — pip's
// user:token@host index-url syntax; pip has no native bearer support.
func withPypiAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, basicPasswordToken)
}

// registerPyPIRoutes mounts the PyPI protocol under /pypi/<slug>/: every
// request is authenticated, then resolved to one of the tenant's PyPI
// registries (404 for an unknown or removed slug), then served by that
// registry's kind. Errors are plain text, what pip and twine print.
// Nothing is registered without Deps.RegistryResolver.
func registerPyPIRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	plainErrors := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, "%s", message) })
	pypi := engine.Group("/pypi/:slug",
		withPypiAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, ecosystem.PyPI, "slug", plainErrors),
		TenantRateLimit(deps))
	pypi.GET("/simple/", pypiSimpleRootHandler(deps))
	pypi.HEAD("/simple/", pypiSimpleRootHandler(deps))
	pypi.GET("/simple/:name/", pypiSimpleHandler(deps))
	pypi.HEAD("/simple/:name/", pypiSimpleHandler(deps))
	pypi.GET("/files/:name/*path", pypiFileHandler(deps))
	pypi.HEAD("/files/:name/*path", pypiFileHandler(deps))
	pypi.GET("/integrity/:name/:version/:filename/provenance", pypiProvenanceHandler(deps))
	pypi.HEAD("/integrity/:name/:version/:filename/provenance", pypiProvenanceHandler(deps))
	// `twine upload` publishes to a hosted registry; ResolveRegistry has
	// already checked the pypi:publish permission for the POST. No
	// DELETE here — twine's own wire protocol has no delete; see
	// internal/pypihosted.RegisterRoutes for the admin-API equivalent.
	pypi.POST("/legacy/", pypiUploadHandler(deps))
}

// pypiUploadHandler hands an upload to the hosted registry the request
// resolved to; a mirror cannot be uploaded to.
func pypiUploadHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if reg := RegistryFrom(c); reg.Kind != registries.KindHosted || deps.PyPIHosted == nil {
			c.String(http.StatusMethodNotAllowed, "this registry is a mirror and cannot be uploaded to")
			return
		}
		deps.PyPIHosted.HandleUpload(c)
	}
}

// pypiMirrorHeadRefused answers a HEAD to a mirror, which only serves GET:
// answering it would fetch the whole upstream object, and it reports whether
// it did.
func pypiMirrorHeadRefused(c *gin.Context, reg registries.Registry) bool {
	if c.Request.Method != http.MethodHead || reg.Kind == registries.KindHosted {
		return false
	}
	c.Header("Allow", http.MethodGet)
	c.Status(http.StatusMethodNotAllowed)
	return true
}

// pypiSimpleRootHandler serves the simple index's root page: the projects of
// a hosted registry.
//
// @Summary		PyPI simple index root
// @Description	On a hosted registry, lists the registry's projects (PEP 691 JSON or PEP 503 HTML per
// @Description	Accept, Vary: Accept, ETag and 304). A mirror does not list its upstream's projects
// @Description	and answers 404.
// @Tags			pypi
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Success		200	{object}	object	"PEP 691 root JSON document, or the PEP 503 HTML page"
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		404	{string}	string	"unknown registry, or a mirror"
// @Failure		406	{string}	string	"no acceptable representation"
// @Router			/pypi/{slug}/simple/ [get]
func pypiSimpleRootHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		if reg.Kind != registries.KindHosted || deps.PyPIHosted == nil {
			c.String(http.StatusNotFound, "this registry does not list its projects")
			return
		}
		deps.PyPIHosted.ServeSimpleRoot(c, reg)
	}
}

// pypiProvenanceHandler serves a hosted file's PEP 740 provenance.
//
// @Summary		PyPI file provenance
// @Description	On a hosted registry, the PEP 740 provenance object for a file: the attestations its
// @Description	upload carried (application/vnd.pypi.integrity.v1+json). 404 when the file has
// @Description	none, was removed or does not exist. A mirror answers 404.
// @Tags			pypi
// @Security		BasicAuth
// @Produce		json
// @Param			slug		path	string	true	"Registry slug"
// @Param			name		path	string	true	"Project name"
// @Param			version		path	string	true	"Release version"
// @Param			filename	path	string	true	"File name"
// @Success		200	{object}	object	"PEP 740 provenance object"
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		404	{string}	string	"unknown registry, file or provenance"
// @Router			/pypi/{slug}/integrity/{name}/{version}/{filename}/provenance [get]
func pypiProvenanceHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		name, ok := pypiValidNormalizedName(c.Param("name"))
		if reg.Kind != registries.KindHosted || deps.PyPIHosted == nil || !ok {
			c.String(http.StatusNotFound, "not found")
			return
		}
		deps.PyPIHosted.ServeProvenance(c, reg, name, c.Param("version"), c.Param("filename"))
	}
}

// pypiSimpleHandler serves a project's simple index. A mirror proxies its
// upstream's page through cache.Gateway.FetchMetadataLiveStale — credentialed,
// rate-limited against the upstream's own budget, coalesced, reputation-checked
// and served stale when the upstream is down.
//
// @Summary		PyPI simple index
// @Description	On a mirror registry, live-proxies the upstream's simple-index page for name
// @Description	(PEP 691 JSON or PEP 503 HTML, whichever the upstream offers) and answers in the
// @Description	representation Accept selects (q-values honoured, JSON by default, 406 when none is
// @Description	acceptable, Vary: Accept), converting between the two when needed. Every file's url
// @Description	is rewritten to the registry's own files route; yanked, requires-python and
// @Description	core-metadata information is kept. A name reserved by a hosted registry is a 403
// @Description	with a plain-text reason, also when a copy is cached. On a hosted registry, builds
// @Description	the index (PEP 691 api-version 1.3: normalized name, versions, per-file size,
// @Description	upload-time, requires-python, yanked, core-metadata, hashes and a provenance url
// @Description	when the upload carried attestations) from the files uploaded to it. A project it
// @Description	has never had is a 404 and never reaches an upstream; one whose releases were all
// @Description	removed is a 200 with no files. The response has a strong ETag per representation
// @Description	that changes on every write to the project, so If-None-Match is a 304; HEAD is
// @Description	supported on hosted registries.
// @Tags			pypi
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			name	path	string	true	"Package name"
// @Success		200	{object}	object	"PEP 691 simple-index JSON document, or the PEP 503 HTML page"
// @Success		304	"not modified (hosted registries: If-None-Match matched the ETag)"
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		403	{string}	string	"name reserved by a hosted registry"
// @Failure		404	{string}	string	"unknown registry or project"
// @Failure		405	{string}	string	"HEAD on a mirror"
// @Failure		406	{string}	string	"no acceptable representation"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/pypi/{slug}/simple/{name}/ [head]
// @Router			/pypi/{slug}/simple/{name}/ [get]
func pypiSimpleHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := c.Param("name")
		name, ok := pypiValidNormalizedName(raw)
		if !ok {
			c.String(http.StatusNotFound, "not found")
			return
		}
		reg := RegistryFrom(c)
		if pypiMirrorHeadRefused(c, reg) {
			return
		}
		if raw != name {
			// PEP 503: a repository MAY redirect unnormalized URLs to the
			// canonical normalized URL.
			c.Redirect(http.StatusMovedPermanently, "/pypi/"+reg.Slug+"/simple/"+name+"/")
			return
		}

		// A hosted registry answers from what was uploaded to it; a miss is
		// a 404 and never reaches pypi.org.
		if reg.Kind == registries.KindHosted {
			if deps.PyPIHosted == nil {
				c.String(http.StatusNotFound, "not found")
				return
			}
			deps.PyPIHosted.ServeSimpleIndex(c, reg, name)
			return
		}

		serveMirrorIndex(c, deps, reg, name)
	}
}

// pypiMirrorArtifact is the artifact a mirror fetches name's index through:
// scoped to the registry for the cache key and the registry's own upstream
// credential.
func pypiMirrorArtifact(reg registries.Registry, name string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:            "pypi",
		Name:                 name,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
	}
}

// pypiMirrorAdapter builds the adapter for reg's own upstream. The upstream
// URL was validated when the registry was written and again at dial time by
// the upstream HTTP client.
func pypiMirrorAdapter(deps Deps, reg registries.Registry) (*pypireg.Adapter, bool) {
	upstream := strings.TrimRight(reg.UpstreamURL, "/")
	if upstream == "" {
		return nil, false
	}
	return pypireg.NewForUpstream(upstream, deps.UpstreamHTTPClient), true
}

// checkPypiMirrorDenied refuses (the denial's status, a plain-text reason pip
// prints) a project the tenant's hosted registries reserve or have ever
// hosted, and reports whether the request may continue. It runs before any
// cache or upstream access, so content cached earlier, or a stale copy of an
// index, is not served either. A failed lookup refuses too (502): a name that
// might be hosted here is not worth serving. The reason does not say which
// registry or tenant reserved the name.
func checkPypiMirrorDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, names ...string) bool {
	if deps.MirrorDenier == nil {
		return true
	}
	for _, name := range names {
		den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, ecosystem.PyPI, name, reg.Addressing)
		if err != nil {
			slog.WarnContext(c.Request.Context(), "pypi mirror deny lookup failed", "name", name, "err", err)
			c.String(http.StatusBadGateway, "could not check whether this project name is reserved")
			return false
		}
		if den.Denied {
			writeRefusal(c, registry.Artifact{Ecosystem: string(ecosystem.PyPI)}, den.Status, reservedNameMessage("project", name))
			return false
		}
	}
	return true
}

// serveMirrorIndex answers a mirror registry's project page: the upstream's
// page (PEP 691 JSON or PEP 503 HTML, whichever it offers) converted to the
// representation the client asked for, with every file's url rewritten to the
// registry's own files route.
func serveMirrorIndex(c *gin.Context, deps Deps, reg registries.Registry, name string) {
	principal := PrincipalFrom(c)
	if !checkPypiMirrorDenied(c, deps, principal, reg, name) {
		return
	}
	format, ok := pypiindex.Negotiate(c.GetHeader("Accept"))
	c.Header("Vary", "Accept")
	if !ok {
		c.String(http.StatusNotAcceptable, pypiindex.NotAcceptableMessage)
		return
	}

	art := pypiMirrorArtifact(reg, name)
	if !checkEcosystemEnabled(c, deps, principal, art) {
		return
	}
	if !checkReputationGate(c, deps, principal, art) {
		return
	}
	adapter, ok := pypiMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}

	res, err := deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, art, adapter)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "pypi simple-index fetch failed", "name", name, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	if res.StatusCode != http.StatusOK {
		c.Data(res.StatusCode, res.ContentType, res.Body)
		return
	}

	// The page is always rebuilt and sent without the upstream's ETag or
	// Content-Length, so no validator of the unfiltered page reaches a client.
	// A file the download gates will refuse (blocked by a gate, or inside the
	// minimum release age) stays listed, marked yanked with the reason: pip
	// and uv skip a yanked file for a range, and print its reason for an exact
	// pin.
	marks := newListingMarks(c.Request.Context(), deps, principal, art, adapter)
	rewritten, ok := rewriteOrFail(c, "pypi", res.Body, func(b []byte) ([]byte, error) {
		var yank func(string, time.Time) string
		if marks.Active() {
			yank = marks.Mark
		}
		out, err := renderPypiMirrorIndex(b, res.ContentType, adapter.IndexURL(name), RegistryPublicURL(c, deps.BaseURL, reg), name, format, marks.Prepare, yank)
		if err != nil && yank != nil {
			// Serve the page unmarked rather than fail the listing.
			slog.WarnContext(c.Request.Context(), "pypi listing marking failed", "name", name, "err", err)
			return renderPypiMirrorIndex(b, res.ContentType, adapter.IndexURL(name), RegistryPublicURL(c, deps.BaseURL, reg), name, format, nil, nil)
		}
		return out, err
	})
	if !ok {
		return
	}
	setStaleHeaders(c, res)
	c.Data(http.StatusOK, format.ContentType, rewritten)
}

// renderPypiMirrorIndex converts an upstream page (body, fetched from
// pageURL) to format with every file url pointing at the registry's files
// route. A file on a host that is not http(s) is dropped. A file yank (nil:
// none) returns a message for, given its file name and upload-time, is marked
// yanked with it; prepare (optional) is first given every file name.
func renderPypiMirrorIndex(body []byte, contentType, pageURL, registryURL, name string, format pypiindex.Format, prepare func([]string), yank func(string, time.Time) string) ([]byte, error) {
	page, err := url.Parse(pageURL)
	if err != nil {
		return nil, err
	}
	doc, err := pypiindex.Parse(contentType, body, page, name)
	if err != nil {
		return nil, err
	}
	if yank != nil {
		if prepare != nil {
			var files []string
			for _, f := range pypiindex.Files(doc) {
				if n, _ := f["filename"].(string); n != "" {
					files = append(files, n)
				}
			}
			prepare(files)
		}
		pypireg.MarkYanked(doc, yank)
	}
	pypiindex.RewriteFiles(doc, page, func(abs *url.URL) (string, bool) {
		return pypiMirrorFileURL(registryURL, name, abs)
	})
	if format.IsJSON() {
		return pypiindex.Marshal(doc)
	}
	return pypiindex.RenderHTML(doc, name), nil
}

// pypiMirrorFileURL is the files-route URL for an upstream file URL. The route
// carries the file's origin (scheme and host) because an index can list files
// on any host, and name because the path alone often has no project in it.
// A query string on the upstream URL is not carried.
func pypiMirrorFileURL(registryURL, name string, abs *url.URL) (string, bool) {
	scheme := strings.ToLower(abs.Scheme)
	path := strings.TrimPrefix(abs.EscapedPath(), "/")
	if (scheme != "http" && scheme != "https") || !pypiFileHostPattern.MatchString(abs.Host) || path == "" {
		return "", false
	}
	return registryURL + "/files/" + name + "/" + scheme + "/" + strings.ToLower(abs.Host) + "/" + path, true
}

// pypiMirrorFileName is the file name a files-route path
// ("<scheme>/<host>/<path>") ends in. The path is not cleaned: the project's
// index decides which spellings exist.
func pypiMirrorFileName(path string) (filename string, ok bool) {
	parts := strings.SplitN(path, "/", 3) // no TrimPrefix: a leading "/" must fail
	if len(parts) != 3 || (parts[0] != "http" && parts[0] != "https") ||
		!pypiFileHostPattern.MatchString(parts[1]) || parts[1] != strings.ToLower(parts[1]) || parts[2] == "" {
		return "", false
	}
	for _, seg := range strings.Split(parts[2], "/") {
		if seg == "." || seg == ".." {
			return "", false
		}
	}
	return parts[2][strings.LastIndex(parts[2], "/")+1:], true
}

// pypiRecordNames is rec's project plus every other project rec's file name
// can mean, which is what the wire reads.
func pypiRecordNames(rec catalog.Record) []string {
	names := []string{rec.Name}
	file := rec.Path[strings.LastIndex(rec.Path, "/")+1:]
	if projects, ok := pypiindex.FilenameProjects(file); ok {
		for _, project := range projects {
			if project != rec.Name {
				names = append(names, project)
			}
		}
	}
	return names
}

// pypiRecordRefused is the console download's counterpart of the checks the
// files route makes before it serves a mirror file: a file the route would
// not serve, or a reading of its name that is blocked, gets no download.
func pypiRecordRefused(ctx context.Context, deps Deps, p auth.Principal, reg registries.Registry, rec catalog.Record) (reason string, refused bool) {
	file := rec.Path[strings.LastIndex(rec.Path, "/")+1:]
	projects, ok := pypiindex.FilenameProjects(file)
	if !ok || len(projects) > maxPypiFileProjects {
		return "this file is not served by a PyPI mirror", true
	}
	if _, ok := fileversion.PyPI(rec.Name, file); !ok {
		return "this file's version cannot be read from its name", true
	}
	if len(projects) < 2 {
		return "", false
	}
	if _, err := pypiReadingsRefused(ctx, deps, p, reg, rec.Name, projects, rec.Path); err != nil {
		if reason, ok := governanceRefusal(err); ok {
			return reason, true
		}
		slog.WarnContext(ctx, "pypi reading check failed", "name", rec.Name, "err", err)
		return "could not check every project this file name can mean", true
	}
	return "", false
}

// maxPypiFileProjects bounds the projects a file name may read as; real names
// have one to three.
const maxPypiFileProjects = 8

// pypiReadingsRefused runs the name-level controls that need no upstream
// (blocklist: governance, advisory, license; reputation) over every project a
// file name can mean other than name, which the cache judges itself. It
// returns the artifact refused and why, or nil. Version is left empty: the
// checkers read it from the name and path, so each reading is judged at its
// own version.
func pypiReadingsRefused(ctx context.Context, deps Deps, p auth.Principal, reg registries.Registry, name string, projects []string, path string) (registry.Artifact, error) {
	if deps.Gateway == nil {
		return registry.Artifact{}, nil
	}
	for _, project := range projects {
		if project == name {
			continue
		}
		art := pypiMirrorArtifact(reg, project)
		art.Path = path
		verdict, err := deps.Gateway.CheckReputation(ctx, p, art)
		if err != nil {
			// Fail secure, as the gateway's own reputation check does.
			verdict = policy.Verdict{Decision: policy.Block, Reasons: []string{"reputation check failed"}}
		}
		if verdict.Decision == policy.Block {
			deps.Gateway.RecordReputationRefusal(ctx, p, art, verdict)
			return art, &cache.ErrReputationBlocked{Artifact: art, Verdict: verdict}
		}
		if err := deps.Gateway.CheckBlocklist(ctx, p, art); err != nil {
			return art, err
		}
	}
	return registry.Artifact{}, nil
}

// errPypiIndexUnavailable is a lookup of a project's index that failed, as
// opposed to one that did not list the host.
var errPypiIndexUnavailable = errors.New("pypi: project index unavailable")

// pypiAllowFileHost reports whether name's upstream index names origin as a
// file host. It reads the same cached, revalidated page the index route
// serves, and runs only when a file is not already cached.
func pypiAllowFileHost(ctx context.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *pypireg.Adapter, name, origin string) (bool, error) {
	res, err := deps.Gateway.FetchMetadataLiveStale(ctx, principal, pypiMirrorArtifact(reg, name), adapter)
	if err != nil {
		return false, errors.Join(errPypiIndexUnavailable, err)
	}
	switch {
	case res.StatusCode == http.StatusOK:
	case res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests:
		return false, errPypiIndexUnavailable
	default:
		return false, nil
	}
	page, err := url.Parse(adapter.IndexURL(name))
	if err != nil {
		return false, err
	}
	doc, err := pypiindex.Parse(res.ContentType, res.Body, page, name)
	if err != nil {
		return false, errors.Join(errPypiIndexUnavailable, err)
	}
	return pypiindex.FileOrigins(doc, page)[origin], nil
}

// serveMirrorFile serves a file of a mirror registry through the cache. The
// project in the path must be the project the filename belongs to, so the
// route cannot be used to fetch one project's file under another's name.
func serveMirrorFile(c *gin.Context, deps Deps, reg registries.Registry, name, path string) {
	principal := PrincipalFrom(c)
	filename, ok := pypiMirrorFileName(path)
	if !ok {
		c.String(http.StatusNotFound, "not found")
		return
	}
	projects, ok := pypiindex.FilenameProjects(filename)
	if !ok || len(projects) > maxPypiFileProjects || !slices.Contains(projects, name) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	// A file whose version its name does not state would skip every control
	// that judges a version.
	if _, ok := fileversion.PyPI(name, filename); !ok {
		c.String(http.StatusNotFound, "not found")
		return
	}
	// A filename can read as more than one project ("a-1-1.0.tar.gz" is
	// "a" or "a-1"); none of them may be reserved, whichever the path names.
	if !checkPypiMirrorDenied(c, deps, principal, reg, projects...) {
		return
	}
	// The cache judges name; every other reading is judged here, before any
	// index lookup can answer 404.
	if len(projects) > 1 {
		if refused, err := pypiReadingsRefused(c.Request.Context(), deps, principal, reg, name, projects, path); err != nil {
			handleFetchError(c, deps, refused, err)
			return
		}
	}

	adapter, ok := pypiMirrorAdapter(deps, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	adapter.AllowFileHost = func(ctx context.Context, o string) (bool, error) {
		return pypiAllowFileHost(ctx, deps, principal, reg, adapter, name, o)
	}

	art := pypiMirrorArtifact(reg, name)
	art.Path = strings.TrimPrefix(path, "/")
	// The object lives under the registry's own prefix, so removing the
	// registry removes it.
	cacheKey := registry.Artifact{Ecosystem: art.Ecosystem, Name: name, Path: art.Path}.CacheKey()
	art.StorageKey = registries.MirrorPrefix(reg) + cacheKey
	serveArtifactWithAdapter(c, deps, art, adapter, pypiRouteClass(art.Path), http.StatusNotFound)
}

// pypiRouteClass is the delivery class of a file: wheels and sdists may
// redirect; core metadata (.metadata) and provenance always stream.
func pypiRouteClass(path string) registries.RouteClass {
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, ".metadata") || strings.HasSuffix(lower, ".provenance") {
		return registries.RouteMetadata
	}
	return registries.RouteArtifact
}

// pypiFileHandler serves a package file through the cache.
//
// @Summary		Fetch a PyPI package file
// @Description	On a mirror registry, a cache-through fetch of an immutable package file (or its
// @Description	`.metadata` core metadata) from the host named in the rewritten index url:
// @Description	path is "<scheme>/<host>/<path on that host>", spelled as the rewritten index
// @Description	writes it. A file not yet cached is fetched only when the project's own index lists
// @Description	that exact url (its `.metadata` when the entry advertises core metadata, its `.asc`
// @Description	when it states gpg-sig); otherwise it is a 404. The file name must belong to the
// @Description	project in the path and state a version the name can be read from (404 otherwise),
// @Description	and a name reserved by a hosted registry, or any other project the file name can
// @Description	mean that is blocked, is refused also for cached files. On a hosted registry, serves a ready file
// @Description	uploaded to it (or its `.metadata` core metadata when it has one), yanked or not;
// @Description	a removed or unknown file is a 404 and never reaches an upstream. Hosted files
// @Description	carry Content-Length, a strong ETag (the sha256) and Accept-Ranges, and support
// @Description	HEAD, If-None-Match (304), Range and If-Range (206, served from a temporary copy).
// @Description	path captures the whole remaining path.
// @Tags			pypi
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			name	path	string	true	"Package name"
// @Param			path	path	string	true	"File path"
// @Success		200	{file}		binary
// @Success		206	{file}		binary	"hosted: the requested byte range"
// @Success		304	"not modified (hosted: If-None-Match matched the ETag)"
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		403	{string}	string	"name reserved by a hosted registry"
// @Failure		404	{string}	string	"unknown registry or file"
// @Failure		405	{string}	string	"HEAD on a mirror"
// @Failure		416	{string}	string	"hosted: range not satisfiable"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/pypi/{slug}/files/{name}/{path} [head]
// @Router			/pypi/{slug}/files/{name}/{path} [get]
func pypiFileHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := c.Param("name")
		path := strings.TrimPrefix(c.Param("path"), "/")
		if strings.Contains(raw, "..") || strings.Contains(path, "..") {
			c.String(http.StatusBadRequest, "invalid pypi file path")
			return
		}
		name, ok := pypiValidNormalizedName(raw)
		if !ok {
			c.String(http.StatusNotFound, "not found")
			return
		}

		// A hosted registry serves only its own files, as the index route
		// above does.
		reg := RegistryFrom(c)
		if pypiMirrorHeadRefused(c, reg) {
			return
		}
		if reg.Kind == registries.KindHosted {
			if deps.PyPIHosted == nil {
				c.String(http.StatusNotFound, "file not found")
				return
			}
			deps.PyPIHosted.ServeFile(c, reg, name, path)
			return
		}

		serveMirrorFile(c, deps, reg, name, path)
	}
}
