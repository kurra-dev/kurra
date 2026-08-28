package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/registry"
	ociregistry "github.com/therealgambo/cachegate/internal/registry/oci"
	"github.com/therealgambo/cachegate/internal/upstream"
)

// withOCIAuth requires a bearer token — the only scheme cachegate's own
// clients (whatever verifies against auth.TokenStore) are asked to send.
//
// This is NOT the OCI distribution-spec auth flow. Real docker/helm CLIs
// expect a 401 challenge (WWW-Authenticate: Bearer realm="...",
// service="...",scope="...") on an unauthenticated request, then fetch a
// short-lived token from realm and retry with it. Implementing that would
// mean cachegate running its own token-issuing endpoint, which is out of
// scope for this pass — see tests/docker/README.md and tests/helm/README.md
// for what this gap means in practice, and internal/registry/oci's Fetch
// doc comment for the upstream side of the same limitation.
func withOCIAuth(tokens auth.TokenStore) gin.HandlerFunc {
	return withToken(tokens, bearerToken)
}

// ociAcceptManifests mirrors internal/registry/oci's manifest Accept list,
// for the live-proxied (tag-addressed) manifest path this file owns.
const ociAcceptManifests = "application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, */*"

// upstreamCacheTTL bounds how stale a hostname→upstream lookup can be —
// short enough that a newly created/deleted upstream (internal/api's admin
// endpoints) takes effect quickly, long enough to spare a DB round trip on
// every OCI request. Not a full invalidation design; that isn't needed yet.
const upstreamCacheTTL = 30 * time.Second

// upstreamCache is a short-TTL read-through cache over upstream.Store.
type upstreamCache struct {
	store upstream.Store

	mu      sync.Mutex
	entries map[string]cachedUpstream
}

type cachedUpstream struct {
	upstream  upstream.Upstream
	found     bool
	expiresAt time.Time
}

func newUpstreamCache(store upstream.Store) *upstreamCache {
	return &upstreamCache{store: store, entries: make(map[string]cachedUpstream)}
}

func (c *upstreamCache) get(ctx context.Context, hostname string) (upstream.Upstream, bool) {
	c.mu.Lock()
	entry, ok := c.entries[hostname]
	c.mu.Unlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry.upstream, entry.found
	}

	up, err := c.store.GetUpstreamByHostname(ctx, hostname)
	found := err == nil
	if err != nil && !errors.Is(err, upstream.ErrNotFound) {
		slog.ErrorContext(ctx, "upstream lookup failed", "hostname", hostname, "err", err)
	}

	c.mu.Lock()
	c.entries[hostname] = cachedUpstream{upstream: up, found: found, expiresAt: time.Now().Add(upstreamCacheTTL)}
	c.mu.Unlock()

	return up, found
}

// NewHostRouter wraps fallback with hostname-dispatched OCI mirror
// routing: a request whose Host header matches a tenant-configured
// upstream.Store hostname is served the OCI distribution-spec API for
// that tenant's upstream directly; anything else falls through to
// fallback untouched. One listener, same TLS cert as everything else —
// real docker/helm clients only ever address "<host>/v2/..." literally,
// with no concept of a path prefix before "/v2/", so each tenant's
// configured upstream needs its own hostname rather than a route on the
// shared engine. See the architecture doc for why this replaced the
// earlier port-per-mirror design.
func NewHostRouter(deps Deps, fallback http.Handler) http.Handler {
	cache := newUpstreamCache(deps.Upstreams)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}

		up, ok := cache.get(r.Context(), host)
		if !ok {
			fallback.ServeHTTP(w, r)
			return
		}

		ociEngine(deps, up).ServeHTTP(w, r)
	})
}

// ociEngine builds a throwaway gin engine serving exactly one resolved
// upstream's OCI mirror route. Built fresh per request because the
// resolved upstream (and therefore the handler closure) varies by Host,
// unlike every route on the main engine, which is fixed at startup — gin
// has no public API for handing an already-built *gin.Context a handler
// chain directly, so routing it through a real (if disposable) engine is
// the straightforward way to get gin's normal request lifecycle, header
// flush included, without duplicating that plumbing here.
func ociEngine(deps Deps, up upstream.Upstream) *gin.Engine {
	engine := gin.New()
	engine.Use(requestLogger(), gin.Recovery())
	engine.Any("/*rest", withOCIAuth(deps.Tokens), tenantRateLimit(deps), ociMirrorHandler(up.ID, up.Ecosystem, up.UpstreamHost, deps))
	return engine
}

// ociAdapterFactory constructs the registry.Adapter used for the cached
// (digest-addressed) path. A package-level var so tests can substitute a
// fake without a network dependency — see oci_test.go.
var ociAdapterFactory = func(ecosystem, upstreamHost string) registry.Adapter {
	return ociregistry.New(ecosystem, upstreamHost)
}

func ociMirrorHandler(upstreamID, ecosystem, upstreamHost string, deps Deps) gin.HandlerFunc {
	base := "https://" + upstreamHost
	adapter := ociAdapterFactory(ecosystem, upstreamHost)

	return func(c *gin.Context) {
		if c.Request.Method != http.MethodGet || !strings.HasPrefix(c.Request.URL.Path, "/v2/") {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		path := strings.TrimPrefix(c.Request.URL.Path, "/v2/")

		parsed, ok := ociParsePath(path)
		if !ok {
			c.String(http.StatusNotFound, "unrecognized OCI distribution path")
			return
		}

		switch parsed.kind {
		case ociKindProbe:
			// Live, uncached — just a reachability/version check.
			ociProxyGet(c, base, "", "")

		case ociKindTags:
			// Mutable — the tag set changes over time, so never cached.
			ociProxyGet(c, base, parsed.repo+"/tags/list", "")

		case ociKindManifests:
			if ociIsDigest(parsed.ref) {
				// Digest-addressed manifests are immutable by construction
				// (the digest is a hash of the content), so they're safe to
				// cache like any blob. Manifests reference their blobs by
				// bare digest, not by absolute URL, so nothing in the body
				// needs rewriting to route back through cachegate the way
				// npm's tarball URLs do.
				serveArtifactWithAdapter(c, deps, registry.Artifact{
					Ecosystem:  ecosystem,
					Name:       parsed.repo,
					Path:       "manifests/" + parsed.ref,
					UpstreamID: upstreamID,
				}, adapter)
				return
			}
			// Tag-addressed manifests are mutable (a tag can be
			// repointed), so live-proxy uncached rather than cache.
			ociProxyGet(c, base, parsed.repo+"/manifests/"+parsed.ref, ociAcceptManifests)

		case ociKindBlobs:
			// Blobs are always digest-addressed and therefore immutable.
			serveArtifactWithAdapter(c, deps, registry.Artifact{
				Ecosystem:  ecosystem,
				Name:       parsed.repo,
				Path:       "blobs/" + parsed.ref,
				UpstreamID: upstreamID,
			}, adapter)
		}
	}
}

// ociKind is which distribution-spec endpoint a parsed request path hit.
type ociKind int

const (
	ociKindProbe ociKind = iota
	ociKindManifests
	ociKindBlobs
	ociKindTags
)

// ociParsedPath is a request path split into its distribution-spec parts.
type ociParsedPath struct {
	kind ociKind
	repo string // may itself contain slashes
	ref  string // tag or digest; empty for probe/tags
}

// ociParsePath parses the portion of an OCI request path after "/v2/".
// path never has a leading slash. Repo names can contain slashes, so this
// looks for the rightmost "/manifests/" or "/blobs/" separator rather than
// splitting on the first slash.
func ociParsePath(path string) (ociParsedPath, bool) {
	if path == "" {
		return ociParsedPath{kind: ociKindProbe}, true
	}
	if repo, ref, ok := ociCutLastSegment(path, "/manifests/"); ok && repo != "" && ref != "" {
		return ociParsedPath{kind: ociKindManifests, repo: repo, ref: ref}, true
	}
	if repo, ref, ok := ociCutLastSegment(path, "/blobs/"); ok && repo != "" && ref != "" {
		return ociParsedPath{kind: ociKindBlobs, repo: repo, ref: ref}, true
	}
	if repo, ok := strings.CutSuffix(path, "/tags/list"); ok && repo != "" {
		return ociParsedPath{kind: ociKindTags, repo: repo}, true
	}
	return ociParsedPath{}, false
}

// ociCutLastSegment splits path on the last occurrence of sep.
func ociCutLastSegment(path, sep string) (before, after string, ok bool) {
	idx := strings.LastIndex(path, sep)
	if idx == -1 {
		return "", "", false
	}
	return path[:idx], path[idx+len(sep):], true
}

// ociIsDigest reports whether ref is a content digest ("sha256:<hex>")
// rather than a tag. The distribution spec's tag grammar
// ([a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}) excludes ':', while every digest
// algorithm is written "<algorithm>:<hex>", so this is unambiguous.
func ociIsDigest(ref string) bool {
	return strings.Contains(ref, ":")
}

// ociProxyGet live-proxies a single GET to base ("<scheme>://<host>"),
// uncached. path is the portion after "/v2/" (empty for the version
// probe). accept, if non-empty, sets the Accept header — used for
// manifest requests.
func ociProxyGet(c *gin.Context, base, path, accept string) {
	url := fmt.Sprintf("%s/v2/%s", base, path)

	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, url, nil)
	if err != nil {
		c.String(http.StatusInternalServerError, "bad upstream request")
		return
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer resp.Body.Close()

	// No body rewriting needed here — see the manifests case above.
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		c.Header("Content-Type", ct)
	}
	if digest := resp.Header.Get("Docker-Content-Digest"); digest != "" {
		c.Header("Docker-Content-Digest", digest)
	}
	if wa := resp.Header.Get("WWW-Authenticate"); wa != "" {
		c.Header("WWW-Authenticate", wa)
	}
	c.AbortWithStatus(resp.StatusCode)
	io.Copy(c.Writer, resp.Body)
}
