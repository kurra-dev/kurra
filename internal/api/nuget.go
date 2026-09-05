package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	nugetIndexUpstream         = "https://api.nuget.org/v3/index.json"
	nugetFlatContainerUpstream = "https://api.nuget.org/v3-flatcontainer"
)

// withNugetAuth requires a bearer token — how `dotnet`/`nuget` clients send
// an API key via the Authorization header.
func withNugetAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, bearerToken)
}

// nugetIndexHandler proxies NuGet's v3 service index, rewriting only the
// PackageBaseAddress resource to point at kurra.
//
// @Summary		NuGet v3 service index
// @Description	Live-proxies api.nuget.org's v3 service index, with the
// @Description	PackageBaseAddress resource's @id rewritten to kurra's own
// @Description	flat-container route.
// @Tags			nuget
// @Security		BearerAuth
// @Success		200	{object}	object	"NuGet v3 service index JSON document"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/nuget/v3/index.json [get]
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
			base := SelfBaseURL(c) + "/nuget/v3-flatcontainer/"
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
//
// @Summary		NuGet package version list
// @Description	Live-proxies the flat-container version list for id (lowercased).
// @Tags			nuget
// @Security		BearerAuth
// @Param			id	path	string	true	"Package ID"
// @Success		200	{object}	object	"NuGet flat-container version list JSON document"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/nuget/v3-flatcontainer/{id}/index.json [get]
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
//
// @Summary		Fetch a NuGet package
// @Description	Cache-through fetch of an immutable .nupkg (or its .nuspec/checksum
// @Description	sibling) file.
// @Tags			nuget
// @Security		BearerAuth
// @Param			id			path	string	true	"Package ID"
// @Param			version		path	string	true	"Package version"
// @Param			filename	path	string	true	"File name"
// @Success		200	{file}		binary
// @Router			/nuget/v3-flatcontainer/{id}/{version}/{filename} [get]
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
