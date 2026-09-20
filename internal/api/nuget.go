package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// withNugetAuth requires a bearer token — how `dotnet`/`nuget` clients send
// an API key via the Authorization header.
func withNugetAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, bearerToken)
}

// nugetIndexHandler proxies NuGet's v3 service index through
// cache.Gateway.FetchMetadataLive — credentialed, rate-limited, and
// coalesced like every other ecosystem's metadata path (see
// the gateway standardisation plan) — rewriting only the
// PackageBaseAddress resource to point at kurra. The service index is one
// fixed, tenant-global document with no package identity, unlike every
// other live-proxied route in this file — built as a registry.Artifact
// with an empty Name, the convention internal/registry/nuget.Adapter's
// FetchMetadata documents. checkReputationGate is deliberately not
// called here (unlike nugetVersionsHandler): there's no package name to
// check a verdict against.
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
func nugetIndexHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := PrincipalFrom(c)
		art := registry.Artifact{Ecosystem: "nuget", Path: "v3/index.json"}

		adapter, ok := deps.Registry.Adapter("nuget")
		if !ok {
			c.String(http.StatusNotFound, "unknown ecosystem")
			return
		}

		statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
		if err != nil {
			slog.WarnContext(c.Request.Context(), "nuget service-index fetch failed", "err", err)
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}

		if statusCode != http.StatusOK {
			c.Data(statusCode, contentType, body)
			return
		}

		var doc map[string]any
		if err := json.Unmarshal(body, &doc); err == nil {
			if resources, ok := doc["resources"].([]any); ok {
				base := SelfBaseURL(c) + "/nuget/v3-flatcontainer/"
				// PackagePublish/2.0.0's @id is only rewritten to kurra's
				// own push route when publishing is actually wired in
				// for this process (deps.NuGetPublish != nil) — same
				// process-wide granularity as every other publish
				// route's registration, not a per-tenant lookup (see
				// the self-hosted publish design's Task 0
				// decision). An unconfigured/OSS deployment leaves this
				// resource pointing at the real nuget.org push endpoint,
				// unchanged from before this existed.
				pushBase := SelfBaseURL(c) + "/nuget/v3/push"
				for _, res := range resources {
					entry, ok := res.(map[string]any)
					if !ok {
						continue
					}
					t, _ := entry["@type"].(string)
					switch {
					case strings.HasPrefix(t, "PackageBaseAddress/"):
						entry["@id"] = base
					case deps.NuGetPublish != nil && strings.HasPrefix(t, "PackagePublish/"):
						entry["@id"] = pushBase
					}
				}
			}
			if rewritten, err := json.Marshal(doc); err == nil {
				body = rewritten
			}
		}

		c.Data(http.StatusOK, "application/json", body)
	}
}

// nugetVersionsHandler proxies the flat-container version list through
// cache.Gateway.FetchMetadataLive — credentialed, rate-limited against the
// same per-upstream budget as a .nupkg download, coalesced, and
// reputation-checked, same as every other ecosystem's metadata path (see
// the gateway standardisation plan). Contains no URLs to
// rewrite.
//
// @Summary		NuGet package version list
// @Description	Live-proxies the flat-container version list for id (lowercased).
// @Tags			nuget
// @Security		BearerAuth
// @Param			id	path	string	true	"Package ID"
// @Success		200	{object}	object	"NuGet flat-container version list JSON document"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/nuget/v3-flatcontainer/{id}/index.json [get]
func nugetVersionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.ToLower(c.Param("id"))

		principal := PrincipalFrom(c)

		// Try a tenant's own pushed package first (an enterprise-only
		// capability — see NuGetPublishExtension), falling through to
		// the api.nuget.org mirror only if nothing's been pushed by
		// this id.
		if deps.NuGetPublish != nil && deps.NuGetPublish.ServeVersions(c, principal, id) {
			return
		}

		art := registry.Artifact{Ecosystem: "nuget", Name: id}
		if !checkReputationGate(c, deps, principal, art) {
			return
		}

		adapter, ok := deps.Registry.Adapter("nuget")
		if !ok {
			c.String(http.StatusNotFound, "unknown ecosystem")
			return
		}

		statusCode, body, contentType, err := deps.Gateway.FetchMetadataLive(c.Request.Context(), principal, art, adapter)
		if err != nil {
			slog.WarnContext(c.Request.Context(), "nuget version-list fetch failed", "id", id, "err", err)
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}

		if contentType == "" {
			contentType = "application/json"
		}
		c.Data(statusCode, contentType, body)
	}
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

		// Try a tenant's own pushed package first — see
		// nugetVersionsHandler's identical fallthrough above.
		if deps.NuGetPublish != nil && deps.NuGetPublish.ServePackageFile(c, PrincipalFrom(c), id, version, filename) {
			return
		}

		serveArtifact(c, deps, registry.Artifact{
			Ecosystem: "nuget",
			Name:      id,
			Version:   version,
			Path:      version + "/" + filename,
		})
	}
}
