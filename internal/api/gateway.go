package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// cacheStatusHeader reports how a response was served: HIT or MISS for an
// artifact; for metadata LIVE (the upstream answered this request), HIT (a
// fresh copy in memory), REVALIDATING (an older copy in memory, served while a
// background request revalidates it) or STALE (the upstream is failing).
const cacheStatusHeader = "X-Kurra-Cache"

// cacheStatusKey carries the same value to RequestLogger.
const cacheStatusKey = "kurra.cache_status"

// setCacheStatus sets cacheStatusHeader and records the value for the
// request log.
func setCacheStatus(c *gin.Context, status string) {
	c.Header(cacheStatusHeader, status)
	c.Set(cacheStatusKey, status)
}

// setArtifactCacheStatus reports an artifact response as a HIT or a MISS.
func setArtifactCacheStatus(c *gin.Context, hit bool) {
	if hit {
		setCacheStatus(c, "HIT")
		return
	}
	setCacheStatus(c, "MISS")
}

// setStaleHeaders marks a stale-if-error metadata response (RFC 9111):
// Warning 110, Age, and X-Kurra-Stale. Any other response only gets its
// cache status.
func setStaleHeaders(c *gin.Context, res cache.MetadataResponse) {
	if !res.Stale {
		switch res.Source {
		case cache.MetadataFresh:
			setCacheStatus(c, "HIT")
		case cache.MetadataRevalidating:
			setCacheStatus(c, "REVALIDATING")
		default:
			setCacheStatus(c, "LIVE")
		}
		return
	}
	setCacheStatus(c, "STALE")
	c.Header("Warning", `110 - "Response is Stale"`)
	c.Header("Age", strconv.FormatInt(int64(res.Age/time.Second), 10))
	c.Header("X-Kurra-Stale", "true")
}

// writeHeadForStream answers a HEAD with the exact Content-Length rc would
// stream and no body. Reading rc fills the cache like a GET.
func writeHeadForStream(c *gin.Context, rc io.Reader) {
	n, err := io.Copy(io.Discard, rc)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "artifact head read failed", "err", err)
		c.Status(http.StatusBadGateway)
		c.Writer.WriteHeaderNow()
		return
	}
	c.Header("Content-Length", strconv.FormatInt(n, 10))
	c.Status(http.StatusOK)
	c.Writer.WriteHeaderNow()
}

// writeHeadFromStat answers a HEAD for a cached artifact from its metadata,
// after the same governance a GET runs, without reading the object. It
// reports false, having written nothing, on a miss or when the store can't
// report the size, so the caller fetches instead (which also fills the
// cache).
func writeHeadFromStat(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) bool {
	size, found, err := deps.Gateway.StatHit(c.Request.Context(), principal, art, adapter)
	if err != nil {
		handleFetchError(c, deps, art, err)
		return true
	}
	if !found || size < 0 {
		return false
	}
	c.Header("Content-Length", strconv.FormatInt(size, 10))
	c.Status(http.StatusOK)
	c.Writer.WriteHeaderNow()
	return true
}

// streamFetched copies rc, the body of d or a reader over it, to the response
// and records usage and, for a transfer sent whole, health.
func streamFetched(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, rc io.Reader, d cache.Delivery) {
	hit := d.Hit
	setArtifactCacheStatus(c, hit)
	// A tailed miss is read while its fill runs, so a check that fails at the
	// fill's end surfaces only at EOF, after the status and leading bytes are
	// committed; StreamBody cuts the connection on it, as on any failed copy,
	// so the client sees a failed transfer rather than a trusted artifact,
	// and asks a buffering proxy to pass the cut on. Any other miss is
	// checked before the first byte and refused with a status instead.
	n, copyErr := StreamBody(c, rc, deliveredStream(art, d))
	recordStreamUsage(c, deps, principal.TenantID, art.Ecosystem, n, hit)
	if copyErr != nil {
		slog.WarnContext(c.Request.Context(), "artifact copy interrupted", "ecosystem", art.Ecosystem, "name", art.Name, "err", copyErr)
		return
	}
	recordHealthSuccess(c, deps, principal, art, hit || d.HealthReported)
}

// recordStreamUsage meters a streamed response once: the bytes actually
// written, a transfer cut part way included. The client may hang up the moment
// it has the last byte, so it does not run on the request's context.
func recordStreamUsage(c *gin.Context, deps Deps, tenantID, ecosystem string, n int64, hit bool) {
	if deps.Usage == nil {
		return
	}
	ctx, cancel := postResponseContext(c.Request.Context())
	defer cancel()
	if err := deps.Usage.RecordRequest(ctx, tenantID, ecosystem, n, hit); err != nil {
		slog.WarnContext(ctx, "usage record failed", "err", err)
	}
}

// checkEcosystemEnabled reports whether art.Ecosystem is allowed for
// principal's tenant — see cache.IsEcosystemDisabled's doc. Runs before
// checkReputationGate: no point spending a reputation check on a request
// that's getting rejected outright anyway. deps.Gateway.Settings is nil
// in a handful of tests that construct a bare cache.Gateway directly —
// treated the same as "no settings resolved," same fail-open posture
// Deliver itself already takes when Settings is nil.
func checkEcosystemEnabled(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact) bool {
	if deps.Gateway.Settings == nil {
		return true
	}
	settings, err := deps.Gateway.Settings.EffectiveSettings(c.Request.Context(), principal.TenantID)
	if err != nil {
		// Fails open, same posture the gateway's own settings readers
		// take — a settings-lookup hiccup shouldn't itself start
		// blocking every request for an ecosystem nobody actually
		// disabled.
		return true
	}
	if cache.IsEcosystemDisabled(settings, art.Ecosystem) {
		writeRefusal(c, art, http.StatusForbidden, ecosystemDisabledMessage(art.Ecosystem))
		return false
	}
	return true
}

// reputationWarningHeader carries a Suspicious verdict's reasons to the
// client on an otherwise-normal 200 response — see checkReputationGate.
const reputationWarningHeader = "X-Kurra-Security-Warning"

// checkReputationGate runs art's name through deps.Gateway.CheckReputation
// before cache/upstream is ever touched, and reports whether the caller
// should continue. A Malicious verdict (or a detection-engine error —
// fail-secure, see the typosquatting design) writes the 403 itself and returns
// false; a Suspicious verdict sets reputationWarningHeader and returns
// true. deps.Gateway.Deliver/FetchWithAdapter still enforce
// Block on their own regardless (see cache.Gateway.checkReputation), so a
// verdict that changes between this pre-check and the actual fetch can't
// slip a since-blocked artifact through just because this ran first.
func checkReputationGate(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact) bool {
	ctx := c.Request.Context()
	verdict, err := deps.Gateway.CheckReputation(ctx, principal, art)
	if err != nil {
		slog.ErrorContext(ctx, "reputation check failed, blocking fail-secure", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
		reasons := []string{"reputation check error"}
		deps.Gateway.RecordReputationRefusal(ctx, principal, art, policy.Verdict{Decision: policy.Block, Reasons: reasons})
		writeReputationBlocked(c, art, reasons)
		return false
	}
	switch verdict.Decision {
	case policy.Block:
		slog.WarnContext(ctx, "artifact blocked: typosquat/name-abuse risk", "ecosystem", art.Ecosystem, "name", art.Name, "reasons", verdict.Reasons)
		deps.Gateway.RecordReputationRefusal(ctx, principal, art, verdict)
		writeReputationBlocked(c, art, verdict.Reasons)
		return false
	case policy.Warn:
		slog.WarnContext(c.Request.Context(), "artifact flagged suspicious: possible typosquat/name-abuse", "ecosystem", art.Ecosystem, "name", art.Name, "reasons", verdict.Reasons)
		c.Header(reputationWarningHeader, strings.Join(verdict.Reasons, "; "))
	}
	return true
}

// writeReputationBlocked writes the 403 a Malicious reputation verdict
// gets — see the typosquatting design's "Malicious -> 403, not the existing
// 451" section for why this doesn't reuse handleFetchError's
// ErrArtifactBlocked/451 handling. The body is the same message every refusal
// gets, in the shape the ecosystem's client prints, not the shared APIError
// envelope: this is an ecosystem adapter route (npm.go, pypi.go, ...), and
// contributing/api.md's scope section explicitly excludes those from the JSON
// envelope.
func writeReputationBlocked(c *gin.Context, art registry.Artifact, reasons []string) {
	reason := strings.Join(reasons, "; ")
	if reason == "" {
		reason = "policy violation"
	}
	writeRefusal(c, art, http.StatusForbidden, policyRefusalMessage(art, "name reputation check", reason))
}

// healthKey scopes a passive health observation to one tenant+upstream —
// see cache.HealthTracker's doc. Mirrors cache.go's own quotaKey naming
// convention.
func healthKey(tenantID, upstreamID string) string {
	return tenantID + ":" + upstreamID
}

// recordHealthSuccess records a passive health success for art's upstream,
// scoped to OCI mirrors only (art.UpstreamID is empty for every other
// ecosystem — see registry.Artifact's doc) and only when the fetch
// actually reached upstream (hit == false; a cache hit never touched it,
// so it's not an upstream-health signal).
func recordHealthSuccess(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, hit bool) {
	if hit || art.UpstreamID == "" {
		return
	}
	if h := deps.Gateway.SelectHealthTracker(c.Request.Context(), principal.OrganizationID); h != nil {
		h.RecordSuccess(c.Request.Context(), healthKey(principal.TenantID, art.UpstreamID))
	}
}

// recordHealthFailure is recordHealthSuccess's failure-side counterpart,
// called only from handleFetchError's two branches that represent a
// genuine upstream problem (a non-200 response, or a network-level
// failure) — never from a branch representing one of kurra's own
// policy/quota decisions (ErrBucketNotConfigured, ErrArtifactBlocked,
// ErrReputationBlocked, ErrUpstreamQuotaExhausted),
// none of which say anything about whether the upstream itself is
// reachable or the credential kurra holds for it is still good.
func recordHealthFailure(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact) {
	if art.UpstreamID == "" {
		return
	}
	if h := deps.Gateway.SelectHealthTracker(c.Request.Context(), principal.OrganizationID); h != nil {
		h.RecordFailure(c.Request.Context(), healthKey(principal.TenantID, art.UpstreamID))
	}
}

// recordFetchHealthFailure is recordHealthFailure for a fetch that failed
// with err, unless another request waiting on the same fill records it.
func recordFetchHealthFailure(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, err error) {
	if !cache.HealthReported(err) {
		recordHealthFailure(c, deps, principal, art)
	}
}

// statusClientClosedRequest is the status recorded for a request whose client
// went away before it was answered (nginx's convention).
const statusClientClosedRequest = 499

// handleFetchError writes the right response for a Gateway fetch error and
// reports whether the caller should keep going (err was nil). Shared by
// serveArtifact/serveArtifactWithAdapter (and internal/api/oci.go's own
// call sites) since all map the same set of cache errors the same way.
//
// relay lists upstream statuses answered as themselves instead of 502
// (Go and Maven clients probe for absent files): not a health failure, never cached.
func handleFetchError(c *gin.Context, deps Deps, art registry.Artifact, err error, relay ...int) bool {
	if err == nil {
		return true
	}
	// The client's own request ended (it went away, or its deadline passed):
	// that says nothing about the upstream.
	if c.Request.Context().Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		slog.InfoContext(c.Request.Context(), "artifact fetch ended with the client's request", "ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", PrincipalFrom(c).TenantID, "err", err)
		c.AbortWithStatus(statusClientClosedRequest)
		return false
	}
	// Not a health failure: too many of the tenant's requests wait on fills.
	if writeParkRefused(c, deps, err) {
		return false
	}
	// Not a health failure: this replica stopped the fill as it shut down.
	// The client retries, and another replica serves it.
	if errors.Is(err, cache.ErrFillStopped) {
		slog.WarnContext(c.Request.Context(), "artifact fetch stopped by shutdown", "ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", PrincipalFrom(c).TenantID, "upstream_id", art.UpstreamID)
		c.Header("Retry-After", strconv.Itoa(fillStoppedRetryAfter))
		c.String(http.StatusServiceUnavailable, fillStoppedMessage+"\n")
		return false
	}
	var relayed *registry.ErrUpstreamStatus
	if errors.As(err, &relayed) && slices.Contains(relay, relayed.StatusCode) {
		c.String(relayed.StatusCode, http.StatusText(relayed.StatusCode))
		return false
	}
	if errors.Is(err, cache.ErrBucketNotConfigured) {
		c.String(BucketNotConfiguredStatus, BucketNotConfiguredMessage+"\n")
		return false
	}
	// Not a health failure: the upstream was never contacted.
	if errors.Is(err, cache.ErrStorageUnavailable) {
		slog.ErrorContext(c.Request.Context(), "tenant storage unavailable", "ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", PrincipalFrom(c).TenantID, "err", err)
		c.Header("Retry-After", strconv.Itoa(storageUnavailableRetryAfter))
		c.String(http.StatusServiceUnavailable, storageUnavailableMessage+"\n")
		return false
	}
	// Not a health failure: this replica had no local disk to check the file
	// on, or storage did not take it. Nothing was stored, and a retry may
	// succeed here or on another replica.
	if errors.Is(err, cache.ErrSpoolFull) {
		slog.WarnContext(c.Request.Context(), "artifact fetch refused: no room on local disk to check it", "ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", PrincipalFrom(c).TenantID, "err", err)
		c.Header("Retry-After", fillRetryAfterHeader())
		c.String(http.StatusServiceUnavailable, spoolFullMessage+"\n")
		return false
	}
	if errors.Is(err, cache.ErrStorageWrite) {
		slog.ErrorContext(c.Request.Context(), "artifact fetch failed: storage did not take the file", "ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", PrincipalFrom(c).TenantID, "upstream_id", art.UpstreamID, "err", err)
		c.Header("Retry-After", fillRetryAfterHeader())
		c.String(http.StatusServiceUnavailable, storageWriteMessage+"\n")
		return false
	}
	var disabled *cache.ErrEcosystemDisabled
	if errors.As(err, &disabled) {
		writeRefusal(c, art, http.StatusForbidden, ecosystemDisabledMessage(disabled.Ecosystem))
		return false
	}
	var blocked *cache.ErrArtifactBlocked
	if errors.As(err, &blocked) {
		slog.WarnContext(c.Request.Context(), "artifact blocked by policy", "ecosystem", art.Ecosystem, "name", art.Name, "decision", blocked.Verdict.Decision, "reasons", blocked.Verdict.Reasons)
		writeRefused(c, art, blockedMessage(c.Request.Context(), &deps, art, blocked.Verdict))
		return false
	}
	var ageBlocked *cache.ErrAgeBlocked
	if errors.As(err, &ageBlocked) {
		slog.WarnContext(c.Request.Context(), "artifact blocked by minimum release age", "ecosystem", art.Ecosystem, "name", art.Name, "version", art.Version, "reason", ageBlocked.Verdict.Reason)
		auditAgeBlocked(c, deps, PrincipalFrom(c), art, ageBlocked.Verdict)
		writeRefused(c, art, ageBlockedMessage(art, ageBlocked.Verdict.Reason))
		return false
	}
	var sigBlocked *cache.ErrSignatureBlocked
	if errors.As(err, &sigBlocked) {
		slog.WarnContext(c.Request.Context(), "artifact blocked by registry signature policy", "ecosystem", art.Ecosystem, "name", art.Name, "version", art.Version, "reason", sigBlocked.Verdict.Reason)
		auditSignatureBlocked(c, deps, PrincipalFrom(c), art, sigBlocked.Verdict)
		writeRefused(c, art, policyRefusalMessage(art, "registry signature policy", sigBlocked.Verdict.Reason))
		return false
	}
	var attBlocked *cache.ErrAttestationBlocked
	if errors.As(err, &attBlocked) {
		slog.WarnContext(c.Request.Context(), "artifact blocked by build attestation policy", "ecosystem", art.Ecosystem, "name", art.Name, "version", art.Version, "reason", attBlocked.Verdict.Reason)
		auditAttestationBlocked(c, deps, PrincipalFrom(c), art, attBlocked.Verdict)
		writeRefused(c, art, policyRefusalMessage(art, "build attestation policy", attBlocked.Verdict.Reason))
		return false
	}
	// Defense-in-depth: checkReputationGate already runs this same check
	// before Deliver/FetchWithAdapter is ever called, so this branch only
	// fires if a verdict changed between the two calls, or a caller
	// reaches the gateway without it. See the typosquatting design.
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
	if errors.Is(err, cache.ErrIntegrity) {
		slog.ErrorContext(c.Request.Context(), "artifact refused: bytes do not match the protocol checksum",
			"ecosystem", art.Ecosystem, "name", art.Name, "upstream_id", art.UpstreamID, "err", err)
		recordFetchHealthFailure(c, deps, PrincipalFrom(c), art, err)
		message := integrityMessage(art)
		var mismatch *cache.ErrContentMismatch
		if errors.As(err, &mismatch) {
			message = contentMismatchMessage(art, mismatch.Reason)
		}
		writeRefusal(c, art, http.StatusBadGateway, message)
		return false
	}
	if errors.Is(err, cache.ErrCredentialUnavailable) {
		logCredentialUnavailable(c, art, err)
		c.String(http.StatusBadGateway, "upstream credential unavailable")
		return false
	}
	// A response kurra actually got back from upstream — bad/expired
	// credential (401/403), upstream down (5xx), or the artifact genuinely
	// not existing (404) all used to collapse into the same untyped error
	// string and the same "fetch failed" 502 below, with the status code
	// buried as free text inside err rather than a structured field. The
	// client still just sees 502 (the ecosystem routes mimic a foreign
	// registry's own wire protocol — see contributing/api.md — so there's
	// no room to say more there without breaking a real npm/pip/etc.
	// client), but this makes it possible to grep/query logs by
	// status_code instead of pattern-matching err's text.
	principal := PrincipalFrom(c)
	var backoffErr *cache.ErrUpstreamBackoff
	if errors.As(err, &backoffErr) {
		slog.WarnContext(c.Request.Context(), "upstream backing off, not contacted",
			"ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", principal.TenantID, "upstream_id", art.UpstreamID,
			"status_code", backoffErr.StatusCode, "retry_after", backoffErr.RetryAfter)
		writeUpstreamThrottled(c, backoffErr.StatusCode, backoffErr.RetryAfter)
		return false
	}
	// Another replica fetched this file and a check refused it. Answered as
	// that replica did, without fetching the file to be refused again. An
	// integrity refusal is a cache.ErrIntegrity and takes the 502 path below.
	var peerRefused *cache.ErrRefusedByPeer
	if errors.As(err, &peerRefused) && peerRefused.Kind == cache.RefusalPolicy {
		slog.WarnContext(c.Request.Context(), "artifact refused by another replica's fetch", "ecosystem", art.Ecosystem, "name", art.Name, "reason", peerRefused.Reason)
		writeRefused(c, art, policyRefusalMessage(art, "", peerRefused.Reason))
		return false
	}
	var unavailable *cache.ErrBlocklistUnavailable
	if errors.As(err, &unavailable) {
		writeGovernanceUnavailable(c, art)
		return false
	}
	var busyErr *cache.ErrUpstreamBusy
	if errors.As(err, &busyErr) {
		slog.WarnContext(c.Request.Context(), "upstream limits saturated, request not queued",
			"ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", principal.TenantID, "upstream_id", art.UpstreamID,
			"reason", busyErr.Reason, "retry_after", busyErr.RetryAfter)
		writeBusy(c, busyErr)
		return false
	}
	var upstreamErr *registry.ErrUpstreamStatus
	if errors.As(err, &upstreamErr) && (upstreamErr.StatusCode == http.StatusTooManyRequests || upstreamErr.StatusCode == http.StatusServiceUnavailable) {
		// Not a health failure: the upstream is up, just asking us to
		// slow down. The Gateway has opened a backoff window for it.
		slog.WarnContext(c.Request.Context(), "upstream throttled fetch",
			"ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", principal.TenantID, "upstream_id", art.UpstreamID,
			"status_code", upstreamErr.StatusCode, "retry_after", upstreamErr.RetryAfter)
		writeUpstreamThrottled(c, upstreamErr.StatusCode, upstreamErr.RetryAfter)
		return false
	}
	if errors.As(err, &upstreamErr) {
		slog.ErrorContext(c.Request.Context(), "artifact fetch failed: upstream returned non-200",
			"ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", principal.TenantID, "upstream_id", art.UpstreamID,
			"status_code", upstreamErr.StatusCode, "likely_bad_credential", upstreamErr.StatusCode == http.StatusUnauthorized || upstreamErr.StatusCode == http.StatusForbidden)
		recordFetchHealthFailure(c, deps, principal, art, err)
		c.String(http.StatusBadGateway, "fetch failed")
		return false
	}
	// Not a health failure: storage failed, not the upstream.
	if errors.Is(err, cache.ErrStorage) {
		slog.ErrorContext(c.Request.Context(), "artifact fetch failed: storage", "ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", principal.TenantID, "upstream_id", art.UpstreamID, "err", err)
		c.String(http.StatusBadGateway, "fetch failed")
		return false
	}
	// Anything else — a network-level failure (timeout, DNS, connection
	// refused) never reached upstream at all, so there's no status code to
	// report; still worth the same tenant_id/upstream_id fields so it's
	// findable alongside the typed case above.
	slog.ErrorContext(c.Request.Context(), "artifact fetch failed", "ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", principal.TenantID, "upstream_id", art.UpstreamID, "err", err)
	recordFetchHealthFailure(c, deps, principal, art, err)
	c.String(http.StatusBadGateway, "fetch failed")
	return false
}

// writeBusy answers a request kurra held back from its upstream with 503 and
// the refusal's Retry-After, spread once here so the clients refused together
// come back apart, never sooner than kurra asked. A queueing refusal's is at
// most a minute and the open breaker's at most its longest window.
func writeBusy(c *gin.Context, busy *cache.ErrUpstreamBusy) {
	retryAfter := cache.JitteredRetryAfter(busy.RetryAfter)
	limit := busyMaxRetryAfter
	switch busy.Reason {
	case cache.RefusedUnavailable:
		limit = busyUnavailableMaxRetryAfter
	case cache.RefusedRateLimit:
		limit = 0 // the limiter's own turn, however far
	}
	if limit > 0 && retryAfter > limit {
		retryAfter = max(limit, busy.RetryAfter)
	}
	c.Header("Retry-After", strconv.Itoa(int((retryAfter+time.Second-1)/time.Second)))
	c.String(http.StatusServiceUnavailable, "upstream is rate limiting kurra, retry later")
}

// The longest Retry-After writeBusy spreads a queueing refusal's to, and an
// open breaker's.
const (
	busyMaxRetryAfter            = time.Minute
	busyUnavailableMaxRetryAfter = 5 * time.Minute
)

// writeUpstreamThrottled answers a client whose fetch hit a throttling
// upstream with the upstream's own 429/503 plus Retry-After (whole
// seconds, at least one), so well-behaved clients wait instead of retrying.
func writeUpstreamThrottled(c *gin.Context, status int, retryAfter time.Duration) {
	secs := max(int((retryAfter+time.Second-1)/time.Second), 1)
	c.Header("Retry-After", strconv.Itoa(secs))
	c.String(status, "upstream is rate limiting kurra, retry later")
}

// A fill this replica stopped while shutting down is answered 503 with a short
// Retry-After, so the client's retry reaches a replica that is serving.
const (
	fillStoppedMessage    = "kurra: this server is shutting down, retry"
	fillStoppedRetryAfter = 1
)

// A fill that had no local disk to check its file on, or whose file storage
// did not take, stored nothing and is answered 503 for the client to retry.
const (
	spoolFullMessage    = "kurra: no room to check this file right now, retry"
	storageWriteMessage = "kurra: storage did not take this file, retry"
	fillRetryAfter      = 5 * time.Second
)

// fillRetryAfterHeader is the Retry-After of a fill that stored nothing:
// fillRetryAfter, spread so the clients refused together come back apart.
func fillRetryAfterHeader() string {
	return strconv.Itoa(int(cache.JitteredRetryAfter(fillRetryAfter) / time.Second))
}

// logCredentialUnavailable logs a configured-but-unresolvable upstream
// credential (cache.ErrCredentialUnavailable). Not a health failure: the
// upstream was never contacted.
func logCredentialUnavailable(c *gin.Context, art registry.Artifact, err error) {
	principal := PrincipalFrom(c)
	slog.ErrorContext(c.Request.Context(), "upstream credential unavailable, refusing anonymous fetch",
		"ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", principal.TenantID, "upstream_id", art.UpstreamID, "err", err)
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
