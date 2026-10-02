package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// nugetAuthToken accepts Bearer, then Basic (password = token, sent after
// a challenge), and on write methods X-NuGet-ApiKey (push). When the API
// key and Basic are both present they must be the same token, else no
// token is returned — no silent pick (UP-NUGET-01).
func nugetAuthToken(r *http.Request) (string, bool) {
	if token, ok := bearerToken(r); ok {
		return token, true
	}
	basic, hasBasic := basicPasswordToken(r)
	if r.Method != http.MethodPut && r.Method != http.MethodDelete && r.Method != http.MethodPost {
		return basic, hasBasic
	}
	apiKey := r.Header.Get("X-NuGet-ApiKey")
	switch {
	case apiKey == "":
		return basic, hasBasic
	case hasBasic && basic != apiKey:
		return "", false
	default:
		return apiKey, true
	}
}

// withNugetAuth requires a token per nugetAuthToken. The client sends
// credentials only after a challenge, so 401s carry one.
func withNugetAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, nugetAuthToken, basicChallenge)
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

		rewritten, ok := rewriteOrFail(c, "nuget", body, func(b []byte) ([]byte, error) {
			return rewriteNugetServiceIndex(b, c, deps.NuGetPublish != nil)
		})
		if !ok {
			return
		}

		c.Data(http.StatusOK, "application/json", rewritten)
	}
}

// rewriteNugetServiceIndex points PackageBaseAddress (and PackagePublish,
// when publishing is wired in) at kurra and drops the other publish
// resources. A body without a resources array is an error.
func rewriteNugetServiceIndex(body []byte, c *gin.Context, publish bool) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	resources, ok := doc["resources"].([]any)
	if !ok {
		return nil, errors.New("invalid upstream service index: no resources array")
	}
	base := SelfBaseURL(c) + "/nuget/v3-flatcontainer/"
	// dotnet sends the kurra token to whatever push @id is
	// advertised (UP-NUGET-02): PackagePublish points at
	// kurra when publishing is wired in, and is dropped
	// otherwise; kurra never accepts symbol pushes.
	pushBase := SelfBaseURL(c) + "/nuget/v3/push"
	kept := resources[:0]
	for _, res := range resources {
		entry, ok := res.(map[string]any)
		if !ok {
			kept = append(kept, res)
			continue
		}
		t, _ := entry["@type"].(string)
		switch {
		case strings.HasPrefix(t, "PackageBaseAddress/"):
			entry["@id"] = base
		case strings.HasPrefix(t, "PackagePublish/"):
			if !publish {
				continue
			}
			entry["@id"] = pushBase
		case strings.HasPrefix(t, "SymbolPackagePublish/"):
			continue
		case strings.HasPrefix(t, "RepositorySignatures/"):
			// nuget.org's declaration that all packages are repository
			// signed: .NET fails restore of any other package (NU3004).
			continue
		}
		kept = append(kept, entry)
	}
	doc["resources"] = kept
	return json.Marshal(doc)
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
