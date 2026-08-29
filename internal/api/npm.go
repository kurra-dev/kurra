package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/registry"
)

const npmUpstream = "https://registry.npmjs.org"

// withNpmAuth requires a bearer token — npm's own _authToken convention.
func withNpmAuth(tokens auth.TokenStore) gin.HandlerFunc {
	return withToken(tokens, bearerToken)
}

// npmHandler serves the npm registry protocol. See the architecture doc
// for why metadata is proxied+rewritten rather than cached.
//
// @Summary		npm registry protocol
// @Description	Package metadata (live-proxied from registry.npmjs.org, dist.tarball
// @Description	URLs rewritten to point back here) when pkg has no "/-/" tarball segment;
// @Description	a tarball fetch (cached) when it does. pkg captures the whole remaining
// @Description	path — it's not a single path segment.
// @Tags			npm
// @Security		BearerAuth
// @Param			pkg	path	string	true	"Package name, or name/-/tarball for a tarball fetch"
// @Success		200	{object}	object	"npm package metadata document, or tarball bytes"
// @Failure		401	{string}	string	"missing/invalid token"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/npm/{pkg} [get]
func npmHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		pkgPath := strings.TrimPrefix(c.Param("pkg"), "/")

		if name, tarball, ok := strings.Cut(pkgPath, "/-/"); ok {
			serveArtifact(c, deps, registry.Artifact{
				Ecosystem: "npm",
				Name:      name,
				Path:      tarball,
			})
			return
		}

		proxyNpmMetadata(c, pkgPath)
	}
}

func proxyNpmMetadata(c *gin.Context, name string) {
	upstreamURL := fmt.Sprintf("%s/%s", npmUpstream, name)

	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, upstreamURL, nil)
	if err != nil {
		c.String(http.StatusInternalServerError, "bad upstream request")
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		c.AbortWithStatus(resp.StatusCode)
		io.Copy(c.Writer, resp.Body)
		return
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream read failed")
		return
	}

	rewritten, err := rewriteNpmTarballURLs(body, c)
	if err != nil {
		// Fall back to the unmodified upstream body rather than failing
		// the request outright over a rewrite issue.
		rewritten = body
	}

	c.Data(http.StatusOK, "application/json", rewritten)
}

// rewriteNpmTarballURLs points every version's dist.tarball at cachegate's
// own npm route instead of registry.npmjs.org.
func rewriteNpmTarballURLs(body []byte, c *gin.Context) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	base := selfBaseURL(c) + "/npm/"

	if versions, ok := doc["versions"].(map[string]any); ok {
		for _, v := range versions {
			version, ok := v.(map[string]any)
			if !ok {
				continue
			}
			dist, ok := version["dist"].(map[string]any)
			if !ok {
				continue
			}
			tarball, ok := dist["tarball"].(string)
			if !ok {
				continue
			}
			if rel, found := strings.CutPrefix(tarball, npmUpstream+"/"); found {
				dist["tarball"] = base + rel
			}
		}
	}

	return json.Marshal(doc)
}
