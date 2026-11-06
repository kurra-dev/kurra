package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/homebrewpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	homebrewregistry "github.com/kurra-dev/kurra/internal/registry/homebrew"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
)

// homebrewChallenge is the WWW-Authenticate of a homebrew 401. brew sends its
// HOMEBREW_DOCKER_REGISTRY_TOKEN as a bearer token without a token exchange,
// so the challenge names no token endpoint.
const homebrewChallenge = `Bearer realm="kurra"`

// homebrewToken is the kurra token brew sends: HOMEBREW_DOCKER_REGISTRY_TOKEN
// as a bearer token, or a netrc entry's password as HTTP Basic.
func homebrewToken(r *http.Request) (string, bool) {
	if t, ok := bearerToken(r); ok {
		return t, true
	}
	return basicPasswordToken(r)
}

func withHomebrewAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withTokenChallenge(tokens, resolver, homebrewToken, homebrewChallenge)
}

// registerHomebrewRoutes mounts a homebrew mirror's OCI path under
// /homebrew/<slug>/v2/, what brew requests with HOMEBREW_ARTIFACT_DOMAIN set
// to https://<kurra>/homebrew/<slug>: every request is authenticated, then
// resolved to one of the tenant's homebrew registries (404 for an unknown or
// removed slug), then rate limited. Nothing is registered without
// Deps.RegistryResolver and Deps.HomebrewMap.
func registerHomebrewRoutes(engine *gin.Engine, deps Deps) {
	if deps.RegistryResolver == nil || deps.HomebrewMap == nil {
		return
	}
	asText := WithRegistryErrors(func(c *gin.Context, status int, _, message string) { c.String(status, message) })
	g := engine.Group("/homebrew/:slug",
		withHomebrewAuth(deps.Tokens, deps.PermissionResolver),
		ResolveRegistry(deps.RegistryResolver, ecosystem.Homebrew, "slug", asText),
		TenantRateLimit(deps))
	h := homebrewHandler(deps, newHomebrewIndexes(deps))
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		g.Handle(method, "/v2", h)
		g.Handle(method, "/v2/*path", h)
	}
}

// homebrewHandler serves what brew asks a bottle mirror for, and nothing
// else: a bottle by digest (blobs/sha256:<hex>), a bottle index by tag
// (manifests/<tag>), and the /v2/ probe. Only homebrew/core's repositories
// and the legacy portable Ruby one are served. A path of any other shape is a
// 404 before any lookup: digest-addressed manifests, tag lists and referrers
// would record OCI rows under the repository instead of the formula.
//
// @Summary		Homebrew bottle mirror (OCI distribution subset)
// @Tags			homebrew
// @Security		BearerAuth
// @Param			slug	path	string	true	"Registry slug"
// @Param			path	path	string	true	"<repository>/blobs/sha256:<hex> or <repository>/manifests/<tag>"
// @Success		200	{object}	object	"the bottle, or its index"
// @Failure		403	{string}	string	"refused by a control"
// @Failure		404	{string}	string	"unknown registry, route or repository"
// @Failure		503	{string}	string	"the bottle is not identified yet; retry"
// @Router			/homebrew/{slug}/v2/{path} [get]
// @Router			/homebrew/{slug}/v2/{path} [head]
func homebrewHandler(deps Deps, indexes *homebrewIndexes) gin.HandlerFunc {
	return func(c *gin.Context) {
		rest := strings.TrimPrefix(c.Param("path"), "/")
		if rest == "" {
			c.Header("Docker-Distribution-API-Version", "registry/2.0")
			c.JSON(http.StatusOK, gin.H{})
			return
		}
		parsed, ok := OCIParsePath(rest)
		if !ok || !homebrewRepositoryServed(parsed.Repo) || !OCIValidRepoName(parsed.Repo) {
			c.String(http.StatusNotFound, "unknown homebrew route")
			return
		}
		reg := RegistryFrom(c)
		switch {
		case parsed.Kind == OCIKindBlobs && ociDigestPattern.MatchString(parsed.Ref):
			serveHomebrewBottle(c, deps, reg, parsed.Repo, parsed.Ref)
		case parsed.Kind == OCIKindManifests && !OCIIsDigest(parsed.Ref) && OCIValidTag(parsed.Ref):
			indexes.serve(c, reg, parsed.Repo, parsed.Ref)
		default:
			c.String(http.StatusNotFound, "unknown homebrew route")
		}
	}
}

// homebrewRepositoryServed reports whether repo is one kurra serves bottles
// from.
func homebrewRepositoryServed(repo string) bool {
	return repo == homebrewpackage.LegacyPortableRubyRepository ||
		strings.HasPrefix(repo, homebrewpackage.CorePrefix) && len(repo) > len(homebrewpackage.CorePrefix)
}

// homebrewUpstream builds the OCI adapter for ghcr.io a homebrew adapter
// wraps. A package-level var so tests can point it at a fake registry.
var homebrewUpstream = func(deps Deps) *ociregistry.Adapter {
	a := ociregistry.New(homebrewregistry.Ecosystem, homebrewUpstreamHost)
	if deps.UpstreamHTTPClient != nil {
		a.Client = deps.UpstreamHTTPClient
	}
	return a
}

// homebrewUpstreamHost is the only upstream a homebrew registry reads.
const homebrewUpstreamHost = "ghcr.io"

// homebrewAdapter is the adapter for one request's repository.
func homebrewAdapter(deps Deps, repo string) *homebrewregistry.Adapter {
	return homebrewregistry.New(homebrewUpstream(deps), repo)
}

// homebrewBottleArtifact is the artifact a bottle is fetched, stored, gated
// and catalogued as: named by its formula and version, stored under a key
// without the version, so its bytes stay where they are whatever the map
// later learns about them.
func homebrewBottleArtifact(reg registries.Registry, row homebrewpackage.BottleRow) registry.Artifact {
	art := registry.Artifact{
		Ecosystem: homebrewregistry.Ecosystem, Name: row.Formula, Version: row.Version, Path: "blobs/" + row.Digest,
		UpstreamID: reg.ID, RegistryID: reg.ID, UpstreamCredentialID: reg.UpstreamCredentialID,
		ExpectedSHA256: ociExpectedSHA256(row.Digest), CatalogLicense: row.License,
	}
	unversioned := art
	unversioned.Version = ""
	art.StorageKey = reg.ID + "/" + unversioned.CacheKey()
	return art
}

// homebrewBottleWait is how long a bottle's lookup polls the map before
// answering 503: brew fetches a bottle's index before (brew 4) or alongside
// (brew 7) the bottle, and the index request, on any replica, adds its rows to
// the map before it answers.
var homebrewBottleWait = struct {
	steps []time.Duration
	total time.Duration
}{
	steps: []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond},
	total: 2 * time.Second,
}

// homebrewRetryAfter is the Retry-After of a bottle not identified yet. brew's
// curl retries it.
const homebrewRetryAfter = "2"

// lookupHomebrewBottle reads digest from the map, polling it for a while when
// it is missing. ok is false when it is still missing at the end.
func lookupHomebrewBottle(ctx context.Context, lookup homebrewpackage.Lookup, digest string) (homebrewpackage.BottleRow, bool, error) {
	deadline := time.Now().Add(homebrewBottleWait.total)
	for i := 0; ; i++ {
		row, ok, err := lookup.Bottle(ctx, digest)
		if err != nil || ok {
			return row, ok, err
		}
		wait := time.Until(deadline)
		if wait <= 0 {
			return homebrewpackage.BottleRow{}, false, nil
		}
		if i < len(homebrewBottleWait.steps) {
			wait = min(wait, homebrewBottleWait.steps[i])
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return homebrewpackage.BottleRow{}, false, ctx.Err()
		case <-t.C:
		}
	}
}

// serveHomebrewBottle serves the bottle with digest from repo. The map says
// which formula and version it is; one it does not know is a 503 after the
// wait, and one it knows from another repository is a 404, as ghcr.io answers.
func serveHomebrewBottle(c *gin.Context, deps Deps, reg registries.Registry, repo, digest string) {
	ctx := c.Request.Context()
	row, ok, err := lookupHomebrewBottle(ctx, deps.HomebrewMap, digest)
	switch {
	case errors.Is(err, homebrewpackage.ErrConflicted):
		slog.ErrorContext(ctx, "homebrew: refused a bottle digest with conflicting identities", "digest", digest, "repository", repo)
		writeRefusal(c, registry.Artifact{Ecosystem: homebrewregistry.Ecosystem}, http.StatusForbidden,
			"kurra refused this bottle: its digest is listed under two formulae")
		return
	case ctx.Err() != nil:
		return
	case err != nil:
		slog.WarnContext(ctx, "homebrew: bottle lookup failed", "digest", digest, "err", err)
		c.String(http.StatusBadGateway, "could not look the bottle up")
		return
	case !ok:
		c.Header("Retry-After", homebrewRetryAfter)
		c.String(http.StatusServiceUnavailable, "kurra has not identified this bottle yet; fetch its index first, then retry")
		return
	case row.Repository != repo:
		c.String(http.StatusNotFound, "blob unknown to this repository")
		return
	}
	serveBlob(c, deps, homebrewBottleArtifact(reg, row), homebrewAdapter(deps, repo), digest, nil)
}
