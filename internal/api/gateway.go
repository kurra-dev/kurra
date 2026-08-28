package api

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/therealgambo/cachegate/internal/cache"
	"github.com/therealgambo/cachegate/internal/registry"
)

// serveArtifact resolves art through deps.Gateway, streams it to c, and
// records usage. Uses FetchWithMode so a tenant's configured fetch_mode
// (see cache.ResolveFetchMode) is honored — cache_first (the default) or
// direct.
func serveArtifact(c *gin.Context, deps Deps, art registry.Artifact) {
	principal := principalFrom(c)

	rc, hit, err := deps.Gateway.FetchWithMode(c.Request.Context(), principal, art)
	if !handleFetchError(c, art, err) {
		return
	}
	defer rc.Close()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(c.Request.Context(), "artifact copy interrupted", "ecosystem", art.Ecosystem, "name", art.Name, "err", copyErr)
	}

	if err := deps.Usage.RecordRequest(c.Request.Context(), principal.TenantID, principal.ProjectID, art.Ecosystem, n, hit); err != nil {
		slog.WarnContext(c.Request.Context(), "usage record failed", "err", err)
	}
}

// serveArtifactWithAdapter is like serveArtifact, but fetches through a
// specific adapter rather than Registry's static ecosystem lookup — see
// cache.Gateway.FetchWithAdapterAndMode.
func serveArtifactWithAdapter(c *gin.Context, deps Deps, art registry.Artifact, adapter registry.Adapter) {
	principal := principalFrom(c)

	rc, hit, err := deps.Gateway.FetchWithAdapterAndMode(c.Request.Context(), principal, art, adapter)
	if !handleFetchError(c, art, err) {
		return
	}
	defer rc.Close()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(c.Request.Context(), "artifact copy interrupted", "ecosystem", art.Ecosystem, "name", art.Name, "err", copyErr)
	}

	if err := deps.Usage.RecordRequest(c.Request.Context(), principal.TenantID, principal.ProjectID, art.Ecosystem, n, hit); err != nil {
		slog.WarnContext(c.Request.Context(), "usage record failed", "err", err)
	}
}

// handleFetchError writes the right response for a Gateway fetch error and
// reports whether the caller should keep going (err was nil). Shared by
// serveArtifact/serveArtifactWithAdapter since both map the same set of
// cache errors the same way.
func handleFetchError(c *gin.Context, art registry.Artifact, err error) bool {
	if err == nil {
		return true
	}
	if errors.Is(err, cache.ErrUnknownEcosystem) {
		c.String(http.StatusNotFound, "unknown ecosystem")
		return false
	}
	var blocked *cache.ErrArtifactBlocked
	if errors.As(err, &blocked) {
		slog.WarnContext(c.Request.Context(), "artifact blocked by policy", "ecosystem", art.Ecosystem, "name", art.Name, "decision", blocked.Verdict.Decision, "reasons", blocked.Verdict.Reasons)
		c.String(http.StatusForbidden, blocked.Error())
		return false
	}
	var quotaErr *cache.ErrUpstreamQuotaExhausted
	if errors.As(err, &quotaErr) {
		retryAfter := max(time.Until(quotaErr.Quota.ResetAt), 0)
		slog.WarnContext(c.Request.Context(), "upstream quota exhausted", "ecosystem", art.Ecosystem, "name", art.Name, "resetAt", quotaErr.Quota.ResetAt)
		writeRateLimited(c, retryAfter, quotaErr.Quota.Limit, quotaErr.Quota.Remaining)
		return false
	}
	slog.ErrorContext(c.Request.Context(), "artifact fetch failed", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
	c.String(http.StatusBadGateway, "fetch failed")
	return false
}

// selfBaseURL reconstructs this server's own base URL, for rewriting
// upstream metadata to point back at cachegate.
func selfBaseURL(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	if proto := c.GetHeader("X-Forwarded-Proto"); proto != "" {
		scheme = proto
	}
	return scheme + "://" + c.Request.Host
}
