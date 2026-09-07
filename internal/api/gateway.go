package api

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// serveArtifact resolves art through deps.Gateway, streams it to c, and
// records usage. Uses FetchWithMode so a tenant's configured fetch_mode
// (see cache.ResolveFetchMode) is honored — cache_first (the default) or
// direct.
func serveArtifact(c *gin.Context, deps Deps, art registry.Artifact) {
	principal := PrincipalFrom(c)
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	rc, hit, err := deps.Gateway.FetchWithMode(c.Request.Context(), principal, art)
	if !handleFetchError(c, art, err) {
		return
	}
	defer func() { _ = rc.Close() }()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(c.Request.Context(), "artifact copy interrupted", "ecosystem", art.Ecosystem, "name", art.Name, "err", copyErr)
	}

	if err := deps.Usage.RecordRequest(c.Request.Context(), principal.TenantID, art.Ecosystem, n, hit); err != nil {
		slog.WarnContext(c.Request.Context(), "usage record failed", "err", err)
	}
}

// serveArtifactWithAdapter is like serveArtifact, but fetches through a
// specific adapter rather than Registry's static ecosystem lookup — see
// cache.Gateway.FetchWithAdapterAndMode.
func serveArtifactWithAdapter(c *gin.Context, deps Deps, art registry.Artifact, adapter registry.Adapter) {
	principal := PrincipalFrom(c)
	if !checkReputationGate(c, deps, principal, art) {
		return
	}

	rc, hit, err := deps.Gateway.FetchWithAdapterAndMode(c.Request.Context(), principal, art, adapter)
	if !handleFetchError(c, art, err) {
		return
	}
	defer func() { _ = rc.Close() }()

	n, copyErr := io.Copy(c.Writer, rc)
	if copyErr != nil {
		slog.WarnContext(c.Request.Context(), "artifact copy interrupted", "ecosystem", art.Ecosystem, "name", art.Name, "err", copyErr)
	}

	if err := deps.Usage.RecordRequest(c.Request.Context(), principal.TenantID, art.Ecosystem, n, hit); err != nil {
		slog.WarnContext(c.Request.Context(), "usage record failed", "err", err)
	}
}

// reputationWarningHeader carries a Suspicious verdict's reasons to the
// client on an otherwise-normal 200 response — see checkReputationGate
// and the typosquatting design's "Suspicious survives the existing
// Quarantine==Block posture" section.
const reputationWarningHeader = "X-Kurra-Security-Warning"

// checkReputationGate runs art's name through deps.Gateway.CheckReputation
// before cache/upstream is ever touched, and reports whether the caller
// should continue. A Malicious verdict (or a detection-engine error —
// fail-secure, see the typosquatting design) writes the 403 itself and returns
// false; a Suspicious verdict sets reputationWarningHeader and returns
// true. deps.Gateway.FetchWithMode/FetchWithAdapterAndMode still enforce
// Block on their own regardless (see cache.Gateway.checkReputation), so a
// verdict that changes between this pre-check and the actual fetch can't
// slip a since-blocked artifact through just because this ran first.
func checkReputationGate(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact) bool {
	verdict, err := deps.Gateway.CheckReputation(c.Request.Context(), principal, art)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "reputation check failed, blocking fail-secure", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
		writeReputationBlocked(c, art, []string{"reputation check error"})
		return false
	}
	switch verdict.Decision {
	case policy.Block:
		slog.WarnContext(c.Request.Context(), "artifact blocked: typosquat/name-abuse risk", "ecosystem", art.Ecosystem, "name", art.Name, "reasons", verdict.Reasons)
		writeReputationBlocked(c, art, verdict.Reasons)
		return false
	case policy.Quarantine:
		slog.WarnContext(c.Request.Context(), "artifact flagged suspicious: possible typosquat/name-abuse", "ecosystem", art.Ecosystem, "name", art.Name, "reasons", verdict.Reasons)
		c.Header(reputationWarningHeader, strings.Join(verdict.Reasons, "; "))
	}
	return true
}

// writeReputationBlocked writes the 403 a Malicious reputation verdict
// gets — see the typosquatting design's "Malicious -> 403, not the existing
// 451" section for why this doesn't reuse handleFetchError's
// ErrArtifactBlocked/451 handling. Plain text, not the shared APIError
// envelope: this is an ecosystem adapter route (npm.go, pypi.go, ...),
// and contributing/api.md's scope section explicitly excludes those
// from the JSON envelope.
func writeReputationBlocked(c *gin.Context, art registry.Artifact, reasons []string) {
	reason := strings.Join(reasons, "; ")
	if reason == "" {
		reason = "policy violation"
	}
	c.String(http.StatusForbidden, "kurra: request for %q blocked — %s\n", art.Name, reason)
	c.Abort()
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
		c.String(http.StatusUnavailableForLegalReasons, blocked.Error())
		return false
	}
	// Defense-in-depth: checkReputationGate already runs this same check
	// before Fetch/FetchWithMode is ever called, so this branch only
	// fires if a verdict changed between the two calls, or a caller
	// reaches Fetch/FetchWithAdapter directly. See the typosquatting design.
	var reputationBlocked *cache.ErrReputationBlocked
	if errors.As(err, &reputationBlocked) {
		slog.WarnContext(c.Request.Context(), "artifact blocked: typosquat/name-abuse risk", "ecosystem", art.Ecosystem, "name", art.Name, "reasons", reputationBlocked.Verdict.Reasons)
		writeReputationBlocked(c, art, reputationBlocked.Verdict.Reasons)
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

// SelfBaseURL reconstructs this server's own base URL, for rewriting
// upstream metadata to point back at kurra.
func SelfBaseURL(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	if proto := c.GetHeader("X-Forwarded-Proto"); proto != "" {
		scheme = proto
	}
	return scheme + "://" + c.Request.Host
}
