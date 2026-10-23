package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	apkregistry "github.com/kurra-dev/kurra/internal/registry/apk"
)

// apkDeniedMessage is the reason a denied package is refused with. It does not
// say which registry or tenant reserved the name.
var apkDeniedMessage = reservedMessage("this package name")

// apkAllowed reports whether value passes an allowlist; an empty list allows
// anything.
func apkAllowed(list []string, value string) bool {
	return len(list) == 0 || slices.Contains(list, value)
}

// serveApkMirror serves rest, the path after the slug, from the mirror reg.
//
//   - APKINDEX.tar.gz is live-proxied: credentialed, rate-limited, coalesced,
//     relayed byte for byte, served stale when the upstream is down;
//   - a .apk file is checked against the deny list, then cached under the
//     registry's own prefix.
//
// Paths that are not exactly an index or a package of an allowed branch,
// repository and architecture are a 404 and never reach the upstream.
func serveApkMirror(c *gin.Context, deps Deps, reg registries.Registry, rest string) {
	if strings.TrimSpace(reg.UpstreamURL) == "" {
		c.String(http.StatusBadGateway, "mirror has no upstream")
		return
	}
	p := apkregistry.ParsePath(rest)
	if p.Kind == apkregistry.KindUnknown {
		c.String(http.StatusNotFound, "unknown apk route")
		return
	}
	if !apkAllowed(registries.ApkBranches(reg.Settings), p.Branch) ||
		!apkAllowed(registries.ApkMirrorRepositories(reg.Settings), p.Repository) ||
		!apkAllowed(registries.ApkMirrorArchitectures(reg.Settings), p.Architecture) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	adapter := apkregistry.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient)
	adapter.Keys = mirrorKeyProvider(deps, reg)

	if p.Kind == apkregistry.KindIndex {
		apkMirrorMetadata(c, deps, adapter, apkregistry.MirrorArtifact(reg, "", "", rest))
		return
	}
	// Answering a HEAD would mean fetching the file into the cache. apk
	// downloads with GET, and a mirror ignores Range for packages, which HTTP
	// allows: the whole file is sent with a 200.
	if c.Request.Method == http.MethodHead {
		c.Header("Allow", "GET")
		c.String(http.StatusMethodNotAllowed, "a mirror serves package files to GET requests only")
		return
	}
	if !checkApkNameDenied(c, deps, reg, p.Name) {
		return
	}
	serveArtifactWithAdapter(c, deps, apkregistry.MirrorArtifact(reg, p.Name, p.Version, rest), adapter, registries.RouteArtifact, http.StatusNotFound, http.StatusGone)
}

// checkApkNameDenied refuses a package whose name a hosted registry reserves
// or the tenant has ever hosted, before any cache or upstream access, and
// reports whether the request may continue. A failed lookup refuses too (502).
func checkApkNameDenied(c *gin.Context, deps Deps, reg registries.Registry, name string) bool {
	if deps.MirrorDenier == nil {
		return true
	}
	den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), PrincipalFrom(c).TenantID, ecosystem.Apk, name, reg.Addressing)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "apk mirror deny lookup failed", "name", name, "err", err)
		c.String(http.StatusBadGateway, "could not check whether this package name is reserved")
		return false
	}
	if den.Denied {
		writeRefusal(c, registry.Artifact{Ecosystem: string(ecosystem.Apk)}, den.Status, apkDeniedMessage)
		return false
	}
	return true
}

// apkMirrorMetadata live-proxies an APKINDEX.tar.gz through the gateway. The
// bytes are relayed exactly as sent: the index is signed, and a client
// verifies it itself.
func apkMirrorMetadata(c *gin.Context, deps Deps, adapter registry.Adapter, art registry.Artifact) {
	principal := PrincipalFrom(c)
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}
	res, err := deps.Gateway.FetchMetadataLiveThrottled(c.Request.Context(), principal, art, adapter)
	if err != nil {
		apkMetadataFailed(c, art, err)
		return
	}
	switch res.StatusCode {
	case http.StatusOK:
		setStaleHeaders(c, res)
		ct := res.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		// An ETag of the bytes lets a client revalidate with If-None-Match and
		// a 304; Range and HEAD are answered from the fetched copy.
		c.Header("Cache-Control", "private, no-cache")
		sum := sha256.Sum256(res.Body)
		serveBuffered(c, ct, responseValidators{ETag: `"` + hex.EncodeToString(sum[:]) + `"`}, res.Body)
	case http.StatusNotFound, http.StatusGone:
		c.String(res.StatusCode, "not found")
	case http.StatusUnauthorized, http.StatusForbidden:
		// kurra's own credential was refused: relaying it would tell the
		// client its own token is bad.
		slog.ErrorContext(c.Request.Context(), "apk upstream refused the request",
			"path", art.Path, "tenant_id", principal.TenantID, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream refused the request")
	default:
		slog.WarnContext(c.Request.Context(), "apk upstream answered unexpectedly", "path", art.Path, "status", res.StatusCode)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
}

// apkMetadataFailed answers a metadata fetch that produced no response: a
// credential that cannot be resolved is a 502 before any request is made, an
// upstream that is throttling is its 429 or 503 with Retry-After, anything
// else a 502.
func apkMetadataFailed(c *gin.Context, art registry.Artifact, err error) {
	var backoff *cache.ErrUpstreamBackoff
	var upstream *registry.ErrUpstreamStatus
	switch {
	case errors.Is(err, cache.ErrCredentialUnavailable):
		logCredentialUnavailable(c, art, err)
		c.String(http.StatusBadGateway, "upstream credential unavailable")
	case errors.As(err, &backoff):
		writeUpstreamThrottled(c, backoff.StatusCode, backoff.RetryAfter)
	case errors.As(err, &upstream) && (upstream.StatusCode == http.StatusTooManyRequests || upstream.StatusCode == http.StatusServiceUnavailable):
		writeUpstreamThrottled(c, upstream.StatusCode, upstream.RetryAfter)
	default:
		slog.WarnContext(c.Request.Context(), "apk metadata fetch failed", "path", art.Path, "err", err)
		c.String(http.StatusBadGateway, "upstream unavailable")
	}
}
