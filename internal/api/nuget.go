package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// nugetAuthToken accepts Bearer, then Basic (password = token, sent after
// a challenge), and on write methods X-NuGet-ApiKey (push). When the API
// key and Basic are both present they must be the same token, else no
// token is returned — no silent pick.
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

// registerNuGetRoutes mounts the NuGet v3 protocol under /nuget/<slug>/:
// every request is authenticated, then resolved to one of the tenant's NuGet
// registries (404 for an unknown or removed slug), then served by that
// registry's kind. Errors are plain text, which the nuget and dotnet clients
// print. Nothing is registered without Deps.RegistryResolver.
func registerNuGetRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil {
		return
	}
	asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
	// Writes need the nuget:publish permission, checked by ResolveRegistry;
	// the hosted-registry license is checked per push in the handler.
	g := engine.Group("/nuget/:slug",
		withNugetAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, registries.NuGet, "slug", asText),
		TenantRateLimit(deps))
	read := func(path string, h gin.HandlerFunc) {
		g.GET(path, h)
		g.HEAD(path, h)
	}
	read("/v3/index.json", nugetIndexHandler(deps))
	// :version/:filename registered before the static index.json sibling
	// below — gin's route tree only resolves a static-vs-param conflict
	// under the same parent correctly when the param route is inserted
	// first (verified empirically; reversed order 404s the param route).
	read("/v3-flatcontainer/:id/:version/:filename", nugetPackageHandler(deps))
	read("/v3-flatcontainer/:id/index.json", nugetVersionsHandler(deps))
	read("/v3/registration/:id/*rest", nugetRegistrationHandler(deps, false))
	read("/v3/registration-semver2/:id/*rest", nugetRegistrationHandler(deps, true))
	read("/v3/search", nugetSearchHandler(deps))
	read("/v3/autocomplete", nugetAutocompleteHandler(deps))

	// NuGet.Client appends a "/" to the push URL; both spellings are served
	// so the request is never redirected (a redirect makes the client send
	// the body twice).
	push := nugetWriteHandler(deps, func(h NuGetHosted, c *gin.Context) { h.HandlePush(c) })
	g.PUT("/v3/push", push)
	g.PUT("/v3/push/", push)
	g.DELETE("/v3/push/:id/:version", nugetWriteHandler(deps, func(h NuGetHosted, c *gin.Context) { h.HandleDelete(c) }))
	g.POST("/v3/push/:id/:version", nugetWriteHandler(deps, func(h NuGetHosted, c *gin.Context) { h.HandleRelist(c) }))
}

// nugetHostedFor reports whether the resolved registry is a hosted one this
// build can serve. For a hosted registry without a handler it has answered
// 404.
func nugetHostedFor(c *gin.Context, deps Deps) (hosted, ok bool) {
	if RegistryFrom(c).Kind != registries.KindHosted {
		return false, true
	}
	if deps.NuGetHosted == nil {
		c.String(http.StatusNotFound, "not found")
		return true, false
	}
	return true, true
}

// nugetWriteHandler dispatches a write (push, unlist, relist) to the hosted
// registry's handler. A mirror takes no writes: 405.
func nugetWriteHandler(deps Deps, pick func(NuGetHosted, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if RegistryFrom(c).Kind != registries.KindHosted || deps.NuGetHosted == nil {
			c.String(http.StatusMethodNotAllowed, "this registry is a mirror and cannot be published to")
			return
		}
		pick(deps.NuGetHosted, c)
	}
}

// nugetIndexHandler serves the registry's v3 service index. A hosted
// registry generates it; a mirror live-proxies api.nuget.org's through
// cache.Gateway.FetchMetadataLive — credentialed, rate-limited, and
// coalesced like every other ecosystem's metadata path — rewriting only the
// PackageBaseAddress resource to point at the registry. The service index is
// one fixed document with no package identity, so it is built as a
// registry.Artifact with an empty Name, the convention
// internal/registry/nuget.Adapter's FetchMetadata documents.
// checkReputationGate is deliberately not called here (unlike
// nugetVersionsHandler): there's no package name to check a verdict against.
//
// @Summary		NuGet v3 service index
// @Description	The registry's v3 service index. A hosted registry's resources are all
// @Description	under its own prefix (publish, flat container, registration, search and
// @Description	autocomplete) and it never advertises RepositorySignatures, which would make
// @Description	.NET refuse every package that is not repository-signed. A mirror live-proxies
// @Description	api.nuget.org's, with PackageBaseAddress rewritten to the registry's own
// @Description	flat-container route, and PackagePublish, SymbolPackagePublish and
// @Description	RepositorySignatures dropped. Every URL is built on the configured base URL.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Success		200	{object}	object	"NuGet v3 service index JSON document"
// @Failure		404	{string}	string	"unknown registry"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/nuget/{slug}/v3/index.json [get]
func nugetIndexHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		hosted, ok := nugetHostedFor(c, deps)
		if !ok {
			return
		}
		publicURL := RegistryPublicURL(c, deps.BaseURL, reg)
		if hosted {
			deps.NuGetHosted.ServeServiceIndex(c, reg, publicURL)
			return
		}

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
			return rewriteNugetServiceIndex(b, publicURL)
		})
		if !ok {
			return
		}

		c.Data(http.StatusOK, "application/json", rewritten)
	}
}

// rewriteNugetServiceIndex points PackageBaseAddress at the registry and
// drops the publish and signature resources: a mirror takes no pushes, and
// RepositorySignatures would make .NET fail restore of any package that is
// not repository-signed (NU3004). A body without a resources array is an
// error.
func rewriteNugetServiceIndex(body []byte, publicURL string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	resources, ok := doc["resources"].([]any)
	if !ok {
		return nil, errors.New("invalid upstream service index: no resources array")
	}
	base := publicURL + "/v3-flatcontainer/"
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
		case strings.HasPrefix(t, "PackagePublish/"),
			strings.HasPrefix(t, "SymbolPackagePublish/"),
			strings.HasPrefix(t, "RepositorySignatures/"):
			continue
		}
		kept = append(kept, entry)
	}
	doc["resources"] = kept
	return json.Marshal(doc)
}

// nugetVersionsHandler serves the flat-container version list of the resolved
// registry. A hosted registry answers from the packages pushed to it (a miss
// is a 404, never a fetch from upstream); a mirror proxies the list through
// cache.Gateway.FetchMetadataLive — credentialed, rate-limited against the
// same per-upstream budget as a .nupkg download, coalesced, and
// reputation-checked, same as every other ecosystem's metadata path.
// Contains no URLs to rewrite.
//
// @Summary		NuGet package version list
// @Description	The flat-container version list for id (compared lowercase). A hosted
// @Description	registry lists every version it has, listed or not, as canonical lowercase
// @Description	versions in NuGet order, and answers 404 for an id it does not have; a mirror
// @Description	live-proxies the upstream's.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			id		path	string	true	"Package ID"
// @Success		200	{object}	object	"NuGet flat-container version list JSON document"
// @Failure		404	{string}	string	"unknown registry or package"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/nuget/{slug}/v3-flatcontainer/{id}/index.json [get]
func nugetVersionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.ToLower(c.Param("id"))

		hosted, ok := nugetHostedFor(c, deps)
		if !ok {
			return
		}
		if hosted {
			deps.NuGetHosted.ServeVersions(c, RegistryFrom(c), id)
			return
		}

		principal := PrincipalFrom(c)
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

// nugetPackageHandler serves a .nupkg or .nuspec file of the resolved
// registry. NuGet requires flat-container ids to be lowercase.
//
// @Summary		Fetch a NuGet package
// @Description	A hosted registry serves the .nupkg pushed to it, or its .nuspec as the XML it
// @Description	was pushed with; the version may be spelled any way NuGet reads as that
// @Description	version, and an unlisted version is served like any other. A mirror does a
// @Description	cache-through fetch of an immutable .nupkg (or its .nuspec/checksum sibling)
// @Description	file.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug		path	string	true	"Registry slug"
// @Param			id			path	string	true	"Package ID"
// @Param			version		path	string	true	"Package version"
// @Param			filename	path	string	true	"File name"
// @Success		200	{file}		binary
// @Failure		404	{string}	string	"unknown registry, package or file"
// @Failure		502	{string}	string	"upstream or storage unavailable"
// @Router			/nuget/{slug}/v3-flatcontainer/{id}/{version}/{filename} [get]
func nugetPackageHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.ToLower(c.Param("id"))
		version := c.Param("version")
		filename := c.Param("filename")

		hosted, ok := nugetHostedFor(c, deps)
		if !ok {
			return
		}
		if hosted {
			deps.NuGetHosted.ServePackageFile(c, RegistryFrom(c), id, version, filename)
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

// nugetRegistrationHandler serves the registration hive: rest is
// "/index.json", "/page/{lower}/{upper}.json" or "/{version}.json". A mirror
// does not serve it, because its service index leaves registration at the
// upstream.
//
// @Summary		NuGet registration
// @Description	A hosted registry's registration index for id, the pages it points to and the
// @Description	leaf of one version. Below 128 versions the index holds every version inline;
// @Description	from 128 it holds pages of 64 that the client fetches. Each entry's
// @Description	catalogEntry carries the package's nuspec metadata, its dependency groups,
// @Description	whether it is listed and where its .nupkg is. The plain hive leaves out SemVer
// @Description	2.0.0 packages; the registration-semver2 hive has them all. A mirror answers
// @Description	404: its service index points clients at the upstream's registration.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			id		path	string	true	"Package ID"
// @Param			rest	path	string	true	"index.json, page/{lower}/{upper}.json or {version}.json"
// @Success		200	{object}	object	"registration document"
// @Failure		404	{string}	string	"unknown registry, package, page or version"
// @Router			/nuget/{slug}/v3/registration/{id}/{rest} [get]
func nugetRegistrationHandler(deps Deps, semver2 bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		hosted, ok := nugetHostedFor(c, deps)
		if !ok {
			return
		}
		if !hosted {
			c.String(http.StatusNotFound, "not found")
			return
		}
		reg := RegistryFrom(c)
		publicURL := RegistryPublicURL(c, deps.BaseURL, reg)
		id := c.Param("id")
		rest := strings.TrimPrefix(c.Param("rest"), "/")
		switch parts := strings.Split(rest, "/"); {
		case rest == "index.json":
			deps.NuGetHosted.ServeRegistrationIndex(c, reg, publicURL, semver2, id)
		case len(parts) == 3 && parts[0] == "page" && strings.HasSuffix(parts[2], ".json"):
			deps.NuGetHosted.ServeRegistrationPage(c, reg, publicURL, semver2, id, parts[1], strings.TrimSuffix(parts[2], ".json"))
		case len(parts) == 1 && strings.HasSuffix(rest, ".json"):
			deps.NuGetHosted.ServeRegistrationLeaf(c, reg, publicURL, semver2, id, strings.TrimSuffix(rest, ".json"))
		default:
			c.String(http.StatusNotFound, "not found")
		}
	}
}

// nugetSearchHandler serves the search service of a hosted registry.
//
// @Summary		NuGet search
// @Description	Searches a hosted registry's listed packages. q is split on whitespace and
// @Description	every word must occur in a package's id, or in the title or tags of one of
// @Description	its versions; an empty q returns every package. skip is at most 3000 and take
// @Description	at most 1000 (default 20). prerelease=true includes prerelease versions;
// @Description	semVerLevel=2.0.0 includes SemVer 2.0.0 packages; packageType filters by
// @Description	package type. An unlisted version never appears, and neither does a package
// @Description	with only unlisted versions. A mirror answers 404.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug		path	string	true	"Registry slug"
// @Param			q			query	string	false	"Search terms"
// @Param			skip		query	int		false	"Results to skip"
// @Param			take		query	int		false	"Results to return"
// @Param			prerelease	query	bool	false	"Include prerelease versions"
// @Param			semVerLevel	query	string	false	"2.0.0 to include SemVer 2.0.0 packages"
// @Param			packageType	query	string	false	"Package type"
// @Success		200	{object}	object	"search results"
// @Failure		404	{string}	string	"unknown registry"
// @Router			/nuget/{slug}/v3/search [get]
func nugetSearchHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		hosted, ok := nugetHostedFor(c, deps)
		if !ok {
			return
		}
		if !hosted {
			c.String(http.StatusNotFound, "not found")
			return
		}
		reg := RegistryFrom(c)
		deps.NuGetHosted.ServeSearch(c, reg, RegistryPublicURL(c, deps.BaseURL, reg))
	}
}

// nugetAutocompleteHandler serves the autocomplete service of a hosted
// registry.
//
// @Summary		NuGet autocomplete
// @Description	With id, the listed versions of that package; otherwise the ids of the
// @Description	packages matching q, as search matches them. skip, take, prerelease and
// @Description	semVerLevel work as in search. A package with only unlisted versions does
// @Description	not appear. A mirror answers 404.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug		path	string	true	"Registry slug"
// @Param			q			query	string	false	"Search terms"
// @Param			id			query	string	false	"Package ID, to list its versions"
// @Param			skip		query	int		false	"Results to skip"
// @Param			take		query	int		false	"Results to return"
// @Param			prerelease	query	bool	false	"Include prerelease versions"
// @Param			semVerLevel	query	string	false	"2.0.0 to include SemVer 2.0.0 packages"
// @Success		200	{object}	object	"autocomplete results"
// @Failure		404	{string}	string	"unknown registry"
// @Router			/nuget/{slug}/v3/autocomplete [get]
func nugetAutocompleteHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		hosted, ok := nugetHostedFor(c, deps)
		if !ok {
			return
		}
		if !hosted {
			c.String(http.StatusNotFound, "not found")
			return
		}
		deps.NuGetHosted.ServeAutocomplete(c, RegistryFrom(c))
	}
}
