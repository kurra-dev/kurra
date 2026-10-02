package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// pypiPep503NonAlnum is an unexported copy of
// enterprise/pypipackage.NormalizeName's own regexp — internal/api can't
// import an enterprise-tagged package (the OSS build must still
// compile), and this is small/self-contained enough that duplicating it
// beats inventing a shared seam just for one regex (same call npm/
// maven/cargo's own small path-parsing helpers already made against
// their enterprise twins).
var pypiPep503NonAlnum = regexp.MustCompile(`[-_.]+`)

// pypiNormalizeName applies PEP 503's project-name normalization —
// see enterprise/pypipackage.NormalizeName's doc for why this matters:
// PyPI treats two names differing only in case or separator choice as
// the same project.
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
// own /pypi/files/ route. The index host itself (pypi.org) lives on
// internal/registry/pypi.Adapter.IndexUpstream now, not here.
const pypiFilesUpstream = "https://files.pythonhosted.org"

// withPypiAuth requires a token as the HTTP Basic password — pip's
// user:token@host index-url syntax; pip has no native bearer support.
func withPypiAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, basicPasswordToken)
}

// pypiSimpleHandler proxies PyPI's PEP 691 JSON simple-index protocol
// through cache.Gateway.FetchMetadataLive — credentialed, rate-limited
// against the same per-upstream budget as a file download, coalesced, and
// reputation-checked, same as every other ecosystem's metadata path (see
// the gateway standardisation plan). HTML-only clients (pip
// before 21.2) aren't supported.
//
// @Summary		PyPI simple index
// @Description	Live-proxies PyPI's PEP 691 JSON simple-index document for name, with
// @Description	every file's url rewritten to kurra's own /pypi/files/ route.
// @Tags			pypi
// @Security		BasicAuth
// @Param			name	path	string	true	"Package name"
// @Success		200	{object}	object	"PEP 691 simple-index JSON document"
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/pypi/simple/{name}/ [get]
func pypiSimpleHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := c.Param("name")
		name, ok := pypiValidNormalizedName(raw)
		if !ok {
			c.String(http.StatusNotFound, "not found")
			return
		}
		if raw != name {
			// PEP 503: a repository MAY redirect unnormalized URLs to the
			// canonical normalized URL.
			c.Redirect(http.StatusMovedPermanently, "/pypi/simple/"+name+"/")
			return
		}

		principal := PrincipalFrom(c)

		// Try a tenant's own uploaded project first (an enterprise-only
		// capability — see PyPIPublishExtension), falling through to
		// the pypi.org mirror only if nothing's been uploaded by this
		// (PEP 503-normalized) name.
		if deps.PyPIPublish != nil && deps.PyPIPublish.ServeSimpleIndex(c, principal, name) {
			return
		}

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
			return rewritePypiFileURLs(b, c, name)
		})
		if !ok {
			return
		}
		setStaleHeaders(c, res)

		c.Data(http.StatusOK, "application/vnd.pypi.simple.v1+json", rewritten)
	}
}

// rewritePypiFileURLs points every file's url at kurra, carrying name
// as its own path segment — see the architecture doc.
func rewritePypiFileURLs(body []byte, c *gin.Context, name string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	base := SelfBaseURL(c) + "/pypi/files/" + name + "/"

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
// @Description	Cache-through fetch of an immutable package file from
// @Description	files.pythonhosted.org. path captures the whole remaining path segment.
// @Tags			pypi
// @Security		BasicAuth
// @Param			name	path	string	true	"Package name"
// @Param			path	path	string	true	"File path"
// @Success		200	{file}		binary
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/pypi/files/{name}/{path} [get]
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

		// Try a tenant's own uploaded file first — see
		// pypiSimpleHandler's identical fallthrough above.
		if deps.PyPIPublish != nil && deps.PyPIPublish.ServeFile(c, PrincipalFrom(c), name, path) {
			return
		}

		serveArtifact(c, deps, registry.Artifact{
			Ecosystem: "pypi",
			Name:      name,
			Path:      path,
		})
	}
}
