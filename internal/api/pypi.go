package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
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

// pypiFilesUpstream is the real upstream file CDN — rewritePypiFileURLs
// matches simple-index file urls against it to rewrite them at kurra's
// own /pypi/<slug>/files/ route. The index host itself (pypi.org) lives on
// internal/registry/pypi.Adapter.IndexUpstream now, not here.
const pypiFilesUpstream = "https://files.pythonhosted.org"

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
		ResolveRegistry(deps.RegistryResolver, registries.PyPI, "slug", plainErrors),
		TenantRateLimit(deps))
	pypi.GET("/simple/:name/", pypiSimpleHandler(deps))
	pypi.GET("/files/:name/*path", pypiFileHandler(deps))
	// `twine upload` publishes to a hosted registry; ResolveRegistry has
	// already checked the pypi:publish permission for the POST, and the
	// hosted-registry license is checked per upload inside the handler. No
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

// pypiSimpleHandler proxies PyPI's PEP 691 JSON simple-index protocol
// through cache.Gateway.FetchMetadataLive — credentialed, rate-limited
// against the same per-upstream budget as a file download, coalesced, and
// reputation-checked, same as every other ecosystem's metadata path (see
// the gateway standardisation plan). HTML-only clients (pip
// before 21.2) aren't supported.
//
// @Summary		PyPI simple index
// @Description	On a mirror registry, live-proxies PyPI's PEP 691 JSON simple-index document for
// @Description	name, with every file's url rewritten to the registry's own files route. On a
// @Description	hosted registry, builds the index (PEP 691 JSON or PEP 503 HTML per Accept) from
// @Description	the files uploaded to it; a project it does not have is a 404 and never reaches pypi.org.
// @Tags			pypi
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			name	path	string	true	"Package name"
// @Success		200	{object}	object	"PEP 691 simple-index JSON document"
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		404	{string}	string	"unknown registry or project"
// @Failure		502	{string}	string	"upstream unavailable"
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

		principal := PrincipalFrom(c)
		art := registry.Artifact{Ecosystem: "pypi", Name: name}
		if !checkEcosystemEnabled(c, deps, principal, art) {
			return
		}
		if !checkReputationGate(c, deps, principal, art) {
			return
		}

		adapter, ok := deps.Registry.Adapter("pypi")
		if !ok {
			c.String(http.StatusNotFound, "unknown ecosystem")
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

		rewritten, ok := rewriteOrFail(c, "pypi", res.Body, func(b []byte) ([]byte, error) {
			return rewritePypiFileURLs(b, RegistryPublicURL(c, deps.BaseURL, reg), name)
		})
		if !ok {
			return
		}
		setStaleHeaders(c, res)

		c.Data(http.StatusOK, "application/vnd.pypi.simple.v1+json", rewritten)
	}
}

// rewritePypiFileURLs points every file's url at the registry's own files
// route (registryURL is its public URL), carrying name as its own path
// segment — see the architecture doc.
func rewritePypiFileURLs(body []byte, registryURL, name string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	base := registryURL + "/files/" + name + "/"

	if files, ok := doc["files"].([]any); ok {
		for _, f := range files {
			file, ok := f.(map[string]any)
			if !ok {
				continue
			}
			url, ok := file["url"].(string)
			if !ok {
				continue
			}
			if rel, found := strings.CutPrefix(url, pypiFilesUpstream+"/"); found {
				file["url"] = base + rel
			}
		}
	}

	return json.Marshal(doc)
}

// pypiFileHandler serves a package file through the cache.
//
// @Summary		Fetch a PyPI package file
// @Description	On a mirror registry, a cache-through fetch of an immutable package file from
// @Description	files.pythonhosted.org. On a hosted registry, serves a ready file uploaded to it
// @Description	(or its `.metadata` core metadata when it has one); a removed or unknown file is a
// @Description	404 and never reaches pypi.org. path captures the whole remaining path segment.
// @Tags			pypi
// @Security		BasicAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			name	path	string	true	"Package name"
// @Param			path	path	string	true	"File path"
// @Success		200	{file}		binary
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		404	{string}	string	"unknown registry or file"
// @Failure		502	{string}	string	"upstream unavailable"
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
		if reg := RegistryFrom(c); reg.Kind == registries.KindHosted {
			if deps.PyPIHosted == nil {
				c.String(http.StatusNotFound, "file not found")
				return
			}
			deps.PyPIHosted.ServeFile(c, reg, name, path)
			return
		}

		serveArtifact(c, deps, registry.Artifact{
			Ecosystem: "pypi",
			Name:      name,
			Path:      path,
		})
	}
}
