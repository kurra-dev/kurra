package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/registry"
)

const (
	nugetIndexUpstream         = "https://api.nuget.org/v3/index.json"
	nugetFlatContainerUpstream = "https://api.nuget.org/v3-flatcontainer"
)

// withNugetAuth requires a bearer token — how `dotnet`/`nuget` clients send
// an API key via the Authorization header.
func withNugetAuth(tokens auth.TokenStore) gin.HandlerFunc {
	return withToken(tokens, bearerToken)
}

// nugetIndexHandler proxies NuGet's v3 service index, rewriting only the
// PackageBaseAddress resource to point at cachegate.
func nugetIndexHandler(c *gin.Context) {
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, nugetIndexUpstream, nil)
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

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream read failed")
		return
	}

	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err == nil {
		if resources, ok := doc["resources"].([]any); ok {
			base := selfBaseURL(c) + "/nuget/v3-flatcontainer/"
			for _, res := range resources {
				entry, ok := res.(map[string]any)
				if !ok {
					continue
				}
				if t, _ := entry["@type"].(string); strings.HasPrefix(t, "PackageBaseAddress/") {
					entry["@id"] = base
				}
			}
		}
		if rewritten, err := json.Marshal(doc); err == nil {
			body = rewritten
		}
	}

	c.Data(http.StatusOK, "application/json", body)
}

// nugetVersionsHandler proxies the flat-container version list, which
// contains no URLs to rewrite.
func nugetVersionsHandler(c *gin.Context) {
	id := strings.ToLower(c.Param("id"))

	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, nugetFlatContainerUpstream+"/"+id+"/index.json", nil)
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

	c.Header("Content-Type", "application/json")
	c.AbortWithStatus(resp.StatusCode)
	io.Copy(c.Writer, resp.Body)
}

// nugetPackageHandler serves a .nupkg file through the cache. NuGet
// requires flat-container ids to be lowercase.
func nugetPackageHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.ToLower(c.Param("id"))
		version := c.Param("version")
		filename := c.Param("filename")

		serveArtifact(c, deps, registry.Artifact{
			Ecosystem: "nuget",
			Name:      id,
			Version:   version,
			Path:      version + "/" + filename,
		})
	}
}
