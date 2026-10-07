package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	nugetreg "github.com/kurra-dev/kurra/internal/registry/nuget"
)

// nugetDiscoveryTTL is how long the resources of an upstream's service index
// are reused before it is asked again.
const nugetDiscoveryTTL = 5 * time.Minute

// nugetDiscoveryMax bounds the number of upstreams remembered.
const nugetDiscoveryMax = 1024

// nugetSearchMaxTake and nugetSearchMaxSkip are the limits nuget.org itself
// applies to a search request.
const (
	nugetSearchMaxTake = 1000
	nugetSearchMaxSkip = 3000
)

// nugetMirror serves the NuGet registries of kind mirror. It remembers each
// upstream's discovered resources for a short time, so a restore does not
// read the service index once per package.
type nugetMirror struct {
	deps Deps

	mu        sync.Mutex
	discovery map[string]nugetDiscovered
}

type nugetDiscovered struct {
	res     nugetreg.Resources
	expires time.Time
}

func newNugetMirror(deps Deps) *nugetMirror {
	return &nugetMirror{deps: deps, discovery: map[string]nugetDiscovered{}}
}

func (m *nugetMirror) discoveryKey(tenantID string, reg registries.Registry) string {
	return tenantID + "\x00" + reg.ID + "\x00" + reg.UpstreamURL + "\x00" + reg.UpstreamCredentialID
}

func (m *nugetMirror) cachedResources(key string) (nugetreg.Resources, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.discovery[key]
	if !ok || time.Now().After(e.expires) {
		return nugetreg.Resources{}, false
	}
	return e.res, true
}

func (m *nugetMirror) rememberResources(key string, res nugetreg.Resources) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.discovery) >= nugetDiscoveryMax {
		clear(m.discovery)
	}
	m.discovery[key] = nugetDiscovered{res: res, expires: time.Now().Add(nugetDiscoveryTTL)}
}

// nugetMirrorArtifact is the artifact a mirror fetches through: scoped to the
// registry for the cache key and carrying the registry's own upstream
// credential.
func nugetMirrorArtifact(reg registries.Registry, name, version, path string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:            "nuget",
		Name:                 name,
		Version:              version,
		Path:                 path,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
	}
}

// adapter builds the adapter for reg's own upstream. The URL was validated
// when the registry was written and again at dial time by the upstream HTTP
// client.
func (m *nugetMirror) adapter(principal auth.Principal, reg registries.Registry) (*nugetreg.Adapter, bool) {
	if strings.TrimSpace(reg.UpstreamURL) == "" {
		return nil, false
	}
	a := nugetreg.NewForUpstream(reg.UpstreamURL, m.deps.UpstreamHTTPClient)
	a.Discover = func(ctx context.Context) (nugetreg.Resources, error) {
		return m.discover(ctx, principal, reg, a)
	}
	return a, true
}

// discover reads the resources of reg's upstream: from the remembered ones, or
// from its service index fetched through the gateway (credentialed,
// rate-limited, coalesced and served stale when the upstream is down).
func (m *nugetMirror) discover(ctx context.Context, principal auth.Principal, reg registries.Registry, adapter *nugetreg.Adapter) (nugetreg.Resources, error) {
	key := m.discoveryKey(principal.TenantID, reg)
	if res, ok := m.cachedResources(key); ok {
		return res, nil
	}
	res, err := m.deps.Gateway.FetchMetadataLiveStale(ctx, principal, nugetMirrorArtifact(reg, "", "", nugetreg.IndexPath), adapter)
	if err != nil {
		return nugetreg.Resources{}, err
	}
	if res.StatusCode != http.StatusOK {
		return nugetreg.Resources{}, fmt.Errorf("nuget: the upstream's service index answered %d", res.StatusCode)
	}
	resources, err := nugetreg.ParseServiceIndex(res.Body)
	if err != nil {
		return nugetreg.Resources{}, err
	}
	m.rememberResources(key, resources)
	return resources, nil
}

// resourcesOrFail is discover for a handler: on failure it has answered the
// client with a 502 and reports false.
func (m *nugetMirror) resourcesOrFail(c *gin.Context, principal auth.Principal, reg registries.Registry, adapter *nugetreg.Adapter) (nugetreg.Resources, bool) {
	res, err := m.discover(c.Request.Context(), principal, reg, adapter)
	if err != nil {
		nugetUpstreamFailed(c, principal, nugetMirrorArtifact(reg, "", "", nugetreg.IndexPath), err)
		return nugetreg.Resources{}, false
	}
	return res, true
}

// nugetUpstreamFailed answers a 502 for a failed upstream call: a credential
// that could not be resolved is told apart in the log, but not to the client.
func nugetUpstreamFailed(c *gin.Context, principal auth.Principal, art registry.Artifact, err error) {
	if errors.Is(err, cache.ErrCredentialUnavailable) {
		logCredentialUnavailable(c, art, err)
		c.String(http.StatusBadGateway, "upstream credential unavailable")
		return
	}
	slog.WarnContext(c.Request.Context(), "nuget upstream request failed", "path", art.Path, "tenant_id", principal.TenantID, "err", err)
	c.String(http.StatusBadGateway, "upstream unavailable")
}

// denied refuses (the denial's status, plain text) an id the organisation's
// hosted registries reserve or the tenant has ever hosted, and reports whether
// it did. It runs before any cache or upstream access, so a copy cached
// earlier, or a stale document, is not served either. NuGet clients treat only
// a 404 as "this source has no such package"; any other status fails the
// restore, so the status is a 404 (reservations.DeniedStatus). A failed lookup
// refuses with a 502. The reason does not say which registry or tenant
// reserved the id.
func (m *nugetMirror) denied(c *gin.Context, principal auth.Principal, reg registries.Registry, id string) bool {
	if m.deps.MirrorDenier == nil {
		return false
	}
	den, err := m.deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, registries.NuGet, id, reg.Addressing)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "nuget mirror deny lookup failed", "id", id, "err", err)
		c.String(http.StatusBadGateway, "could not check whether this package is reserved")
		return true
	}
	if den.Denied {
		c.String(den.Status, "package %q is reserved by a hosted registry and is not served by mirror registries", id)
		return true
	}
	return false
}

// denyPredicate returns a predicate for filtering a list of ids with one read
// of the reservations and the ever-hosted record where the denier offers it. A
// failed lookup is reported by the returned function once the predicate has
// been used.
func (m *nugetMirror) denyPredicate(ctx context.Context, principal auth.Principal, reg registries.Registry) (deny func(string) bool, lookupErr func() error, err error) {
	if m.deps.MirrorDenier == nil {
		return nil, func() error { return nil }, nil
	}
	if f, ok := m.deps.MirrorDenier.(mirrorDenyFilter); ok {
		d, err := f.MirrorDenyFilter(ctx, principal.TenantID, registries.NuGet, reg.Addressing)
		if d == nil || err != nil {
			return nil, func() error { return nil }, err
		}
		// Ids are case-insensitive; reservations are kept lowercase.
		return func(id string) bool { return d(strings.ToLower(id)) }, func() error { return nil }, nil
	}
	var first error
	deny = func(id string) bool {
		den, err := m.deps.MirrorDenier.MirrorDenied(ctx, principal.TenantID, registries.NuGet, strings.ToLower(id), reg.Addressing)
		if err != nil && first == nil {
			first = err
		}
		return den.Denied
	}
	return deny, func() error { return first }, nil
}

// metadata fetches a document through the gateway, served stale when the
// upstream is down. It reports whether res is a 200 to use; on anything else
// it has answered the client: a missing credential or an upstream failure is
// a 502, a 404 is a 404 (the id is not in this feed), and an upstream 401 or
// 403 is kurra's own credential being refused, so it is a 502 too and does not
// tell the client its own token is bad.
func (m *nugetMirror) metadata(c *gin.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (cache.MetadataResponse, bool) {
	res, err := m.deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, art, adapter)
	if err != nil {
		nugetUpstreamFailed(c, principal, art, err)
		return res, false
	}
	switch res.StatusCode {
	case http.StatusOK:
		return res, true
	case http.StatusNotFound:
		c.String(http.StatusNotFound, "not found")
	case http.StatusUnauthorized, http.StatusForbidden:
		slog.ErrorContext(c.Request.Context(), "nuget upstream refused the request",
			"path", art.Path, "tenant_id", principal.TenantID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream refused the request")
	default:
		slog.WarnContext(c.Request.Context(), "nuget upstream answered unexpectedly", "path", art.Path, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
	return res, false
}

// serveDoc writes a document with an ETag derived from its bytes, so a
// revalidation is a 304 when nothing changed. The upstream's own validators
// are not passed on: the body is not the upstream's when it was rewritten.
func (m *nugetMirror) serveDoc(c *gin.Context, res cache.MetadataResponse, body []byte) {
	setStaleHeaders(c, res)
	sum := sha256.Sum256(body)
	serveBuffered(c, "application/json", responseValidators{ETag: `"` + hex.EncodeToString(sum[:16]) + `"`}, body)
}

// prepare runs the checks every mirror read starts with.
func (m *nugetMirror) prepare(c *gin.Context, reg registries.Registry) (auth.Principal, *nugetreg.Adapter, bool) {
	principal := PrincipalFrom(c)
	adapter, ok := m.adapter(principal, reg)
	if !ok {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return principal, nil, false
	}
	return principal, adapter, true
}

// serveIndex serves the service index of the mirror: what the upstream's
// index offers that kurra serves, under the registry's own prefix. A document
// that is not a service index is a 502, never the upstream's body.
func (m *nugetMirror) serveIndex(c *gin.Context, reg registries.Registry, publicURL string) {
	principal, adapter, ok := m.prepare(c, reg)
	if !ok {
		return
	}
	art := nugetMirrorArtifact(reg, "", "", nugetreg.IndexPath)
	if !checkEcosystemEnabled(c, m.deps, principal, art) {
		return
	}
	res, ok := m.metadata(c, principal, art, adapter)
	if !ok {
		return
	}
	body, ok := rewriteOrFail(c, "nuget", res.Body, func(b []byte) ([]byte, error) {
		resources, err := nugetreg.ParseServiceIndex(b)
		if err != nil {
			return nil, err
		}
		m.rememberResources(m.discoveryKey(principal.TenantID, reg), resources)
		return nugetreg.ServiceIndex(resources, publicURL)
	})
	if !ok {
		return
	}
	m.serveDoc(c, res, body)
}

// serveVersions serves the flat-container version list of id from the upstream.
func (m *nugetMirror) serveVersions(c *gin.Context, reg registries.Registry, id string) {
	if !nugetreg.ValidID(id) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	principal, adapter, ok := m.prepare(c, reg)
	if !ok || m.denied(c, principal, reg, id) {
		return
	}
	art := nugetMirrorArtifact(reg, id, "", nugetreg.VersionsPath)
	if !checkEcosystemEnabled(c, m.deps, principal, art) || !checkReputationGate(c, m.deps, principal, art) {
		return
	}
	res, ok := m.metadata(c, principal, art, adapter)
	if !ok {
		return
	}
	body := res.Body
	if f := m.listingFilter(c, principal, reg, id, adapter); f.Active() {
		if out, changed, err := nugetreg.FilterVersionsByAge(body, f.Times, f.Hides); err != nil {
			slog.WarnContext(c.Request.Context(), "nuget version list not age-filtered", "id", id, "err", err)
		} else if changed {
			body = out
		}
	}
	m.serveDoc(c, res, body)
}

// listingFilter returns the filter hiding too-new and refused versions from
// id's listings, or nil when nothing is hidden.
func (m *nugetMirror) listingFilter(c *gin.Context, principal auth.Principal, reg registries.Registry, id string, adapter *nugetreg.Adapter) *listingFilter {
	art := nugetMirrorArtifact(reg, strings.ToLower(id), "", "")
	return newListingFilter(c.Request.Context(), m.deps, principal, art, adapter)
}

// servePackage serves the .nupkg or .nuspec of one version, cache-through.
// The file name must be the one the id and version give, so a denied id's
// package cannot be fetched under another id's path. A package the upstream
// does not have is a 404, as nuget.org answers.
func (m *nugetMirror) servePackage(c *gin.Context, reg registries.Registry, id, version, filename string) {
	version = strings.ToLower(version)
	if !nugetreg.ValidID(id) || !nugetreg.ValidVersion(version) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	switch strings.ToLower(filename) {
	case id + "." + version + ".nupkg":
		filename = id + "." + version + ".nupkg"
	case id + ".nuspec":
		filename = id + ".nuspec"
	default:
		c.String(http.StatusNotFound, "not found")
		return
	}
	principal, adapter, ok := m.prepare(c, reg)
	if !ok || m.denied(c, principal, reg, id) {
		return
	}
	art := nugetMirrorArtifact(reg, id, version, version+"/"+filename)
	art.StorageKey = registries.StoragePrefix(reg.ID) + art.CacheKey()
	if !checkEcosystemEnabled(c, m.deps, principal, art) || !checkReputationGate(c, m.deps, principal, art) {
		return
	}
	if c.Request.Method == http.MethodHead && writeHeadFromStat(c, m.deps, principal, art) {
		return
	}

	// .nupkg packages may redirect; .nuspec manifests always stream.
	class := registries.RouteMetadata
	if strings.HasSuffix(filename, ".nupkg") {
		class = registries.RouteArtifact
	}
	d, err := m.deps.Gateway.Deliver(c.Request.Context(), principal, art, adapter, deliverOptions(c, m.deps, principal, art, class, nil))
	if !handleFetchError(c, m.deps, art, err, http.StatusNotFound) {
		return
	}
	if d.Redirect != nil {
		writeRedirect(c, m.deps, principal, art, *d.Redirect, d.Hit)
		return
	}
	defer func() { _ = d.Body.Close() }()
	if c.Request.Method == http.MethodHead {
		writeHeadForStream(c, d.Body)
		return
	}
	streamFetched(c, m.deps, principal, art, d.Body, d.Hit)
}

// serveRegistration serves a registration index, page or leaf of id, rewritten
// to the registry's own URLs. rest is "index.json", "page/{lower}/{upper}.json"
// or "{version}.json". A hive the upstream does not offer is a 404.
func (m *nugetMirror) serveRegistration(c *gin.Context, reg registries.Registry, publicURL string, semver2 bool, id, rest string) {
	id = strings.ToLower(id)
	if !nugetreg.ValidID(id) || !nugetreg.ValidRegistrationRest(rest) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	principal, adapter, ok := m.prepare(c, reg)
	if !ok || m.denied(c, principal, reg, id) {
		return
	}
	dir := nugetreg.RegistrationDir
	if semver2 {
		dir = nugetreg.RegistrationSemVer2Dir
	}
	art := nugetMirrorArtifact(reg, id, "", dir+strings.ToLower(rest))
	if !checkEcosystemEnabled(c, m.deps, principal, art) || !checkReputationGate(c, m.deps, principal, art) {
		return
	}
	resources, ok := m.resourcesOrFail(c, principal, reg, adapter)
	if !ok {
		return
	}
	hive := resources.Registration
	if semver2 {
		hive = resources.RegistrationSemVer2
	}
	if hive == "" {
		c.String(http.StatusNotFound, "not found")
		return
	}
	res, ok := m.metadata(c, principal, art, adapter)
	if !ok {
		return
	}
	body, ok := rewriteOrFail(c, "nuget", res.Body, func(b []byte) ([]byte, error) {
		return nugetreg.RewriteRegistration(b, hive, resources.PackageBase, publicURL, semver2)
	})
	if !ok {
		return
	}
	// Leaf documents are not listings; the download gate covers them.
	if lr := strings.ToLower(rest); lr == "index.json" || strings.HasPrefix(lr, "page/") {
		if f := m.listingFilter(c, principal, reg, id, adapter); f.Active() {
			if out, changed, err := nugetreg.FilterRegistrationByAge(body, f.Hides); err != nil {
				slog.WarnContext(c.Request.Context(), "nuget registration not age-filtered", "id", id, "err", err)
			} else if changed {
				body = out
			}
		}
	}
	m.serveDoc(c, res, body)
}

// nugetSearchParams are the query parameters of search and autocomplete that
// are forwarded to the upstream.
var nugetSearchParams = []string{"q", "skip", "take", "prerelease", "semVerLevel", "packageType"}

// nugetQuery returns the allow-listed parameters of the request, for
// autocomplete with the package id parameter too. A value that is not what the
// protocol defines (skip and take are non-negative integers, prerelease is a
// boolean) is an error. take and skip are limited to what nuget.org allows.
func nugetQuery(query url.Values, autocomplete bool) (url.Values, error) {
	allowed := nugetSearchParams
	if autocomplete {
		allowed = append(append([]string(nil), allowed...), "id")
	}
	out := url.Values{}
	for _, k := range allowed {
		v := query.Get(k)
		if v == "" {
			continue
		}
		switch k {
		case "skip", "take":
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("%s must be a non-negative integer", k)
			}
			n = min(n, map[string]int{"skip": nugetSearchMaxSkip, "take": nugetSearchMaxTake}[k])
			v = strconv.Itoa(n)
		case "prerelease":
			if v != "true" && v != "false" {
				return nil, errors.New("prerelease must be true or false")
			}
		case "id":
			if !nugetreg.ValidID(v) {
				return nil, errors.New("id is not a package id")
			}
		}
		out.Set(k, v)
	}
	return out, nil
}

// serveSearch proxies the upstream's search service, or its autocomplete
// service. The upstream's search host gets the request with only the allowed
// parameters; registration URLs in the result are rewritten and rows for ids
// the mirror must refuse are dropped. Results are not cached.
func (m *nugetMirror) serveSearch(c *gin.Context, reg registries.Registry, publicURL string, autocomplete bool) {
	principal, adapter, ok := m.prepare(c, reg)
	if !ok {
		return
	}
	art := nugetMirrorArtifact(reg, "", "", "search")
	if !checkEcosystemEnabled(c, m.deps, principal, art) {
		return
	}
	params, err := nugetQuery(c.Request.URL.Query(), autocomplete)
	if err != nil {
		c.String(http.StatusBadRequest, "%s", err.Error())
		return
	}
	deny, lookupErr, err := m.denyPredicate(c.Request.Context(), principal, reg)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "nuget search deny lookup failed", "err", err)
		c.String(http.StatusBadGateway, "could not check whether packages are reserved")
		return
	}
	// A version lookup for a refused id lists nothing, without asking the
	// upstream.
	if id := params.Get("id"); autocomplete && id != "" && deny != nil {
		refused := deny(id)
		if err := lookupErr(); err != nil {
			slog.WarnContext(c.Request.Context(), "nuget search deny lookup failed", "err", err)
			c.String(http.StatusBadGateway, "could not check whether packages are reserved")
			return
		}
		if refused {
			c.Data(http.StatusOK, "application/json", []byte(`{"totalHits":0,"data":[]}`))
			return
		}
	}
	resources, ok := m.resourcesOrFail(c, principal, reg, adapter)
	if !ok {
		return
	}
	if (!autocomplete && resources.Search == "") || (autocomplete && resources.Autocomplete == "") {
		c.String(http.StatusNotFound, "not found")
		return
	}

	ctx := netguard.ContextWithOrgID(c.Request.Context(), principal.OrganizationID)
	ctx = registry.WithTenantID(ctx, principal.TenantID)
	searchAdapter := *adapter
	searchAdapter.RateHost = adapter.UpstreamHost() + " search"
	if err := m.deps.Gateway.WaitUpstream(ctx, principal, art, &searchAdapter); err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	cred, err := m.deps.Gateway.ResolveCredential(ctx, principal, art)
	if err != nil {
		nugetUpstreamFailed(c, principal, art, err)
		return
	}
	res, err := adapter.Search(ctx, autocomplete, params, cred)
	if err != nil {
		nugetUpstreamFailed(c, principal, art, err)
		return
	}
	if res.StatusCode != http.StatusOK {
		slog.WarnContext(c.Request.Context(), "nuget search answered unexpectedly", "tenant_id", principal.TenantID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}

	// The data of an autocomplete by id is versions: nothing to filter.
	if autocomplete && params.Get("id") != "" {
		deny = nil
	}
	body, ok := rewriteOrFail(c, "nuget", res.Body, func(b []byte) ([]byte, error) {
		if autocomplete {
			return nugetreg.RewriteAutocomplete(b, deny)
		}
		return nugetreg.RewriteSearch(b, resources, publicURL, deny)
	})
	if !ok {
		return
	}
	if err := lookupErr(); err != nil {
		slog.WarnContext(c.Request.Context(), "nuget search deny lookup failed", "err", err)
		c.String(http.StatusBadGateway, "could not check whether packages are reserved")
		return
	}
	c.Data(http.StatusOK, "application/json", body)
}
