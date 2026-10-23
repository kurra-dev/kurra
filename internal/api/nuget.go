package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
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
	// Writes need nuget:publish (unlist and relist: nuget:delete), checked in
	// the handler so a refused attempt is audited with the package it named;
	// the hosted-registry license is checked per push there too.
	g := engine.Group("/nuget/:slug",
		withNugetAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, ecosystem.NuGet, "slug", asText, WithHandlerWritePermissions()),
		TenantRateLimit(deps))
	// The documents are read-only: any write method on them is a 405 that
	// names what is allowed, and is audited on a hosted registry.
	unsupported := nugetUnsupportedHandler(deps)
	read := func(path string, h gin.HandlerFunc) {
		g.GET(path, h)
		g.HEAD(path, h)
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			g.Handle(method, path, unsupported)
		}
	}
	m := newNugetMirror(deps)
	read("/v3/index.json", nugetIndexHandler(deps, m))
	// :version/:filename registered before the static index.json sibling
	// below — gin's route tree only resolves a static-vs-param conflict
	// under the same parent correctly when the param route is inserted
	// first (verified empirically; reversed order 404s the param route).
	read("/v3-flatcontainer/:id/:version/:filename", nugetPackageHandler(deps, m))
	read("/v3-flatcontainer/:id/index.json", nugetVersionsHandler(deps, m))
	read("/v3/registration/:id/*rest", nugetRegistrationHandler(deps, m, false))
	read("/v3/registration-semver2/:id/*rest", nugetRegistrationHandler(deps, m, true))
	read("/v3/search", nugetSearchHandler(deps, m))
	read("/v3/autocomplete", nugetAutocompleteHandler(deps, m))

	// NuGet.Client appends a "/" to the push URL; both spellings are served
	// so the request is never redirected (a redirect makes the client send
	// the body twice).
	push := nugetWriteHandler(deps, rbac.PermissionNuGetPublish, func(h NuGetHosted, c *gin.Context) { h.HandlePush(c) })
	g.PUT("/v3/push", push)
	g.PUT("/v3/push/", push)
	g.DELETE("/v3/push/:id/:version", nugetWriteHandler(deps, rbac.PermissionNuGetDelete, func(h NuGetHosted, c *gin.Context) { h.HandleDelete(c) }))
	g.POST("/v3/push/:id/:version", nugetWriteHandler(deps, rbac.PermissionNuGetDelete, func(h NuGetHosted, c *gin.Context) { h.HandleRelist(c) }))
	// The push resource takes a PUT; the id and version forms take a DELETE
	// or POST.
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		g.Handle(method, "/v3/push", unsupported)
		g.Handle(method, "/v3/push/", unsupported)
	}
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		g.Handle(method, "/v3/push/:id/:version", unsupported)
	}
}

// nugetUnsupportedHandler answers a method a route does not have with a 405
// and an Allow header, changing nothing. A hosted registry audits the
// attempt; a mirror takes no writes at all.
func nugetUnsupportedHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)
		if reg.Kind == registries.KindHosted && deps.NuGetHosted != nil {
			deps.NuGetHosted.ServeUnsupported(c, reg)
			return
		}
		c.Header("Allow", "GET, HEAD")
		c.String(http.StatusMethodNotAllowed, "this route is read-only")
	}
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
// registry's handler, which checks the permission itself. A mirror takes no
// writes: nothing is audited for it, but perm still decides between 403 and
// 405.
func nugetWriteHandler(deps Deps, perm rbac.Permission, pick func(NuGetHosted, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if RegistryFrom(c).Kind != registries.KindHosted || deps.NuGetHosted == nil {
			if !HasPermission(PrincipalFrom(c), perm) {
				c.String(http.StatusForbidden, "this token lacks the "+string(perm)+" permission")
				return
			}
			c.Header("Allow", "GET, HEAD")
			c.String(http.StatusMethodNotAllowed, "this registry is a mirror and cannot be published to")
			return
		}
		pick(deps.NuGetHosted, c)
	}
}

// nugetIndexHandler serves the registry's v3 service index. A hosted
// registry generates it; a mirror lists what its upstream's service index
// offers that kurra serves (see nugetMirror.serveIndex). The service index is
// one document with no package identity, so no reputation check or deny
// check applies to it.
//
// @Summary		NuGet v3 service index
// @Description	The registry's v3 service index. A hosted registry's resources are all
// @Description	under its own prefix (publish, flat container, registration, search and
// @Description	autocomplete) and it never advertises RepositorySignatures, which would make
// @Description	.NET refuse every package that is not repository-signed. A mirror reads its
// @Description	upstream's service index (upstream_url is the URL of that document, for
// @Description	example https://api.nuget.org/v3/index.json) and lists the flat container,
// @Description	registration, search and autocomplete resources the upstream has, all under
// @Description	the registry's own prefix. Publish, symbol publish, repository signature,
// @Description	catalog, vulnerability and every other resource are left out. The document is
// @Description	read live with the registry's credential, served stale when the upstream is
// @Description	down, and is a 502 when it is not a service index. Every URL is built on the
// @Description	configured base URL.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Success		200	{object}	object	"NuGet v3 service index JSON document"
// @Failure		404	{string}	string	"unknown registry"
// @Failure		502	{string}	string	"upstream unavailable, or its credential could not be resolved"
// @Router			/nuget/{slug}/v3/index.json [get]
func nugetIndexHandler(deps Deps, m *nugetMirror) gin.HandlerFunc {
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
		m.serveIndex(c, reg, publicURL)
	}
}

// nugetVersionsHandler serves the flat-container version list of the resolved
// registry. A hosted registry answers from the packages pushed to it (a miss
// is a 404, never a fetch from upstream); a mirror proxies the upstream's list
// (see nugetMirror.serveVersions). Contains no URLs to rewrite.
//
// @Summary		NuGet package version list
// @Description	The flat-container version list for id (compared lowercase). A hosted
// @Description	registry lists every version it has, listed or not, as canonical lowercase
// @Description	versions in NuGet order, and answers 404 for an id it does not have. A mirror
// @Description	live-proxies the upstream's with the registry's credential, served stale when
// @Description	the upstream is down. An id that a hosted registry of the organisation
// @Description	reserves, or the tenant has ever published to one, is a 404 whatever the
// @Description	upstream has, also when a copy is cached: NuGet clients treat only a 404 as
// @Description	"not in this source" and fail the restore on any other status.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			id		path	string	true	"Package ID"
// @Success		200	{object}	object	"NuGet flat-container version list JSON document"
// @Failure		404	{string}	string	"unknown registry or package, or id reserved by a hosted registry"
// @Failure		502	{string}	string	"upstream unavailable, or its credential could not be resolved"
// @Router			/nuget/{slug}/v3-flatcontainer/{id}/index.json [get]
func nugetVersionsHandler(deps Deps, m *nugetMirror) gin.HandlerFunc {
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
		m.serveVersions(c, RegistryFrom(c), id)
	}
}

// nugetPackageHandler serves a .nupkg or .nuspec file of the resolved
// registry. NuGet requires flat-container ids to be lowercase.
//
// @Summary		Fetch a NuGet package
// @Description	A hosted registry serves the .nupkg pushed to it, or its .nuspec as the XML it
// @Description	was pushed with; the version may be spelled any way NuGet reads as that
// @Description	version, and an unlisted version is served like any other. A mirror does a
// @Description	cache-through fetch of an immutable .nupkg or .nuspec from the flat container
// @Description	its upstream's service index names (the registry's credential is sent to the
// @Description	service index's own host only), caching it under the registry. The id and
// @Description	version are lowercased and the file name must be {id}.{version}.nupkg or
// @Description	{id}.nuspec, else 404. A package the upstream does not have is a 404, as on
// @Description	nuget.org, and an id that a hosted registry of the organisation reserves, or
// @Description	the tenant has ever published to one, is a 404 whatever the upstream or the
// @Description	cache holds.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug		path	string	true	"Registry slug"
// @Param			id			path	string	true	"Package ID"
// @Param			version		path	string	true	"Package version"
// @Param			filename	path	string	true	"File name"
// @Success		200	{file}		binary
// @Failure		404	{string}	string	"unknown registry, package or file, or id reserved by a hosted registry"
// @Failure		502	{string}	string	"upstream or storage unavailable, or the upstream credential could not be resolved"
// @Router			/nuget/{slug}/v3-flatcontainer/{id}/{version}/{filename} [get]
func nugetPackageHandler(deps Deps, m *nugetMirror) gin.HandlerFunc {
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
		m.servePackage(c, RegistryFrom(c), id, version, filename)
	}
}

// nugetRegistrationHandler serves the registration hive: rest is
// "/index.json", "/page/{lower}/{upper}.json" or "/{version}.json". A mirror
// proxies its upstream's hive with every URL rewritten to the registry (see
// nugetMirror.serveRegistration).
//
// @Summary		NuGet registration
// @Description	A hosted registry's registration index for id, the pages it points to and the
// @Description	leaf of one version. Below 128 versions the index holds every version inline;
// @Description	from 128 it holds pages of 64 that the client fetches. Each entry's
// @Description	catalogEntry carries the package's nuspec metadata, its dependency groups,
// @Description	whether it is listed and where its .nupkg is. The plain hive leaves out SemVer
// @Description	2.0.0 packages; the registration-semver2 hive has them all. A mirror serves
// @Description	its upstream's hive of the same kind, live with the registry's credential and
// @Description	served stale when the upstream is down, with the page, leaf, registration and
// @Description	packageContent URLs rewritten to the registry; listed, published, deprecation
// @Description	and vulnerability data are kept as the upstream has them, and the catalog URLs
// @Description	of a catalogEntry are left as they are because the catalog is not proxied. A
// @Description	hive the upstream does not offer, and an id that a hosted registry reserves or
// @Description	the tenant has ever published to one, are a 404.
// @Tags			nuget
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			id		path	string	true	"Package ID"
// @Param			rest	path	string	true	"index.json, page/{lower}/{upper}.json or {version}.json"
// @Success		200	{object}	object	"registration document"
// @Failure		404	{string}	string	"unknown registry, package, page or version, or id reserved by a hosted registry"
// @Failure		502	{string}	string	"upstream unavailable, or its credential could not be resolved"
// @Router			/nuget/{slug}/v3/registration/{id}/{rest} [get]
func nugetRegistrationHandler(deps Deps, m *nugetMirror, semver2 bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		hosted, ok := nugetHostedFor(c, deps)
		if !ok {
			return
		}
		reg := RegistryFrom(c)
		publicURL := RegistryPublicURL(c, deps.BaseURL, reg)
		id := c.Param("id")
		rest := strings.TrimPrefix(c.Param("rest"), "/")
		if !hosted {
			m.serveRegistration(c, reg, publicURL, semver2, id, rest)
			return
		}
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

// nugetSearchHandler serves the search service of the resolved registry.
//
// @Summary		NuGet search
// @Description	Searches a hosted registry's listed packages. q is split on whitespace and
// @Description	every word must occur in a package's id, or in the title or tags of one of
// @Description	its versions; an empty q returns every package. skip is at most 3000 and take
// @Description	at most 1000 (default 20). prerelease=true includes prerelease versions;
// @Description	semVerLevel=2.0.0 includes SemVer 2.0.0 packages; packageType filters by
// @Description	package type. An unlisted version never appears, and neither does a package
// @Description	with only unlisted versions. A mirror forwards these parameters (and no
// @Description	others) to its upstream's search service with the registry's credential,
// @Description	rewrites the registration URLs of the result to the registry and drops the
// @Description	rows of ids that a hosted registry of the organisation reserves or the tenant
// @Description	has ever published to one. Results are not cached. A mirror whose upstream has
// @Description	no search service answers 404.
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
// @Failure		400	{string}	string	"a mirror: skip or take is not a non-negative integer, or prerelease is not a boolean"
// @Failure		404	{string}	string	"unknown registry, or a mirror whose upstream has no search service"
// @Failure		502	{string}	string	"upstream unavailable, or its credential could not be resolved"
// @Router			/nuget/{slug}/v3/search [get]
func nugetSearchHandler(deps Deps, m *nugetMirror) gin.HandlerFunc {
	return func(c *gin.Context) {
		hosted, ok := nugetHostedFor(c, deps)
		if !ok {
			return
		}
		reg := RegistryFrom(c)
		publicURL := RegistryPublicURL(c, deps.BaseURL, reg)
		if !hosted {
			m.serveSearch(c, reg, publicURL, false)
			return
		}
		deps.NuGetHosted.ServeSearch(c, reg, publicURL)
	}
}

// nugetAutocompleteHandler serves the autocomplete service of the resolved
// registry.
//
// @Summary		NuGet autocomplete
// @Description	With id, the listed versions of that package; otherwise the ids of the
// @Description	packages matching q, as search matches them. skip, take, prerelease and
// @Description	semVerLevel work as in search. A package with only unlisted versions does
// @Description	not appear. A mirror forwards these parameters to its upstream's autocomplete
// @Description	service like search does, drops the ids it refuses from a list of ids, and
// @Description	lists no versions for a refused id.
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
// @Failure		400	{string}	string	"a mirror: a parameter is not what the protocol defines"
// @Failure		404	{string}	string	"unknown registry, or a mirror whose upstream has no autocomplete service"
// @Failure		502	{string}	string	"upstream unavailable, or its credential could not be resolved"
// @Router			/nuget/{slug}/v3/autocomplete [get]
func nugetAutocompleteHandler(deps Deps, m *nugetMirror) gin.HandlerFunc {
	return func(c *gin.Context) {
		hosted, ok := nugetHostedFor(c, deps)
		if !ok {
			return
		}
		reg := RegistryFrom(c)
		if !hosted {
			m.serveSearch(c, reg, RegistryPublicURL(c, deps.BaseURL, reg), true)
			return
		}
		deps.NuGetHosted.ServeAutocomplete(c, reg)
	}
}
