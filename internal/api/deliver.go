package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/usage"
)

// registryInContext is the registry the request resolved to, and false when
// none was resolved (an OCI upstream-mode host, or a handler test).
func registryInContext(c *gin.Context) (registries.Registry, bool) {
	v, ok := c.Get(registryContextKey)
	if !ok {
		return registries.Registry{}, false
	}
	reg, ok := v.(registries.Registry)
	return reg, ok
}

// wantsRedirect reports whether this request may be answered with a 307 to
// storage: a GET of a redirectable route class, on a registry whose effective
// delivery mode is redirect, from a client that isn't always streamed to. The
// store's ability to presign and the object's size are checked where the
// object is resolved.
func wantsRedirect(c *gin.Context, deps Deps, principal auth.Principal, class registries.RouteClass) bool {
	if c.Request.Method != http.MethodGet || class != registries.RouteArtifact {
		return false
	}
	reg, ok := registryInContext(c)
	if !ok {
		return false
	}
	return registries.RedirectsRequest(reg, tenantSettings(c.Request.Context(), deps, principal.TenantID), c.Request.UserAgent())
}

// tenantSettings is the tenant's effective settings, or nil when they can't
// be read (which inherits nothing).
func tenantSettings(ctx context.Context, deps Deps, tenantID string) map[string]any {
	if deps.Gateway == nil || deps.Gateway.Settings == nil {
		return nil
	}
	settings, err := deps.Gateway.Settings.EffectiveSettings(ctx, tenantID)
	if err != nil {
		return nil
	}
	return settings
}

// deliverOptions are the Gateway delivery options for a GET. One for a range
// is never served by tailing a fill.
func deliverOptions(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, class registries.RouteClass, mode *cache.FetchMode) cache.DeliverOptions {
	return cache.DeliverOptions{
		Mode:     mode,
		NoTail:   c.GetHeader("Range") != "",
		Redirect: wantsRedirect(c, deps, principal, class),
		MinBytes: deps.RedirectMinBytes,
		Presign: storage.PresignOptions{
			TTL:                 deps.PresignTTL,
			ResponseContentType: storage.ContentTypeFor(art.Path),
		},
	}
}

// writeRedirect answers d, a delivery with a Redirect, with a 307 to the
// presigned storage URL: no body, no caching of the redirect itself, and any
// reputation warning header already set stays on it. The bytes are metered as
// redirected, with the object's real size, and the host that signed the URL is
// logged (never the URL, which is a bearer credential).
func writeRedirect(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, d cache.Delivery) {
	p := *d.Redirect
	c.Header("Location", p.URL)
	c.Header("Cache-Control", "no-store")
	setArtifactCacheStatus(c, d.Hit)
	c.AbortWithStatus(http.StatusTemporaryRedirect)
	ctx, cancel := postResponseContext(c.Request.Context())
	defer cancel()
	slog.InfoContext(ctx, "artifact redirected to storage", "ecosystem", art.Ecosystem, "name", art.Name, "presign_host", p.Host, "size", p.Size)
	recordRedirectUsage(ctx, deps, principal.TenantID, art.Ecosystem, p.Size, d.Hit)
	recordHealthSuccess(c, deps, principal, art, d.Hit || d.HealthReported)
}

// recordRedirectUsage meters a redirected request: bytes_redirected where the
// usage store keeps it, else the request alone.
func recordRedirectUsage(ctx context.Context, deps Deps, tenantID, ecosystem string, size int64, hit bool) {
	if deps.Usage == nil {
		return
	}
	var err error
	if rr, ok := deps.Usage.(usage.RedirectRecorder); ok {
		err = rr.RecordRedirect(ctx, tenantID, ecosystem, max(size, 0), hit)
	} else {
		err = deps.Usage.RecordRequest(ctx, tenantID, ecosystem, 0, hit)
	}
	if err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// serveArtifactWithAdapter serves a mirror artifact through
// cache.Gateway.Deliver: governance first, then a stream, or a 307 to storage
// when the route class, the registry's delivery mode, the object and the
// store all allow it. A HEAD is answered by serveArtifactHead. Upstream
// statuses in relay are answered as themselves (see handleFetchError).
func serveArtifactWithAdapter(c *gin.Context, deps Deps, art registry.Artifact, adapter registry.Adapter, class registries.RouteClass, relay ...int) {
	serveArtifactWithMode(c, deps, art, adapter, class, nil, relay...)
}

// serveArtifactHead answers a HEAD with the headers the GET would send: from
// the stored object's metadata when it is cached; else, where the adapter can
// ask, from a HEAD to the upstream, fetching and storing nothing; else by
// fetching the file as the GET would, which also caches it.
func serveArtifactHead(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, mode *cache.FetchMode, relay ...int) {
	ctx := c.Request.Context()
	info, found, err := deps.Gateway.StatHitInfo(ctx, principal, art, adapter)
	if !handleFetchError(c, deps, art, err, relay...) {
		return
	}
	if found && info.Size >= 0 {
		setLastModified(c, info)
		c.Header("Accept-Ranges", "bytes")
		writeHeadOnly(c, info.Size, true)
		return
	}
	if !found {
		head, err := deps.Gateway.HeadUpstream(ctx, principal, art, adapter)
		if !errors.Is(err, cache.ErrHeadNeedsFetch) {
			if handleFetchError(c, deps, art, err, relay...) {
				writeHeadOnly(c, head.ContentLength, false)
			}
			return
		}
	}
	d, err := deps.Gateway.Deliver(ctx, principal, art, adapter, cache.DeliverOptions{Mode: mode, NoTail: true})
	if !handleFetchError(c, deps, art, err, relay...) {
		return
	}
	defer func() { _ = d.Body.Close() }()
	writeHeadForStream(c, d.Body)
}

// writeHeadOnly answers a HEAD with 200, the cache status and size (left out
// when negative, unknown).
func writeHeadOnly(c *gin.Context, size int64, hit bool) {
	setArtifactCacheStatus(c, hit)
	if size >= 0 {
		c.Header("Content-Length", strconv.FormatInt(size, 10))
	}
	c.Status(http.StatusOK)
	c.Writer.WriteHeaderNow()
}

// serveArtifactWithMode is serveArtifactWithAdapter with the fetch mode of a
// miss forced (nil uses the tenant's fetch_mode).
func serveArtifactWithMode(c *gin.Context, deps Deps, art registry.Artifact, adapter registry.Adapter, class registries.RouteClass, mode *cache.FetchMode, relay ...int) {
	principal := PrincipalFrom(c)
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}
	ctx := c.Request.Context()
	if c.Request.Method == http.MethodHead {
		serveArtifactHead(c, deps, principal, art, adapter, mode, relay...)
		return
	}
	opts := deliverOptions(c, deps, principal, art, class, mode)
	// A redirect hands the Range header to storage with the client; only a
	// stream is ranged here, so a client resuming a cut download gets the rest.
	var cr *cachedRange
	if !opts.Redirect && c.GetHeader("Range") != "" {
		var done bool
		if cr, done = cachedArtifactRange(c, deps, principal, art, adapter, relay...); done {
			return
		}
		if cr != nil {
			opts.Offset = cr.start
		}
	}
	d, err := deps.Gateway.Deliver(ctx, principal, art, adapter, opts)
	noteOpenFailure(c, err, artifactStream(art, false))
	if !handleFetchError(c, deps, art, err, relay...) {
		return
	}
	if d.Redirect != nil {
		writeRedirect(c, deps, principal, art, d)
		return
	}
	defer func() { _ = d.Body.Close() }()
	var body io.Reader = d.Body
	// The validator a resuming client sends back as If-Range, on every answer
	// served from storage, including the first one it will resume.
	setLastModified(c, d.Info)
	if d.Hit {
		c.Header("Accept-Ranges", "bytes")
	}
	// The body starts where the client asked only when storage could read from
	// there; otherwise the whole artifact goes out as a 200, with its length.
	if d.Hit && cr != nil && d.Offset == cr.start {
		body = io.LimitReader(d.Body, cr.length)
		cr.writeHeaders(c)
	} else {
		setContentLength(c, d)
	}
	streamFetched(c, deps, principal, art, body, d)
}
