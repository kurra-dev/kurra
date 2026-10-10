// Package cache is the pull-through cache: check storage for a hit, fetch
// via registry.Adapter and populate storage on a miss. See
// the architecture doc's design decisions for the tenancy-scoping and
// fetch-then-serve tradeoffs.
package cache

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // legacy checksum display alongside sha256/sri, not used for anything security-sensitive — see enterprise/npmpublish's identical justification
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/registry/rubygems"
	"github.com/kurra-dev/kurra/internal/scan"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/telemetry"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// ErrUnknownEcosystem is returned when no adapter is registered for the
// artifact's ecosystem.
var ErrUnknownEcosystem = errors.New("cache: unknown ecosystem")

// ErrCredentialUnavailable is returned when the upstream credential a
// mirror references cannot be resolved (missing, deleted, store, decrypt or
// KMS error). The fetch fails closed: no upstream request is made, never an
// anonymous fallback.
var ErrCredentialUnavailable = errors.New("cache: upstream credential unavailable")

// ErrArtifactBlocked is returned when Gateway.Policy rejects a
// newly-fetched artifact, or Gateway.Blocklist rejects one either on a
// miss or a hit — nil by default (both gates disabled, so this never
// fires out of the box; see the architecture doc). A populate-path block
// (miss) is not left in storage; a fetchMode-path block (hit) leaves the
// existing blob alone — see BlocklistChecker's doc.
type ErrArtifactBlocked struct {
	Artifact registry.Artifact
	Verdict  policy.Verdict
}

func (e *ErrArtifactBlocked) Error() string {
	reason := strings.Join(e.Verdict.Reasons, "; ")
	if reason == "" {
		reason = e.Verdict.Decision.String()
	}
	return fmt.Sprintf("cache: artifact %s blocked by policy: %s", e.Artifact.CacheKey(), reason)
}

// ErrIntegrity is returned (wrapped in *ErrIntegrityMismatch) when fetched
// bytes don't hash to registry.Artifact.ExpectedSHA256. Nothing is left in
// storage; internal/api answers 502.
var ErrIntegrity = errors.New("cache: upstream bytes failed integrity check")

// ErrIntegrityMismatch carries the computed digest and the one expected.
type ErrIntegrityMismatch struct {
	Artifact registry.Artifact
	// Algorithm is "sha256", or "sha512" when Artifact.ExpectedSHA512 was
	// the check that failed.
	Algorithm string
	Got       string
}

func (e *ErrIntegrityMismatch) Error() string {
	expected := e.Artifact.ExpectedSHA256
	if e.Algorithm == "sha512" {
		expected = e.Artifact.ExpectedSHA512
	}
	return fmt.Sprintf("cache: artifact %s: %s %s does not match expected %s", e.Artifact.CacheKey(), e.Algorithm, e.Got, expected)
}

func (e *ErrIntegrityMismatch) Is(target error) bool { return target == ErrIntegrity }

// checkSHA256 compares got (raw hash) with art.ExpectedSHA256; "" always passes.
func checkSHA256(art registry.Artifact, got []byte) error {
	if art.ExpectedSHA256 == "" {
		return nil
	}
	gotHex := hex.EncodeToString(got)
	if !strings.EqualFold(gotHex, art.ExpectedSHA256) {
		return &ErrIntegrityMismatch{Artifact: art, Algorithm: "sha256", Got: gotHex}
	}
	return nil
}

// checkSHA512 compares got (raw hash) with art.ExpectedSHA512; "" always passes.
func checkSHA512(art registry.Artifact, got []byte) error {
	if art.ExpectedSHA512 == "" {
		return nil
	}
	gotHex := hex.EncodeToString(got)
	if !strings.EqualFold(gotHex, art.ExpectedSHA512) {
		return &ErrIntegrityMismatch{Artifact: art, Algorithm: "sha512", Got: gotHex}
	}
	return nil
}

// ReputationChecker evaluates a not-yet-fetched artifact's name for
// typo-squatting/name-abuse risk — see the typosquatting design. Distinct from
// BlocklistChecker (a manual admin decision) and from Scanner/Policy
// (post-fetch content scanning, needs the bytes): this runs pre-fetch,
// on the name alone, at the same two call sites BlocklistChecker does —
// checkReputation is what enforces it, with an explicitly different
// (fail-secure) error posture than checkBlocklist's. The real
// implementation is internal/typosquat.Checker; nil here (the default)
// disables the gate entirely.
type ReputationChecker interface {
	Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error)
}

// ErrReputationBlocked is returned when Gateway.Reputation flags art as
// Malicious before it's ever fetched from or served out of storage — see
// the typosquatting design. Deliberately a distinct type from ErrArtifactBlocked:
// internal/api maps this to 403 Forbidden with a security-specific
// message, not the generic 451 governance-block response ErrArtifactBlocked
// gets, since typo-squat/name-abuse detection is "this request looks like
// an attack," not "this content is blocked by policy."
type ErrReputationBlocked struct {
	Artifact registry.Artifact
	Verdict  policy.Verdict
}

func (e *ErrReputationBlocked) Error() string {
	reason := strings.Join(e.Verdict.Reasons, "; ")
	if reason == "" {
		reason = e.Verdict.Decision.String()
	}
	return fmt.Sprintf("cache: artifact %s blocked: potential typosquat/name-abuse risk: %s", e.Artifact.CacheKey(), reason)
}

// BlocklistChecker resolves a manual admin override for an artifact — the
// enterprise-only "denylist"/"isolate" governance capability (see
// the architecture doc's "Extending kurra" section). Distinct from the
// Scanner+Policy gate: that pair evaluates a scan report and is nil by
// default because no scanner ships with kurra yet, while this is a
// direct admin decision that has nothing to do with scanning, and must
// still work in a build with no Scanner/Policy configured at all. A
// Verdict of policy.Allow (the default when nothing is configured) means
// no override is in effect.
type BlocklistChecker interface {
	Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error)
}

// SBOMTrigger optionally requests SBOM generation for a freshly-cached
// docker/helm artifact — see the SBOM design. Structural, not typed
// against internal/jobqueue.Enqueuer directly, so this package never
// needs to construct an enterprise-only job-args value itself (which
// would force enterprise/sbom to always compile): art is handed back
// as-is, and the enterprise implementation decides what (if anything) to
// enqueue — including filtering out blob-only populate calls, since a
// docker/helm miss populates one blob or manifest at a time and only a
// manifest represents a whole image/chart worth generating an SBOM for.
// Trigger must never fail or block the fetch it's called alongside — same
// best-effort posture as Catalog, so it has no error return.
type SBOMTrigger interface {
	Trigger(ctx context.Context, principal auth.Principal, art registry.Artifact)
}

// UpstreamQuotaSnapshot is a point-in-time upstream-reported quota state,
// generic enough for any upstream-quota-tracking scheme to report through
// — see UpstreamQuota. Docker Hub is the motivating case (see
// the architecture doc's "Extending kurra" section), but nothing here
// assumes that specifically.
type UpstreamQuotaSnapshot struct {
	Exhausted bool
	Limit     int
	Remaining int
	ResetAt   time.Time
}

// UpstreamQuota is Gateway's optional hook for proactive upstream-quota
// tracking (e.g. Docker Hub's RateLimit-*/Retry-After headers) — nil (the
// default) disables it entirely, so a fetch is never short-circuited and
// no observation is ever recorded. A real implementation (header parsing
// + a shared store so every HA replica sees the same observation) is an
// enterprise-only capability — see the architecture doc's "Extending
// kurra" section.
type UpstreamQuota interface {
	// Check reports whether key is currently known-exhausted.
	Check(ctx context.Context, key string) (UpstreamQuotaSnapshot, bool, error)
	// Observe records whatever quota signal headers carries for key, if
	// any — a no-op if the implementation finds nothing it recognizes.
	Observe(ctx context.Context, key string, headers http.Header)
}

// HealthTracker records passive success/failure observations from real
// upstream traffic and summarizes them over a trailing window — the
// concrete implementation lives outside this package (internal/health),
// same relationship UpstreamQuota has with internal/quota.Store. Unlike
// UpstreamQuota, nothing here is consulted before a fetch — recording and
// reading both happen in internal/api, which is the only layer that knows
// enough about *why* a fetch failed (a genuine upstream error vs. one of
// this package's own policy/quota decisions) to decide whether an
// observation counts. See Gateway.Health/HealthDistributed and
// SelectHealthTracker.
type HealthTracker interface {
	RecordSuccess(ctx context.Context, key string)
	RecordFailure(ctx context.Context, key string)
	Status(ctx context.Context, key string) (HealthSummary, error)
}

// HealthSummary is a point-in-time rollup of one key's trailing-window
// samples.
type HealthSummary struct {
	Successes int
	Failures  int
	// Window is the tracker's configured window (e.g. 1h) — surfaced so a
	// caller can report it without hardcoding it a second time.
	Window time.Duration
}

// Total is the number of samples HealthSummary covers.
func (s HealthSummary) Total() int { return s.Successes + s.Failures }

// ErrUpstreamQuotaExhausted is returned when Gateway.Quota already has a
// still-fresh observation of the upstream reporting zero pulls remaining
// for this tenant+upstream — checked before ever calling upstream, so a
// tenant already told "0 remaining, resets in 20 minutes" doesn't spend
// another real request rediscovering that. Never returned when
// Gateway.Quota is nil (the default).
type ErrUpstreamQuotaExhausted struct {
	Artifact registry.Artifact
	Quota    UpstreamQuotaSnapshot
}

func (e *ErrUpstreamQuotaExhausted) Error() string {
	return fmt.Sprintf("cache: upstream quota exhausted for %s: resets at %s", e.Artifact.CacheKey(), e.Quota.ResetAt.Format(time.RFC3339))
}

// Gateway ties the registry, storage, and tenancy layers together into the
// actual pull-through cache.
type Gateway struct {
	Registry *registry.Manager

	// releasedAtMemo remembers publish times read for display (ReleasedAt).
	releasedAtMu   sync.Mutex
	releasedAtMemo map[string]releasedAtEntry

	// inflight coalesces concurrent misses for the same storage key into
	// one upstream fetch — see fetch's doc comment.
	inflight *singleflightGroup
	// limiter caps how often each upstream is hit, regardless of how many
	// distinct cold artifacts are being requested from it at once.
	limiter *upstreamLimiter
	// backoff holds per tenant+upstream windows opened by 429/503 answers.
	backoff *upstreamBackoff

	// metaGroup coalesces concurrent FetchMetadataLive calls for the same
	// tenant+artifact into one upstream fetch — see that method. A
	// separate group from inflight: it coalesces around a produced value
	// (the fetched body), not just success/failure.
	metaGroup *singleflightGroup
	// metaCache remembers the last ETag+body FetchMetadataLive saw per
	// tenant+artifact, so a later call can send If-None-Match — see
	// metadataCache's doc comment.
	metaCache *metadataCache
	// metaStaleTTL bounds stale-if-error serving — see WithMetadataStaleTTL.
	metaStaleTTL time.Duration

	// upstreamIdleTimeout bounds a stall in an upstream body — see
	// WithUpstreamIdleTimeout.
	upstreamIdleTimeout  time.Duration
	upstreamMinRate      int64
	upstreamMinRateGrace time.Duration
	upstreamMaxFetchTime time.Duration

	// upstreamMaxWait bounds the wait for the upstream rate limit — see
	// WithUpstreamMaxWait.
	upstreamMaxWait time.Duration

	// spoolBudget bounds the temp disk concurrent fetches use between them to
	// hold files while they are checked; nil is no limit — see WithSpoolBudget.
	spoolBudget *spoolBudget

	// Leaser, when set, makes the replicas of a deployment agree on who
	// fetches a cold artifact — see FetchLeaser. leaseTTL, leasePoll and
	// leaseMaxWait override its timing, for tests.
	// OnDigestChange, when set, receives a DigestChange in place of the
	// default log line.
	OnDigestChange func(context.Context, DigestChange)
	digestChanges  metric.Int64Counter

	Leaser       FetchLeaser
	leaseTTL     time.Duration
	leasePoll    time.Duration
	leaseMaxWait time.Duration

	// UpstreamCredentials resolves the shared credential a mirror
	// registry references (Artifact.UpstreamCredentialID). A mirror that
	// names a credential while this is nil fails closed.
	UpstreamCredentials interface {
		Resolve(ctx context.Context, tenantID, id string) (upstreamcred.Resolved, error)
	}

	// Counters records which ecosystems are actively fetched, read by
	// internal/telemetry.Reporter once a day and reset after each
	// successful report — see the telemetry design. Nil (the
	// default, e.g. every test that constructs a Gateway directly) is a
	// safe no-op; every existing caller is unaffected.
	Counters telemetry.Counters

	// Buckets resolves the tenant's own storage bucket (see internal/bucket).
	// Every tenant must configure one: there is no shared store to fall
	// back to, so a tenant without a bucket (or a nil Buckets) fails every
	// storage-touching call with ErrBucketNotConfigured. See storageFor.
	Buckets BucketResolver

	// Delivery configures redirect delivery for callers that serve from
	// storage without their own settings, such as hosted registries.
	Delivery DeliveryConfig

	// Settings resolves a tenant's effective settings, used to pick
	// FetchMode (see ResolveFetchMode) — only consulted by
	// FetchWithMode/FetchWithAdapterAndMode; Fetch/FetchWithAdapter
	// always use FetchModeCacheFirst regardless. Nil means always
	// FetchModeCacheFirst.
	Settings SettingsResolver

	// Quota is the optional upstream-quota hook — see UpstreamQuota's doc.
	// Nil (the default) means no proactive check and no observation is
	// ever recorded — every existing caller/test is unaffected. Only an
	// adapter that reports into a registry.QuotaObserver (currently just
	// registry/oci.Adapter) ever populates this; other ecosystems'
	// fetches just never touch it.
	Quota UpstreamQuota
	// QuotaDistributed is Quota's Valkey-backed alternative — non-nil
	// only when enterprise + KURRA_VALKEY_ADDR is configured.
	// fetchUpstream picks between the two per request via Entitlement
	// (entitlement.FeatureDistributedRuntime), same reasoning as
	// internal/api's checkTenantRateLimit — see that flag's own doc.
	QuotaDistributed UpstreamQuota
	// Entitlement resolves whether a request's own organization is
	// licensed for QuotaDistributed — nil (the default) means
	// QuotaDistributed is never consulted even if set, same "unset means
	// off" posture as Scanner/Policy/Blocklist/Reputation/Jobs/Catalog
	// below. Set via WithEntitlement.
	Entitlement entitlement.Checker

	// Health is the optional passive upstream-health hook — see
	// HealthTracker's doc. Nil (the default) means no health is ever
	// recorded or available — every existing caller/test is unaffected.
	// Unlike Quota (populated from an adapter's own observed response
	// headers), Health is recorded directly by internal/api's fetch call
	// sites, since the failure signal it needs (a genuine upstream error
	// vs. one of this package's own policy/quota decisions) is only
	// distinguishable after FetchWithMode/FetchWithAdapterAndMode has
	// already returned.
	Health HealthTracker
	// HealthDistributed is Health's Valkey-backed alternative
	// (enterprise/health/valkey) — same Entitlement-gated selection
	// posture as QuotaDistributed (see that field's doc and
	// SelectHealthTracker). Nil unless enterprise + KURRA_VALKEY_ADDR is
	// configured.
	HealthDistributed HealthTracker

	// Scanner and Policy gate a cache_first-mode miss before it's ever
	// served — see populate. Both nil by default (no real scan.Scanner
	// ships with kurra yet; this is the seam Phase 2 plugs into, per
	// the product scope doc). Either being nil disables the gate entirely.
	// Never applied to FetchModeDirect — see FetchMode's doc comment.
	Scanner scan.Scanner
	Policy  policy.Evaluator

	// Blocklist optionally overrides Scanner/Policy's verdict with a
	// manually-set one (an admin's denylist/isolate action — see
	// BlocklistChecker's doc). Nil by default, meaning no override is
	// possible — an enterprise-only capability, unlike Scanner/Policy
	// this is checked unconditionally, at all three fetchMode call
	// sites — a cache hit (fetchMode), a cache_first-mode miss
	// (populate), and a direct-mode miss (fetchDirect) — since "prevent
	// further downloads" has to also stop an artifact that was already
	// cached before it was blocked, and fetch_mode is a performance
	// knob, not a governance bypass.
	Blocklist BlocklistChecker

	// Refusals optionally indexes every artifact a gate refuses (Blocklist,
	// Reputation, Age), since a refused pull never reaches Catalog. Nil
	// records nothing.
	Refusals RefusalRecorder

	// Reputation optionally gates a not-yet-fetched artifact's name for
	// typo-squatting/name-abuse risk — see ReputationChecker's doc and
	// the typosquatting design. Nil by default (no-op); checked before
	// Blocklist at all three call sites (see Blocklist's doc) since it's
	// pure in-memory string comparison, cheaper than any
	// BlocklistChecker implementation. Unlike Blocklist/Scanner/Policy's
	// fail-open error handling elsewhere in this file, a Reputation.Check
	// error fails secure — see checkReputation's doc comment.
	Reputation ReputationChecker

	// Age optionally enforces a minimum release age — see AgeChecker's
	// doc. Nil by default (no policy); checked after Blocklist at the
	// same three call sites, fail-secure on error.
	Age AgeChecker

	// Signatures optionally verifies the registry signature of each file as
	// it is cached and keeps the result with it. Present in every build,
	// nil by default (nothing verified); it never refuses a pull.
	Signatures *signature.Verifier

	// Signature optionally enforces the registry signature policy from the
	// records Signatures keeps — see SignatureChecker's doc. Nil by default
	// (no policy), an enterprise-only capability; fail-secure on error.
	Signature SignatureChecker

	// Attestation optionally enforces the build attestation policy from the
	// records Signatures keeps — see AttestationChecker's doc. Nil by default
	// (no policy), an enterprise-only capability; fail-secure on error.
	Attestation AttestationChecker

	// Jobs optionally requests SBOM generation after a docker/helm miss
	// clears the Scanner/Policy gate — see SBOMTrigger's doc. Nil by
	// default (no-op), an enterprise-only capability like Blocklist.
	Jobs SBOMTrigger

	// Catalog optionally records per-artifact cache metadata (checksums,
	// size, access stats) for search/inspect — see catalog.Recorder. Nil
	// by default (a no-op); every call site treats it as best-effort, so
	// a Recorder failing never fails the fetch it's recording.
	Catalog catalog.Recorder

	// tracer/cacheRequests/upstreamFetchDuration back the fetch path's
	// tracing and metrics — see WithObservability and observability.go.
	// Real no-op instruments by default (set in New via
	// defaultObservability), never nil, so every instrumented call site is
	// unconditional.
	tracer                trace.Tracer
	cacheRequests         metric.Int64Counter
	upstreamFetchDuration metric.Float64Histogram
	rateLimitWait         metric.Float64Histogram
	promoteDuration       metric.Float64Histogram
	backoffEvents         metric.Int64Counter
}

// Option configures optional Gateway behavior. See New.
type Option func(*Gateway)

// WithUpstreamRateLimit caps requests to each upstream to rps per second,
// with bursts up to burst. It overrides the package defaults
// (defaultUpstreamRate/defaultUpstreamBurst); pass rps <= 0 to disable
// rate limiting entirely (e.g. in tests).
func WithUpstreamRateLimit(rps float64, burst int) Option {
	return func(g *Gateway) {
		g.limiter = newUpstreamLimiter(rps, float64(burst))
	}
}

// WithUpstreamRateLimitBackend is WithUpstreamRateLimit, but against a
// caller-supplied ratelimit.Limiter instead of the default in-memory
// ratelimit.TokenBucket — e.g. a distributed one (an enterprise-only
// capability, see the architecture doc's "Extending kurra" section) so
// every HA replica shares one upstream budget instead of each enforcing
// its own. Whichever of
// WithUpstreamRateLimit/WithUpstreamRateLimitBackend is applied last wins,
// same as any other Option.
func WithUpstreamRateLimitBackend(backend ratelimit.Limiter, rps float64, burst int) Option {
	return func(g *Gateway) {
		g.limiter = newUpstreamLimiterWithBackend(backend, rps, float64(burst))
	}
}

// WithMetadataCacheSize bounds how many distinct tenant+artifact ETag+body
// entries FetchMetadataLive remembers at once — see metadataCache. Overrides
// defaultMetadataCacheSize.
func WithMetadataCacheSize(capacity int) Option {
	return func(g *Gateway) {
		maxBytes := g.metaCache.maxBytes
		g.metaCache = newMetadataCache(capacity)
		g.metaCache.maxBytes = maxBytes
	}
}

// WithMetadataCacheBytes bounds the total size of the bodies FetchMetadataLive
// remembers at once. Overrides defaultMetadataCacheBytes; <= 0 keeps it.
func WithMetadataCacheBytes(n int64) Option {
	return func(g *Gateway) {
		if n > 0 {
			g.metaCache.maxBytes = n
		}
	}
}

// WithEntitlement wires checker into Gateway.Entitlement — see that
// field's doc. Without this option, Gateway.QuotaDistributed (if set) is
// never consulted, same as every other optional Gateway field's
// "unset means off" default.
func WithEntitlement(checker entitlement.Checker) Option {
	return func(g *Gateway) {
		g.Entitlement = checker
	}
}

// New returns a Gateway over the given registry, resolving each tenant's
// store through buckets, and applies any options. With no
// WithUpstreamRateLimit option, upstream requests are still rate-limited,
// using package defaults — see defaultUpstreamRate.
func New(reg *registry.Manager, buckets BucketResolver, opts ...Option) *Gateway {
	g := &Gateway{
		Registry:  reg,
		Buckets:   buckets,
		inflight:  newSingleflightGroup(),
		limiter:   newUpstreamLimiter(defaultUpstreamRate, defaultUpstreamBurst),
		backoff:   newUpstreamBackoff(),
		metaGroup: newSingleflightGroup(),
		metaCache: newMetadataCache(defaultMetadataCacheSize),

		spoolBudget: newSpoolBudget(defaultSpoolBudgetBytes),
	}
	defaultObservability(g)
	for _, opt := range opts {
		opt(g)
	}
	return g
}

// markEcosystemActive is a nil-safe wrapper over Gateway.Counters — every
// existing caller/test that never sets Counters is unaffected.
func (g *Gateway) markEcosystemActive(ecosystem string) {
	if g.Counters != nil {
		g.Counters.MarkEcosystemActive(ecosystem)
	}
}

// Fetch resolves art for principal's tenant, serving from cache on
// a hit or fetching-and-caching on a miss. The bool return reports whether
// this was a cache hit, so the caller can record usage accordingly.
// Always uses FetchModeCacheFirst, ignoring Gateway.Settings — see
// FetchWithMode for a mode resolved from tenant/org policy.
func (g *Gateway) Fetch(ctx context.Context, principal auth.Principal, art registry.Artifact) (io.ReadCloser, bool, error) {
	adapter, ok := g.Registry.Adapter(art.Ecosystem)
	if !ok {
		return nil, false, ErrUnknownEcosystem
	}
	return g.fetchMode(ctx, principal, art, adapter, FetchModeCacheFirst)
}

// FetchWithAdapter is like Fetch, but uses adapter directly instead of
// looking one up in Registry by art.Ecosystem. For upstreams resolved
// dynamically per-request (see internal/api's OCI hostname dispatch)
// rather than registered once at startup — Registry's ecosystem→adapter
// map has only one slot per ecosystem name, which two different tenants'
// same-labeled ("docker"/"helm") upstreams would otherwise collide over.
// Always uses FetchModeCacheFirst, ignoring Gateway.Settings — see
// FetchWithAdapterAndMode.
func (g *Gateway) FetchWithAdapter(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, bool, error) {
	return g.fetchMode(ctx, principal, art, adapter, FetchModeCacheFirst)
}

// FetchWithMode is like Fetch, but resolves FetchMode from principal's
// tenant's effective settings (via Gateway.Settings) instead of always
// using FetchModeCacheFirst. Falls back to FetchModeCacheFirst if
// Gateway.Settings is nil or the lookup fails.
func (g *Gateway) FetchWithMode(ctx context.Context, principal auth.Principal, art registry.Artifact) (io.ReadCloser, bool, error) {
	adapter, ok := g.Registry.Adapter(art.Ecosystem)
	if !ok {
		return nil, false, ErrUnknownEcosystem
	}
	return g.fetchWithMode(ctx, principal, art, adapter)
}

// FetchWithAdapterAndMode combines FetchWithAdapter and FetchWithMode —
// see both.
func (g *Gateway) FetchWithAdapterAndMode(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, bool, error) {
	return g.fetchWithMode(ctx, principal, art, adapter)
}

// FetchWithAdapterMode is FetchWithAdapter with the fetch mode decided by the
// caller instead of the tenant's settings, for a registry that carries its
// own mode.
func (g *Gateway) FetchWithAdapterMode(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, mode FetchMode) (io.ReadCloser, bool, error) {
	return g.fetchMode(ctx, principal, art, adapter, mode)
}

func (g *Gateway) fetchWithMode(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, bool, error) {
	return g.fetchMode(ctx, principal, art, adapter, g.tenantFetchMode(ctx, principal, art))
}

// tenantFetchMode is the fetch mode principal's tenant's settings pick for
// art. A lookup error falls back to the safe default rather than failing the
// request — same posture as a credential lookup failure in fetchUpstream.
func (g *Gateway) tenantFetchMode(ctx context.Context, principal auth.Principal, art registry.Artifact) FetchMode {
	if g.Settings != nil {
		if settings, err := g.Settings.EffectiveSettings(ctx, principal.TenantID); err == nil {
			return ResolveFetchMode(settings, art.Ecosystem)
		}
	}
	return FetchModeCacheFirst
}

// fetchMode is deliver for a caller that always wants the bytes.
func (g *Gateway) fetchMode(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, mode FetchMode) (io.ReadCloser, bool, error) {
	d, err := g.deliver(ctx, principal, art, adapter, mode, DeliverOptions{})
	return d.Body, d.Hit, err
}

// deliver checks storage for art first (resolveHit: governance and the
// access record); on a miss, it either populates storage from adapter
// before serving (FetchModeCacheFirst) or streams upstream directly while
// populating storage in the background (FetchModeDirect) — see FetchMode's
// doc comment. Where opts allow, a cached object is answered with a
// presigned URL instead of its bytes; see DeliverOptions.
//
// FetchModeCacheFirst misses are coalesced through inflight, so N
// simultaneous requests for the same cold artifact (e.g. a CI fleet all
// restoring the same dependency at once) result in exactly one upstream
// fetch — the rest wait for it to land in storage, then read it from
// there like any other hit. FetchModeDirect deliberately does not
// coalesce — see fetchDirect.
func (g *Gateway) deliver(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, mode FetchMode, opts DeliverOptions) (Delivery, error) {
	// Tags ctx with the calling principal's organization so
	// internal/registry/transport.go's dial-time/redirect-time checks
	// (which run on one shared *http.Client with no other per-request
	// channel available) can consult that organization's
	// private-network allowlist, if any — see
	// netguard.ContextWithOrgID's doc and
	// the private network allowlist design. Every Fetch*/
	// FetchWithAdapter* entry point funnels through here, so tagging it
	// once at this single choke point covers all of them; fetchDirect/
	// populate below inherit it via the ctx (or context.WithoutCancel(ctx),
	// which preserves values) they're passed.
	ctx = netguard.ContextWithOrgID(ctx, principal.OrganizationID)
	g.markEcosystemActive(art.Ecosystem)
	var store storage.Store
	var key string
	if opts.Redirect {
		// A redirect needs the object's size, so it asks for it first.
		hit, found, err := g.resolveHit(ctx, principal, art, adapter)
		if err != nil {
			return Delivery{}, err
		}
		store, key = hit.Store, hit.Key
		if found {
			if p, ok := g.presignForDelivery(ctx, store, key, hit.Size, opts); ok {
				return Delivery{Hit: true, Redirect: &p}, nil
			}
			rc, err := store.Get(ctx, key)
			// An object deleted between the Stat and the Get (evicted, or a
			// failed write cleaned up) is served as the miss it now is.
			if !errors.Is(err, storage.ErrNotFound) {
				return Delivery{Body: rc, Hit: true}, err
			}
		}
	} else {
		// A stream needs nothing but the read, so it is the only request to
		// storage: the object either opens or is a miss. The controls run on
		// the open object before any of it is returned.
		var err error
		if store, err = g.storageFor(ctx, principal.TenantID); err != nil {
			return Delivery{}, err
		}
		key = storageKey(principal, art)
		rc, err := store.Get(ctx, key)
		switch {
		case err == nil:
			if err := g.clearHit(ctx, principal, art, key, adapter); err != nil {
				_ = rc.Close()
				return Delivery{}, err
			}
			return Delivery{Body: rc, Hit: true}, nil
		case !errors.Is(err, storage.ErrNotFound):
			return Delivery{}, fmt.Errorf("cache: check storage: %w", err)
		}
	}
	recordCacheResult(ctx, g, art.Ecosystem, false)

	if mode == FetchModeDirect {
		// The bytes are on their way to the client as they are stored;
		// there is nothing to redirect to yet.
		rc, err := g.fetchDirect(ctx, principal, store, key, art, adapter)
		return Delivery{Body: rc}, err
	}

	// context.WithoutCancel(ctx), not ctx itself or context.Background():
	// populate may be serving several coalesced callers at once (see
	// inflight below), so one of them disconnecting shouldn't abort the
	// fetch out from under the others — but it keeps ctx's real trace
	// context (values, including the active span), just not its
	// Done()/cancellation. populate's own span therefore becomes a real
	// child of the triggering request's span, same trace ID, rather than
	// an independently-rooted trace merely linked back to it. Only the
	// caller that actually wins the singleflight race and triggers
	// populate is the one whose trace this ends up nested under — the
	// others just wait on it, contributing no span of their own. See
	// the architecture doc.
	populateCtx := context.WithoutCancel(ctx)
	if err := g.inflight.DoCtx(ctx, key, func() error {
		return g.populateShared(populateCtx, store, key, principal, art, adapter)
	}); err != nil {
		return Delivery{}, err
	}

	// The object exists now, stored by this request or by the one this waited
	// on. It is cleared against the policy as it stands now, like any other
	// stored object, so a request that waited is held to the same controls
	// as one that did not. A cache_first miss may then redirect like a hit.
	if err := g.clearToServe(ctx, principal, art, key, adapter); err != nil {
		return Delivery{}, err
	}
	if opts.Redirect {
		if size, ok, err := statKey(ctx, store, key); err == nil && ok {
			if p, ok := g.presignForDelivery(ctx, store, key, size, opts); ok {
				return Delivery{Redirect: &p}, nil
			}
		}
	}
	rc, err := store.Get(ctx, key)
	return Delivery{Body: rc}, err
}

// populate fetches art from adapter and writes it to storage under key.
// ctx is fetchMode's context.WithoutCancel(ctx) — deliberately not the
// triggering caller's own request context: populate may be serving
// several coalesced callers at once (see fetchMode), and one of them
// disconnecting shouldn't abort the fetch out from under the others —
// nor discard work that's about to warm the cache for the next request
// anyway. WithoutCancel keeps everything else ctx carries, though,
// trace context included, so populate's own span nests as a real child
// of the triggering request's span — same trace ID — rather than an
// independently-rooted trace merely linked back to it: an operator
// following the trace ID from an HTTP response now sees the fetch that
// filled the cache (and, transitively, whatever it triggered — SBOM
// generation included) as part of the very same trace. See
// the architecture doc.
func (g *Gateway) populate(ctx context.Context, store storage.Store, key string, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (err error) {
	ctx, span := g.tracer.Start(ctx, "cache.populate", trace.WithAttributes(
		attribute.String("ecosystem", art.Ecosystem),
		attribute.String("tenant_id", principal.TenantID),
	))
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()

	// Re-check: a prior populate for this exact key may have completed
	// (and been evicted from inflight) between fetch's own Exists check
	// and this goroutine winning the singleflight race.
	exists, err := store.Exists(ctx, key)
	if err != nil {
		return fmt.Errorf("cache: check storage: %w", err)
	}
	if exists {
		return nil
	}

	// Checked before spending an upstream fetch on an artifact that's
	// just going to be rejected anyway — unlike the Scanner+Policy gate
	// below, neither of these depends on the artifact's content.
	// Reputation runs first: it's pure in-memory string comparison,
	// cheaper than any BlocklistChecker implementation.
	if err := g.checkNameGates(ctx, principal, art, adapter); err != nil {
		return err
	}
	art, err = g.withExpectedDigest(ctx, principal, art, adapter)
	if err != nil {
		return err
	}

	upstream, err := g.fetchUpstream(ctx, principal, art, adapter)
	if err != nil {
		return fmt.Errorf("cache: fetch upstream: %w", err)
	}
	upstream = g.withIdleTimeout(upstream)
	defer func() { _ = upstream.Close() }()

	// Hashed once, uniformly, regardless of ecosystem — every fetched
	// artifact already streams through here on its way to storage, so
	// there's nothing ecosystem-specific to key the hashing off of. Only
	// meaningful once store.Put has read tee to completion below.
	h256, h1, h512 := sha256.New(), sha1.New(), sha512.New() //nolint:gosec // see the crypto/sha1 import comment // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	hashes := io.MultiWriter(h256, h1, h512)
	// A file judged on its own bytes is also copied to a temp file as it passes.
	spool := g.newSpoolFor(adapter, art)
	defer spool.Close()
	if spool != nil {
		hashes = io.MultiWriter(hashes, spool)
	}
	tee := io.TeeReader(upstream, hashes)

	// The bytes are written under a name nothing serves from and only take
	// key once every check below has passed, so no request can be handed a
	// file that is about to be refused, and a refused file whose removal
	// fails is still never served.
	staged := pendingKey(key)
	promoted := false
	defer func() {
		if !promoted {
			if derr := store.Delete(ctx, staged); derr != nil {
				slog.ErrorContext(ctx, "could not remove a staged file", "ecosystem", art.Ecosystem, "tenant_id", principal.TenantID, "key", staged, "err", derr)
			}
		}
	}()

	size, err := store.Put(ctx, staged, tee)
	if err != nil {
		return fmt.Errorf("cache: write storage: %w", err)
	}

	err = checkSHA256(art, h256.Sum(nil))
	if err == nil {
		err = checkSHA512(art, h512.Sum(nil))
	}
	if err != nil {
		slog.ErrorContext(ctx, "upstream bytes failed integrity check, not cached", "ecosystem", art.Ecosystem, "name", art.Name, "tenant_id", principal.TenantID, "upstream_id", art.UpstreamID, "err", err)
		return err
	}

	if g.Scanner != nil && g.Policy != nil {
		if err := g.gate(ctx, principal, store, staged, art); err != nil {
			return err
		}
		g.resolveRefusals(ctx, principal, art, policy.GateScan)
	}

	// The bytes now match the digest the upstream signed, so the signature
	// judged here covers exactly what was stored. A policy refusal removes
	// the file before it gets a catalog row.
	sig, judged := g.verifySignature(ctx, principal, art, adapter, spool)
	var fresh *signature.Record
	if judged {
		fresh = &sig
	}
	if err := g.checkSignature(ctx, principal, art, key, adapter, fresh); err != nil {
		return err
	}
	// The build attestation is a second record where the adapter also has a
	// registry signature; where it is the adapter's only verification it is the
	// record judged above.
	att, attJudged := g.verifyAttestation(ctx, art, adapter, spool)
	freshAtt := fresh
	if attJudged {
		freshAtt = &att
	}
	if err := g.checkAttestation(ctx, principal, art, key, adapter, freshAtt); err != nil {
		return err
	}

	// A package's own file can say what its name does not (an RPM's or
	// Alpine package's source package, a .deb's epoch), and advisories are
	// filed against that. The check made before the fetch had only the name,
	// so it is made again with what the file states, before the first client
	// is served; a refused package is not kept.
	facts := described(ctx, adapter, art, spool)
	if facts.CatalogSource != "" || facts.CatalogVersion != "" || facts.FactsUnreadable {
		if err := g.checkBlocklist(ctx, principal, facts); err != nil {
			return err
		}
	}
	if err := g.promote(ctx, store, staged, key, art.Ecosystem); err != nil {
		return fmt.Errorf("cache: write storage: %w", err)
	}
	promoted = true

	// Only docker/helm ever warrant an SBOM — every other ecosystem's
	// adapter never sets g.Jobs to anything but nil in the first place,
	// but the ecosystem check is cheap enough to keep here too rather
	// than trust that alone. See SBOMTrigger's doc for why art's own
	// content (a blob vs. a manifest) is enterprise/sbom's call, not
	// this package's.
	if g.Jobs != nil && (art.Ecosystem == "docker" || art.Ecosystem == "helm") {
		g.Jobs.Trigger(ctx, principal, art)
	}

	if g.Catalog != nil {
		sha256Hex := hex.EncodeToString(h256.Sum(nil))
		sha1Hex := hex.EncodeToString(h1.Sum(nil))
		sri := "sha512-" + base64.StdEncoding.EncodeToString(h512.Sum(nil))
		g.reportDigestChange(ctx, principal, art, key, sha256Hex)
		if err := g.Catalog.RecordCache(ctx, principal.TenantID, key, catalogArtifact(facts), size, sha256Hex, sha1Hex, sri); err != nil {
			recordBestEffortError(ctx, err)
		}
	}
	// After the catalog row exists: the record is kept on it.
	if judged {
		g.saveSignature(ctx, principal, key, sig)
	}
	if attJudged {
		g.saveAttestation(ctx, principal, key, att)
	}
	return nil
}

// PopulateFromBytes is populate's tail (store, hash, RecordCache) for a
// caller that already has art's full body in hand rather than an
// io.Reader to fetch from an adapter — the only caller today is
// internal/api's ociProxyGetAuthenticated, for its tag-addressed
// manifest branch. A tag-addressed OCI/Helm manifest has to be relayed
// to the client live as it's read from upstream, since the digest it
// resolves to (and therefore whether it's even cacheable, or blocked)
// isn't known until the body has already arrived — see that function's
// doc — so it can't go through Fetch/FetchWithMode the way every
// digest-addressed manifest and every blob already does. Without this,
// a tag-only-resolved manifest never gets a catalog row at all, which
// silently starves everything keyed on one: the console's artifact
// detail lookup (checksums, Download, Governance, Vulnerabilities/
// Attestations placeholders) 404s for it even though the manifest is
// sitting right there in storage under its own digest.
//
// Idempotent — a no-op once key already exists, since a concurrent
// digest-addressed fetch of the very same manifest (or a second tag
// pointing at it) may have already populated it; re-hashing and
// re-writing an identical blob would be redundant work, not a
// correctness fix. Same graceful-degradation posture as populate's own
// Catalog.RecordCache call: a Catalog error here is recorded on the
// span, never returned to the caller, since a bookkeeping failure must
// never turn an already-relayed-to-the-client response into a visible
// error somewhere else. Does not itself check Blocklist — by the time
// body is in hand it has already been streamed to the client, so
// there's nothing left to refuse; the caller checks Blocklist before
// ever requesting it (see ociProxyGetAuthenticated).
func (g *Gateway) PopulateFromBytes(ctx context.Context, principal auth.Principal, art registry.Artifact, body []byte) error {
	return g.storeFromBytes(ctx, principal, art, body, false)
}

// PutFromBytes is PopulateFromBytes that overwrites an existing key. For a
// hosted publish that already holds its database claim on art:
// anything already at the key is an orphan of
// an earlier failed attempt, not a copy of body, and must not be served.
func (g *Gateway) PutFromBytes(ctx context.Context, principal auth.Principal, art registry.Artifact, body []byte) error {
	return g.storeFromBytes(ctx, principal, art, body, true)
}

// BlobInfo describes a blob the caller already checksummed while streaming it.
type BlobInfo struct {
	Size   int64
	SHA256 string // hex
	SHA1   string // hex
	SRI    string // "sha512-<base64>"
}

// catalogArtifact is art as its catalog row records it: an npm, PyPI or
// RubyGems file's version lives only in its file name, so it is filled in
// here rather than on art itself, whose empty Version keeps the storage
// key unchanged.
func catalogArtifact(art registry.Artifact) registry.Artifact {
	if art.Name == "" {
		art.Name = art.CatalogName
	}
	if art.CatalogVersion != "" {
		art.Version = art.CatalogVersion
	}
	if art.Version != "" {
		return art
	}
	switch art.Ecosystem {
	case "npm":
		if v, ok := npm.TarballVersion(art.Name, art.Path); ok {
			art.Version = v
		}
	case "pypi":
		// A .metadata or .asc sibling belongs to the same version as the
		// file it describes.
		p := strings.TrimSuffix(strings.TrimSuffix(art.Path, ".metadata"), ".asc")
		if v, ok := advisory.VersionFromPyPIFilename(art.Name, p); ok {
			art.Version = v
		}
	case "rubygems":
		if v, ok := (&rubygems.Adapter{}).ReleaseVersion(art); ok {
			// A platform gem's file name appends the platform after a hyphen,
			// which a gem version never contains.
			art.Version, _, _ = strings.Cut(v, "-")
		}
	}
	return art
}

// PutBlob streams r to art's key, for content-addressed keys where the key
// names the bytes. An object already at the key is taken to be the same
// bytes and left alone, and a failed write never deletes the key, because
// another upload of identical content may rely on it. The catalog row is
// recorded either way.
func (g *Gateway) PutBlob(ctx context.Context, principal auth.Principal, art registry.Artifact, r io.Reader, info BlobInfo) error {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return err
	}
	key := storageKey(principal, art)

	exists, err := store.Exists(ctx, key)
	if err != nil {
		return fmt.Errorf("cache: check storage: %w", err)
	}
	if !exists {
		if _, err := store.Put(ctx, key, r); err != nil {
			return fmt.Errorf("cache: write storage: %w", err)
		}
	}
	if g.Catalog != nil {
		if err := g.Catalog.RecordCache(ctx, principal.TenantID, key, catalogArtifact(art), info.Size, info.SHA256, info.SHA1, info.SRI); err != nil {
			recordBestEffortError(ctx, err)
		}
	}
	return nil
}

func (g *Gateway) storeFromBytes(ctx context.Context, principal auth.Principal, art registry.Artifact, body []byte, overwrite bool) error {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return err
	}
	key := storageKey(principal, art)

	if !overwrite {
		exists, err := store.Exists(ctx, key)
		if err != nil {
			return fmt.Errorf("cache: check storage: %w", err)
		}
		if exists {
			return nil
		}
	}

	sum256 := sha256.Sum256(body)
	if err := checkSHA256(art, sum256[:]); err != nil {
		return err
	}

	size, err := store.Put(ctx, key, bytes.NewReader(body))
	if err != nil {
		_ = store.Delete(ctx, key) // best-effort: don't leave a truncated entry behind, masquerading as a valid hit
		return fmt.Errorf("cache: write storage: %w", err)
	}

	if g.Catalog != nil {
		sum1 := sha1.Sum(body) //nolint:gosec // same posture as populate's own sha1 use above — checksum display parity, not a security boundary // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
		sum512 := sha512.Sum512(body)
		sha256Hex := hex.EncodeToString(sum256[:])
		sha1Hex := hex.EncodeToString(sum1[:])
		sri := "sha512-" + base64.StdEncoding.EncodeToString(sum512[:])
		if err := g.Catalog.RecordCache(ctx, principal.TenantID, key, catalogArtifact(art), size, sha256Hex, sha1Hex, sri); err != nil {
			recordBestEffortError(ctx, err)
		}
	}
	return nil
}

// CheckReputation runs art's name through Gateway.Reputation, if
// configured, and returns the full Verdict — including a Warn
// ("suspicious") decision, which internal/api surfaces as a response
// header rather than a hard block (see the typosquatting design). This is the
// entry point internal/api's ecosystem handlers call directly, before
// Fetch/FetchWithMode ever runs, so they have the full Verdict to act
// on; checkReputation (below) is the same check applied internally, as
// defense-in-depth, but only ever treats Block as fatal. Returns
// policy.Allow, nil when Reputation is nil.
func (g *Gateway) CheckReputation(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if g.Reputation == nil {
		return policy.Verdict{Decision: policy.Allow}, nil
	}
	ctx, span := g.tracer.Start(ctx, "cache.check_reputation", trace.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
	defer span.End()

	verdict, err := g.Reputation.Check(ctx, principal, art)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return verdict, err
	}
	span.SetAttributes(attribute.String("reputation.decision", verdict.Decision.String()))
	return verdict, nil
}

// checkReputation runs art through Gateway.Reputation, if configured,
// before art is ever fetched from or served out of storage, returning
// ErrReputationBlocked on a Block verdict or a Check error alike.
//
// Deliberately fail-secure — the opposite of checkBlocklist's fail-open
// posture just below, and of every other optional-gate error handling in
// this file (Catalog, credential/settings lookups in fetchUpstream): a
// typo-squat detector that silently disables itself on error is worse
// than one that never existed. See the typosquatting design's "Fail-secure is a
// deliberate deviation from this repo's norm" section before changing
// this to match checkBlocklist for consistency's sake — that would
// silently reopen the exact hole this gate exists to close. A Warn
// verdict is not fatal here (see CheckReputation's doc for where that's
// handled) since there's no HTTP context at this layer to attach a
// warning to, and no reason to fail a request policy says should still
// be served.
func (g *Gateway) checkReputation(ctx context.Context, principal auth.Principal, art registry.Artifact) error {
	if g.Reputation == nil {
		return nil
	}
	ctx, span := g.tracer.Start(ctx, "cache.check_reputation", trace.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
	defer span.End()

	verdict, err := g.Reputation.Check(ctx, principal, art)
	if err != nil {
		span.SetAttributes(attribute.String("reputation.decision", policy.Block.String()))
		span.SetStatus(codes.Error, "reputation check failed")
		verdict = policy.Verdict{Decision: policy.Block, Reasons: []string{"reputation check failed: " + err.Error()}}
		g.recordRefusal(ctx, principal, art, verdict, policy.GateReputation)
		return &ErrReputationBlocked{Artifact: art, Verdict: verdict}
	}
	span.SetAttributes(attribute.String("reputation.decision", verdict.Decision.String()))
	if verdict.Decision == policy.Block {
		span.SetStatus(codes.Error, "blocked")
		g.recordRefusal(ctx, principal, art, verdict, policy.GateReputation)
		return &ErrReputationBlocked{Artifact: art, Verdict: verdict}
	}
	return nil
}

// checkBlocklist runs art through Gateway.Blocklist, if configured,
// returning ErrArtifactBlocked when the verdict isn't policy.Allow. A
// Check error itself falls back to allow rather than failing the
// request — the same graceful-degradation posture fetchUpstream's
// credential/settings lookups already have elsewhere in this file, so an
// enterprise governance-store hiccup degrades to "ungated," not "every
// fetch fails."
func (g *Gateway) checkBlocklist(ctx context.Context, principal auth.Principal, art registry.Artifact) error {
	if g.Blocklist == nil {
		return nil
	}
	ctx, span := g.tracer.Start(ctx, "cache.check_blocklist", trace.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
	defer span.End()

	verdict, err := g.Blocklist.Check(ctx, principal, art)
	if err != nil {
		span.RecordError(err)
		// A lookup that cannot answer lets the request through, unless the
		// tenant asked for the stricter posture: an outage of the governance
		// store is not normally an outage of the registry.
		if g.governanceFailsClosed(ctx, principal) {
			span.SetAttributes(attribute.String("blocklist.fallback", "refuse"))
			return &ErrBlocklistUnavailable{Artifact: art}
		}
		span.SetAttributes(attribute.String("blocklist.fallback", "allow"))
		return nil
	}
	span.SetAttributes(attribute.String("blocklist.decision", verdict.Decision.String()))
	if verdict.Decision == policy.Block {
		span.SetStatus(codes.Error, "blocked")
		g.recordRefusal(ctx, principal, art, verdict, policy.GateGovernance)
		return &ErrArtifactBlocked{Artifact: art, Verdict: verdict}
	}
	return nil
}

// recordBestEffortError attaches err to ctx's current span, if any, without
// changing the span's status — for a failure (Catalog/Blocklist) that
// should be visible in tracing but must never fail the request it
// happened alongside. See recordCacheResult for the same
// "trace.SpanFromContext, tolerate a no-op span" pattern.
func recordBestEffortError(ctx context.Context, err error) {
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.RecordError(err)
	}
}

// gate runs the just-written key back through Scanner+Policy, deleting it
// and returning ErrArtifactBlocked if the verdict isn't policy.Allow.
// Only reached when both Scanner and Policy are configured (see populate)
// — only Allow serves the artifact.
func (g *Gateway) gate(ctx context.Context, principal auth.Principal, store storage.Store, key string, art registry.Artifact) (err error) {
	ctx, span := g.tracer.Start(ctx, "cache.gate", trace.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()

	rc, err := store.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("cache: read back for scan: %w", err)
	}
	defer func() { _ = rc.Close() }()

	report, err := g.Scanner.Scan(ctx, rc)
	if err != nil {
		return fmt.Errorf("cache: scan: %w", err)
	}
	span.SetAttributes(attribute.Int("gate.finding_count", len(report.Findings)))
	verdict, err := g.Policy.Evaluate(ctx, report)
	if err != nil {
		return fmt.Errorf("cache: policy evaluate: %w", err)
	}
	span.SetAttributes(attribute.String("gate.decision", verdict.Decision.String()))
	if verdict.Decision == policy.Block {
		g.recordRefusal(ctx, principal, art, verdict, policy.GateScan)
		return &ErrArtifactBlocked{Artifact: art, Verdict: verdict}
	}
	return nil
}

// fetchDirect streams adapter's response to the caller and to storage
// concurrently (io.Pipe + io.TeeReader), so the caller sees the first
// bytes immediately instead of waiting for the whole artifact to land on
// disk first. Deliberately does not go through inflight: fanning one
// upstream response out to N coalesced callers would need a broadcast
// reader, not just a wait/replay — a reasonable follow-up, not built here
// (see the architecture doc). Still rate-limited and credentialed exactly
// like populate. Never gated by Scanner/Policy — see FetchMode's doc
// comment: that gate needs the full artifact bytes before it can decide,
// which is the one tradeoff FetchModeDirect exists for.
//
// Reputation/Blocklist are a different story and are NOT skipped:
// checked here exactly like populate checks them, and for the same
// reason populate's own comment gives — neither depends on the
// artifact's content (a name/version lookup, not a scan), so there's no
// "caller already has the bytes" tradeoff excusing skipping them, and an
// isolated/denylisted artifact must not stream straight
// through just because this tenant's fetch_mode is "direct". Checked
// before spending rate-limit budget or an upstream credential on a
// fetch that's about to be rejected anyway, same ordering as populate.
func (g *Gateway) fetchDirect(ctx context.Context, principal auth.Principal, store storage.Store, key string, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, error) {
	if err := g.clearToServe(ctx, principal, art, "", adapter); err != nil {
		return nil, err
	}
	art, err := g.withExpectedDigest(ctx, principal, art, adapter)
	if err != nil {
		return nil, err
	}

	upstream, err := g.fetchUpstream(ctx, principal, art, adapter)
	if err != nil {
		return nil, fmt.Errorf("cache: fetch upstream: %w", err)
	}
	upstream = g.withIdleTimeout(upstream)

	pr, pw := io.Pipe()
	go func() {
		// Keeps ctx's values (the trace) but not its cancellation, like
		// populate: the request ends the moment the client has the last
		// byte, which is while the object store is still finishing this
		// write, and cancelling it then would leave nothing cached for the
		// next request. An incomplete download is still not stored — the
		// reader's Close hands the pipe the error that makes the Put fail.
		putCtx, span := g.tracer.Start(context.WithoutCancel(ctx), "cache.background_put", trace.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
		// Staged and promoted only once the whole body arrived intact, so an
		// aborted download never touches key (a late cleanup of it could
		// otherwise remove a good copy another request has stored since).
		staged := pendingKey(key)
		_, putErr := store.Put(putCtx, staged, pr)
		if putErr == nil {
			putErr = g.promote(putCtx, store, staged, key, art.Ecosystem)
		}
		if putErr != nil {
			span.RecordError(putErr)
			span.SetStatus(codes.Error, putErr.Error())
			_ = store.Delete(putCtx, staged)
		}
		span.End()
		_ = pr.CloseWithError(putErr) // unblock a writer stuck on a Put that returned early
	}()

	t := &teeReadCloser{upstream: upstream, pw: pw}
	if art.ExpectedSHA256 == "" && art.ExpectedSHA512 == "" {
		t.tee = io.TeeReader(upstream, pw)
	} else {
		// Verified at EOF: a mismatch surfaces as the final read's error, so
		// the background Put aborts (Close passes it to the pipe) and
		// nothing is cached.
		h256, h512 := sha256.New(), sha512.New()
		t.tee = io.TeeReader(upstream, io.MultiWriter(pw, h256, h512))
		t.verify = func() error {
			if err := checkSHA256(art, h256.Sum(nil)); err != nil {
				return err
			}
			return checkSHA512(art, h512.Sum(nil))
		}
	}
	return t, nil
}

// teeReadCloser is fetchDirect's returned io.ReadCloser: reads come from
// upstream, tee'd into pw (the background Storage.Put's source) as they
// go. Close must tell pw whether the read side finished cleanly (a real
// io.EOF) or not (an early Close, or a real read/write error) — reusing
// pw.Close's ordinary EOF for an incomplete read would let the background
// Put treat a truncated stream as a complete, validly-cached artifact.
type teeReadCloser struct {
	tee      io.Reader
	upstream io.Closer
	pw       *io.PipeWriter
	doneErr  error
	verify   func() error // optional end-of-stream integrity check
}

func (t *teeReadCloser) Read(p []byte) (int, error) {
	n, err := t.tee.Read(p)
	if err == io.EOF && t.verify != nil {
		if verr := t.verify(); verr != nil {
			err = verr
		}
	}
	if err != nil {
		t.doneErr = err
	}
	return n, err
}

func (t *teeReadCloser) Close() error {
	upstreamErr := t.upstream.Close()

	var pipeErr error
	if t.doneErr == io.EOF {
		pipeErr = t.pw.Close() // a clean, complete read — let the background Put see a normal EOF too
	} else {
		err := t.doneErr
		if err == nil {
			err = io.ErrClosedPipe // Close was called before the read ever finished (e.g. the caller gave up early)
		}
		pipeErr = t.pw.CloseWithError(err)
	}

	if upstreamErr != nil {
		return upstreamErr
	}
	return pipeErr
}

// fetchUpstream calls adapter.Fetch, or FetchWithCredential if adapter
// implements registry.CredentialedAdapter and art's mirror registry
// references an upstream credential — see internal/upstreamcred. No
// credential configured means an anonymous Fetch; a lookup error fails
// closed (see ResolveCredential).
//
// When Gateway.Quota is set, this also checks (and, via
// registry.WithQuotaObserver, updates) the tenant+upstream's last known
// upstream quota — see gatewayQuotaObserver.
//
// Wrapped in a span + upstream-fetch-duration histogram (label: ecosystem
// — bounded fixed set), shared by both fetch modes since both funnel
// through here. Nests as a normal child span when ctx is a real request
// context (fetchDirect's foreground call); becomes populate's own
// independently-rooted trace's child when ctx is populate's
// context.Background()-derived one — see populate's doc comment.
// SelectHealthTracker returns g.HealthDistributed if it's set and
// organizationID is entitled to entitlement.FeatureDistributedRuntime,
// else g.Health (which may itself be nil, meaning no tracker is
// configured at all) — same selection posture fetchUpstream already
// applies to Quota/QuotaDistributed below. Exported because internal/api
// needs this same selection both where health is recorded (gateway.go)
// and where it's read back (admin.go's listUpstreamsHandler), and
// shouldn't duplicate the entitlement check.
func (g *Gateway) SelectHealthTracker(ctx context.Context, organizationID string) HealthTracker {
	if g.HealthDistributed != nil && g.Entitlement != nil {
		if licensed, err := g.Entitlement.HasFeature(ctx, organizationID, entitlement.FeatureDistributedRuntime); err == nil && licensed {
			return g.HealthDistributed
		}
	}
	return g.Health
}

func (g *Gateway) fetchUpstream(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, error) {
	credAdapter, credentialed := adapter.(registry.CredentialedAdapter)
	call := UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Throttled: true, Anonymous: !credentialed}
	return CallUpstream(ctx, g, call, func(ctx context.Context, cred *registry.Credential) (rc io.ReadCloser, err error) {
		ctx, span := g.tracer.Start(ctx, "cache.fetch_upstream", trace.WithAttributes(
			attribute.String("ecosystem", art.Ecosystem),
			attribute.String("adapter", adapter.Name()),
			attribute.String("tenant_id", principal.TenantID),
		))
		start := time.Now()
		defer func() {
			g.upstreamFetchDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
			}
			span.End()
		}()
		if cred == nil {
			return adapter.Fetch(ctx, art)
		}
		return credAdapter.FetchWithCredential(ctx, art, *cred)
	})
}

// checkQuota refuses (ErrUpstreamQuotaExhausted) a call to an upstream whose
// quota is already known to be exhausted, and otherwise returns ctx carrying
// the observer that records the quota headers of the response. It does
// nothing when no quota tracker is configured.
func (g *Gateway) checkQuota(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (context.Context, error) {
	quota := g.Quota
	if g.QuotaDistributed != nil && g.Entitlement != nil {
		if licensed, err := g.Entitlement.HasFeature(ctx, principal.OrganizationID, entitlement.FeatureDistributedRuntime); err == nil && licensed {
			quota = g.QuotaDistributed
		}
		// An entitlement-lookup error falls back to the local default
		// already assigned above — never fail the request over this.
	}
	if quota == nil {
		return ctx, nil
	}
	key := g.quotaKeyFor(principal, art, adapter)
	if snap, ok, err := quota.Check(ctx, key); err == nil && ok && snap.Exhausted {
		return ctx, &ErrUpstreamQuotaExhausted{Artifact: art, Quota: snap}
	}
	return registry.WithQuotaObserver(ctx, gatewayQuotaObserver{quota: quota, key: key}), nil
}

// resolveCredential resolves the credential the mirror registry that art is
// fetched through references (art.UpstreamCredentialID). None configured is
// an anonymous fetch, (nil, nil); a configured one that cannot be resolved
// (missing, deleted, store or decrypt error) is ErrCredentialUnavailable and
// the caller must not contact the upstream (fail closed). Only CallUpstream
// reaches it, so every credentialed request passes the same protections.
func (g *Gateway) resolveCredential(ctx context.Context, principal auth.Principal, art registry.Artifact) (*registry.Credential, error) {
	if art.UpstreamCredentialID == "" {
		return nil, nil
	}
	if g.UpstreamCredentials == nil {
		return nil, fmt.Errorf("%w: no upstream credential store", ErrCredentialUnavailable)
	}
	resolved, err := g.UpstreamCredentials.Resolve(ctx, principal.TenantID, art.UpstreamCredentialID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCredentialUnavailable, err)
	}
	cred, err := toRegistryCredential(resolved.Scheme, resolved.Username, resolved.Secret)
	if err != nil {
		return nil, err
	}
	// Best effort and debounced inside the store: no database write on the
	// hot path, and never a reason to fail the fetch.
	if rec, ok := g.UpstreamCredentials.(upstreamcred.UsageRecorder); ok {
		rec.MarkUsed(principal.TenantID, art.UpstreamCredentialID)
	}
	return cred, nil
}

func toRegistryCredential(scheme, username, secret string) (*registry.Credential, error) {
	// registry.ApplyCredential silently sends nothing for an unknown
	// scheme, which would be an anonymous fetch in disguise.
	switch scheme {
	case "bearer", "basic", "raw":
	default:
		return nil, fmt.Errorf("%w: unsupported scheme %q", ErrCredentialUnavailable, scheme)
	}
	return &registry.Credential{
		Scheme:   scheme,
		Token:    secret,
		Username: username,
		Password: secret,
	}, nil
}

// WaitUpstream applies the same per-upstream rate-limit budget a cached
// fetch or FetchMetadataLive would, for a live-proxied route with no
// artifact-shaped cache key to fetch through either of those — npm's
// security-advisory endpoints (internal/api/npm.go) are the first
// caller.
func (g *Gateway) WaitUpstream(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
	start := time.Now()
	err := g.limiter.Wait(ctx, principal.TenantID, g.upstreamRateKey(art, adapter))
	g.rateLimitWait.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
	return err
}

// ProbeExists asks art's upstream, through adapter, whether it serves art's
// package name. It is read traffic charged like any other upstream request:
// it waits for the per-upstream rate-limit budget, stays away while the
// upstream is backing off, attaches the artifact's credential (failing closed
// when one is configured but cannot be resolved) and feeds the outcome back
// into the backoff window. An error means the upstream could not say.
func (g *Gateway) ProbeExists(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (bool, error) {
	prober, ok := adapter.(registry.ExistenceAdapter)
	if !ok {
		return false, fmt.Errorf("cache: adapter %s does not support existence probes", adapter.Name())
	}
	call := UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Throttled: true}
	return CallUpstream(ctx, g, call, func(ctx context.Context, cred *registry.Credential) (bool, error) {
		return prober.Exists(ctx, art, cred)
	})
}

// MetadataCached reports whether this gateway still holds the last
// live-proxied metadata document it fetched for art in the tenant's name. It
// is a record that the upstream served the name, kept in memory only.
func (g *Gateway) MetadataCached(principal auth.Principal, art registry.Artifact) bool {
	_, ok := g.metaCache.get(principal.TenantID + ":" + art.CacheKey())
	return ok
}

// CachedMetadataDoc is a live-proxied metadata document this gateway still
// holds in memory.
type CachedMetadataDoc struct {
	// Path is the artifact path the document was fetched for, relative to
	// the prefix it was found under.
	Path string
	Body []byte
}

// CachedMetadataUnder returns up to limit of the metadata documents this
// gateway still holds in memory for the tenant whose artifact cache key starts
// with keyPrefix (a registry's "<ecosystem>/<registry id>/"), most recently
// used first. Like MetadataCached it is a record of what clients fetched, kept
// in memory only.
func (g *Gateway) CachedMetadataUnder(principal auth.Principal, keyPrefix string, limit int) []CachedMetadataDoc {
	tenantPrefix := principal.TenantID + ":" + keyPrefix
	found := g.metaCache.withPrefix(tenantPrefix, limit)
	docs := make([]CachedMetadataDoc, 0, len(found))
	for key, v := range found {
		docs = append(docs, CachedMetadataDoc{Path: strings.TrimPrefix(key, tenantPrefix), Body: v.body})
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].Path < docs[j].Path })
	return docs
}

// FetchMetadataLive fetches art's metadata document straight from adapter
// — rate-limited against the same per-upstream budget as a cache miss and
// credentialed the same way (see ResolveCredential) — but never touches
// storage: for ecosystems whose metadata document is a live proxy rather
// than a cached artifact because it's mutable upstream state (npm's
// package doc — see the architecture doc's "Metadata is proxied live"
// decision and docs/npm/README.md). Returns the same status code, body,
// and content type the caller should relay: upstream's own on a fresh 200
// (or a non-200, relayed as-is), or a synthesized 200 with the last
// body+content-type FetchMetadataLive cached for this key when upstream
// confirms a 304. contentType is "" when adapter's FetchMetadata didn't
// report one (or none is cached yet on a 304 with nothing to fall back to)
// — callers with a fixed, known content type for their document (npm,
// PyPI) can ignore it; callers relaying whatever upstream actually sent
// (Maven, Cargo, the Go proxy) need it.
//
// Concurrent identical requests (same principal+art) are coalesced via
// metaGroup: the whole response is read into memory here anyway, so unlike
// the storage-miss path's inflight group, there's no streaming-to-disk
// hazard to avoid, and every coalesced caller needs the same fetched body
// back, not just to know the fetch succeeded — see singleflightDoValue.
// Runs on context.WithoutCancel(ctx) once past this point, same
// reasoning as populate: it may be serving several coalesced callers at
// once, so one of them disconnecting shouldn't abort it for the rest —
// but its span still nests as a real child of the triggering request's
// span (same trace ID), since WithoutCancel keeps ctx's trace context.
func (g *Gateway) FetchMetadataLive(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (statusCode int, body []byte, contentType string, err error) {
	res, err := g.FetchMetadataLiveStale(ctx, principal, art, adapter)
	if err != nil {
		return 0, nil, "", err
	}
	return res.StatusCode, res.Body, res.ContentType, nil
}

// MetadataResponse is FetchMetadataLiveStale's result. Stale is true when
// upstream was failing and Body is the last good copy for this tenant,
// Age old (RFC 9111 stale-if-error).
type MetadataResponse struct {
	StatusCode  int
	Body        []byte
	ContentType string
	// Link is the Link header of a paginated listing, when the adapter
	// reported one.
	Link  string
	Stale bool
	Age   time.Duration
}

// FetchMetadataLiveStale is FetchMetadataLive plus stale-if-error: when
// the upstream connection fails, times out, or answers 429/5xx and this
// tenant+artifact has a body older fetches left in metaCache no older than
// the stale TTL (WithMetadataStaleTTL, default defaultMetadataStaleTTL),
// that body is returned as a 200 with Stale set instead of the failure.
// Never stale for a 4xx: 404/410/401/403 drop the cached copy (the
// content was removed or access revoked). The key is tenant-scoped, so a
// copy never crosses tenants. Callers run their reputation/deny gate
// before this, so a denied name never reaches here. Handlers that want
// the RFC 9111 headers use SetStaleHeaders in internal/api.
func (g *Gateway) FetchMetadataLiveStale(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (MetadataResponse, error) {
	return g.fetchMetadataLive(ctx, principal, art, adapter, false)
}

// FetchMetadataLiveThrottled is FetchMetadataLiveStale for an upstream that
// throttles: it honours the same per-upstream backoff window as an artifact
// fetch. An upstream answer of 429 or 503 (the adapter reports it as a
// *registry.ErrUpstreamStatus carrying Retry-After) opens the window, and
// while it is open the upstream is not contacted: a stale copy is served when
// there is one, otherwise the error is an *ErrUpstreamBackoff. A later
// answer from the upstream closes the window.
func (g *Gateway) FetchMetadataLiveThrottled(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (MetadataResponse, error) {
	return g.fetchMetadataLive(ctx, principal, art, adapter, true)
}

func (g *Gateway) fetchMetadataLive(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, throttled bool) (MetadataResponse, error) {
	// See fetchMode's identical comment: this is FetchMetadataLive's own
	// adapter-touching entry point, not funneled through fetchMode, so it
	// needs the same org tag applied independently.
	ctx = netguard.ContextWithOrgID(ctx, principal.OrganizationID)
	if err := g.checkEcosystemEnabled(ctx, principal, art); err != nil {
		return MetadataResponse{}, err
	}
	g.markEcosystemActive(art.Ecosystem)
	metaAdapter, ok := adapter.(registry.MetadataAdapter)
	if !ok {
		return MetadataResponse{}, fmt.Errorf("cache: adapter %s does not support live metadata fetch", adapter.Name())
	}

	key := principal.TenantID + ":" + art.CacheKey()
	bgCtx := context.WithoutCancel(ctx)

	res, err := singleflightDoValue(ctx, g.metaGroup, key, func() (metaRes metaFetchResult, err error) {
		ctx, span := g.tracer.Start(bgCtx, "cache.fetch_metadata_live", trace.WithAttributes(
			attribute.String("ecosystem", art.Ecosystem),
			attribute.String("tenant_id", principal.TenantID),
		))
		defer func() {
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
			}
			span.End()
		}()

		cached, hasCached := g.metaCache.get(key)
		etag := ""
		if hasCached {
			etag = cached.etag
		}

		call := UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Throttled: throttled}
		fetched, err := CallUpstream(ctx, g, call, func(ctx context.Context, cred *registry.Credential) (registry.MetadataResult, error) {
			return metaAdapter.FetchMetadata(ctx, art, cred, etag)
		})
		if err != nil {
			// An upstream that asked to be left alone, or whose quota is
			// known to be spent, is not asked again for a document the last
			// good copy can answer.
			var backoff *ErrUpstreamBackoff
			var quotaErr *ErrUpstreamQuotaExhausted
			var busy *ErrUpstreamBusy
			switch {
			case errors.As(err, &busy):
				if r, ok := g.serveStale(ctx, key, art, cached, hasCached, http.StatusTooManyRequests, err); ok {
					return r, nil
				}
				return metaFetchResult{}, err
			case errors.As(err, &backoff):
				if r, ok := g.serveStale(ctx, key, art, cached, hasCached, backoff.StatusCode, err); ok {
					return r, nil
				}
				return metaFetchResult{}, err
			case errors.As(err, &quotaErr):
				if r, ok := g.serveStale(ctx, key, art, cached, hasCached, http.StatusTooManyRequests, err); ok {
					return r, nil
				}
				return metaFetchResult{}, err
			}
			var st *registry.ErrUpstreamStatus
			if errors.As(err, &st) {
				if staleStatus(st.StatusCode) {
					if r, ok := g.serveStale(ctx, key, art, cached, hasCached, st.StatusCode, err); ok {
						return r, nil
					}
				} else if goneStatus(st.StatusCode) {
					g.metaCache.delete(key)
				}
			} else if staleTransportErr(err) {
				if r, ok := g.serveStale(ctx, key, art, cached, hasCached, 0, err); ok {
					return r, nil
				}
			}
			return metaFetchResult{}, fmt.Errorf("cache: fetch metadata: %w", err)
		}

		if staleStatus(fetched.StatusCode) {
			if r, ok := g.serveStale(ctx, key, art, cached, hasCached, fetched.StatusCode, nil); ok {
				return r, nil
			}
		} else if goneStatus(fetched.StatusCode) {
			g.metaCache.delete(key)
		}

		if fetched.NotModified {
			if hasCached {
				cached.fetchedAt = time.Now()
				g.metaCache.set(key, cached)
				return metaFetchResult{statusCode: http.StatusOK, body: cached.body, contentType: cached.contentType, link: cached.link}, nil
			}
			// Upstream shouldn't 304 an unconditional request, but if it
			// does and there's nothing cached to fall back to, treat it
			// as an empty 200 rather than losing the response entirely.
			return metaFetchResult{statusCode: http.StatusOK}, nil
		}

		// Cached even without an ETag: it is the stale-if-error copy.
		if fetched.StatusCode == http.StatusOK {
			g.metaCache.set(key, cachedMetadata{etag: fetched.ETag, body: fetched.Body, contentType: fetched.ContentType, link: fetched.Link, fetchedAt: time.Now()})
		}
		return metaFetchResult{statusCode: fetched.StatusCode, body: fetched.Body, contentType: fetched.ContentType, link: fetched.Link}, nil
	})
	if err != nil {
		return MetadataResponse{}, err
	}
	return MetadataResponse{StatusCode: res.statusCode, Body: res.body, ContentType: res.contentType, Link: res.link, Stale: res.stale, Age: res.age}, nil
}

// metaFetchResult is FetchMetadataLive's singleflight-coalesced value —
// see its doc comment.
type metaFetchResult struct {
	statusCode  int
	body        []byte
	contentType string
	link        string
	stale       bool
	age         time.Duration
}

// defaultMetadataStaleTTL is how old a last-good metadata copy may be and
// still be served when upstream is failing (WithMetadataStaleTTL).
const defaultMetadataStaleTTL = 24 * time.Hour

// WithMetadataStaleTTL sets the maximum age of a metadata copy served
// stale-if-error during an upstream outage. Zero uses
// defaultMetadataStaleTTL (24h); negative disables stale-serve.
func WithMetadataStaleTTL(d time.Duration) Option {
	return func(g *Gateway) {
		g.metaStaleTTL = d
	}
}

// staleStatus reports upstream statuses that mean "upstream is unwell":
// 429 and every 5xx.
func staleStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= 500
}

// goneStatus reports statuses meaning the document was removed or access
// revoked; any cached copy must not be served afterwards.
func goneStatus(code int) bool {
	return code == http.StatusNotFound || code == http.StatusGone ||
		code == http.StatusUnauthorized || code == http.StatusForbidden
}

// staleTransportErr reports connection-level failures: refused/reset
// dials, DNS errors, timeouts, truncated reads.
func staleTransportErr(err error) bool {
	var opErr *net.OpError
	var dnsErr *net.DNSError
	return errors.As(err, &opErr) || errors.As(err, &dnsErr) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// serveStale returns the last good copy for key when one exists within
// the stale TTL, logging why upstream was bypassed.
func (g *Gateway) serveStale(ctx context.Context, key string, art registry.Artifact, cached cachedMetadata, hasCached bool, status int, cause error) (metaFetchResult, bool) {
	ttl := g.metaStaleTTL
	if ttl == 0 {
		ttl = defaultMetadataStaleTTL
	}
	if ttl < 0 || !hasCached || cached.fetchedAt.IsZero() {
		return metaFetchResult{}, false
	}
	age := time.Since(cached.fetchedAt)
	if age > ttl {
		g.metaCache.delete(key)
		return metaFetchResult{}, false
	}
	slog.WarnContext(ctx, "upstream metadata unavailable, serving stale copy",
		"ecosystem", art.Ecosystem, "name", art.Name, "upstream_status", status, "age", age.Round(time.Second), "err", cause)
	return metaFetchResult{statusCode: http.StatusOK, body: cached.body, contentType: cached.contentType, link: cached.link, stale: true, age: age}, true
}

// quotaKey scopes an upstream quota observation to one tenant+upstream.
// A tenant with no credential for the upstream fetches anonymously (see
// ResolveCredential), so its observation reflects the shared egress IP's
// quota, but is still tracked per tenant rather than shared across them.
func quotaKey(tenantID, upstream string) string {
	return "dockerhub-quota:" + tenantID + ":" + upstream
}

// quotaKeyFor is the quota key of a call. A mirror registry's calls are
// metered where the upstream meters them: per upstream credential when it
// has one, otherwise per upstream host for every tenant at once, because
// anonymous pulls draw on one budget per egress address that all of them
// share. Everything else is metered per tenant (see quotaKey).
func (g *Gateway) quotaKeyFor(principal auth.Principal, art registry.Artifact, adapter registry.Adapter) string {
	h, ok := adapter.(upstreamHoster)
	if !ok {
		return quotaKey(principal.TenantID, art.Ecosystem)
	}
	switch {
	case art.RegistryID != "" && art.UpstreamCredentialID != "":
		return "dockerhub-quota:credential:" + art.UpstreamCredentialID
	case art.RegistryID != "":
		return "dockerhub-quota:anonymous:" + h.UpstreamHost()
	}
	return quotaKey(principal.TenantID, h.UpstreamHost())
}

// gatewayQuotaObserver implements registry.QuotaObserver, delegating
// whatever a response's headers contain to quota's Observe — see
// UpstreamQuota's doc. Constructed fresh per fetchUpstream call.
type gatewayQuotaObserver struct {
	quota UpstreamQuota
	key   string
}

func (o gatewayQuotaObserver) ObserveQuota(headers http.Header) {
	// context.Background(), not the fetch's own ctx: a caller disconnecting
	// right as the response headers land shouldn't discard an observation
	// that's still useful for the next request — same reasoning populate
	// already applies to running the fetch itself on Background().
	o.quota.Observe(context.Background(), o.key, headers)
}

// upstreamHoster is implemented by adapters that front more than one real
// upstream host under the same registered name — currently just OCI,
// where Name() returns a shared ecosystem label ("docker"/"helm") across
// every tenant's independently-configured registry (see
// internal/registry/oci). Rate-limiting by Name() alone would lump all of
// those tenants' distinct upstreams into one shared bucket.
type upstreamHoster interface {
	UpstreamHost() string
}

// upstreamRateKey returns the key g.limiter should bucket art's fetch
// under: the adapter's specific upstream host if it knows one, falling
// back to its ecosystem name (fine for every adapter but OCI's, which has
// exactly one fixed upstream apiece). A mirror registry that authenticates
// with an upstream credential gets that credential's own budget, so two
// credentials for one upstream never wait on each other.
func (g *Gateway) upstreamRateKey(art registry.Artifact, adapter registry.Adapter) string {
	if h, ok := adapter.(upstreamHoster); ok {
		if art.RegistryID != "" && art.UpstreamCredentialID != "" {
			return h.UpstreamHost() + "#" + art.UpstreamCredentialID
		}
		return h.UpstreamHost()
	}
	return art.Ecosystem
}

// storageKey scopes an artifact's cache key to a tenant. art.CacheKey
// already folds in art.UpstreamID when set (see its doc comment) — needed
// so two different OCI upstreams configured by the same tenant don't
// collide on one cache entry for the same repo path.
func storageKey(principal auth.Principal, art registry.Artifact) string {
	if art.StorageKey != "" {
		return art.StorageKey
	}
	// An artifact of a registry lives under that registry's prefix, as every
	// other ecosystem's does, so removing the registry's content removes it.
	if art.RegistryID != "" {
		return fmt.Sprintf("%s/%s", art.RegistryID, art.CacheKey())
	}
	return fmt.Sprintf("%s/%s", principal.TenantID, art.CacheKey())
}
