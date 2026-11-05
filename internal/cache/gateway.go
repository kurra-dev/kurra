package cache

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/safego"
	"github.com/kurra-dev/kurra/internal/shardmap"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/telemetry"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// Gateway ties the adapters, storage, and tenancy layers together into the
// actual pull-through cache.
type Gateway struct {
	// releasedAtMemo remembers publish times read for display (ReleasedAt).
	releasedAtMu   sync.Mutex
	releasedAtMemo map[string]releasedAtEntry

	// fills holds the fill session of each storage key being fetched cold,
	// and of each committed a moment ago — see fillSession.
	fills *shardmap.Map[*fillSession]
	// tailOffUntil holds, for each storage key whose pinned fill did not
	// commit, until when its fills have no tail (see turnTailOff).
	tailOffUntil *shardmap.Map[time.Time]
	// limiter caps how often each upstream is hit, regardless of how many
	// distinct cold artifacts are being requested from it at once.
	limiter *upstreamLimiter
	// inflightCaps bound how many calls to each upstream are open at once.
	inflightCaps *upstreamInflight
	// backoff holds per tenant+upstream windows opened by 429/503 answers.
	backoff *upstreamBackoff

	// metaGroup coalesces concurrent FetchMetadataLive calls for the same
	// tenant+artifact into one upstream fetch — see that method. It
	// coalesces around a produced value (the fetched body), where fills
	// coalesce around a stored file.
	metaGroup *singleflightGroup
	// metaCache remembers the last ETag+body FetchMetadataLive saw per
	// tenant+artifact, so a later call can send If-None-Match — see
	// metadataCache's doc comment.
	metaCache *metadataCache
	// metaStaleTTL bounds stale-if-error serving — see WithMetadataStaleTTL.
	metaStaleTTL time.Duration
	// metaFresh and metaSWR are the freshness and stale-while-revalidate
	// windows of a metadata copy — see WithMetadataFreshness.
	metaFresh, metaSWR time.Duration
	// metaRevalidating holds the keys a background revalidation is running
	// for, so each runs once.
	metaRevalidating sync.Map
	// quotaInflight counts, per quota key, the reservations this replica has
	// on their way (*atomic.Int64).
	quotaInflight sync.Map
	// quotaProbes holds, per quota key, when its count may next be read again
	// while held at nothing left (*atomic.Int64, unix nanoseconds).
	quotaProbes sync.Map
	// stopCtx ends the Gateway's own background work — see WithStopContext.
	stopCtx context.Context

	// upstreamIdleTimeout bounds a stall in an upstream body — see
	// WithUpstreamIdleTimeout.
	upstreamIdleTimeout  time.Duration
	upstreamMinRate      int64
	upstreamMinRateGrace time.Duration
	upstreamMaxFetchTime time.Duration
	// storageWriteStall bounds a stall in a write of a fetched file to
	// storage — see WithStorageWriteStallTimeout.
	storageWriteStall time.Duration

	// upstreamMaxWait bounds the wait for the upstream rate limit — see
	// WithUpstreamMaxWait.
	upstreamMaxWait time.Duration

	// spoolBudget bounds the disk concurrent fetches use between them to hold
	// files while they are checked and served; nil is no limit — see
	// WithSpoolBudget. spoolDir and spoolMaxFile are where they are held and
	// the largest one held whole (WithSpoolDir, WithSpoolMaxFileBytes);
	// spoolWait how long a fill waits for room (WithSpoolWait); spoolServing
	// is the bytes held by committed files being read, counted against
	// serveBudget instead (WithSpoolServeBudget).
	spoolBudget  *spoolBudget
	serveBudget  *spoolBudget
	spoolDir     string
	spoolMaxFile int64
	spoolWait    time.Duration
	spoolServing atomic.Int64
	// directSlots counts the storage-direct fills running, shared by the
	// tenants; partWorkers bounds the parts one fill sends at once — see
	// WithFillParts.
	directSlots *tenantSlots
	partWorkers int
	// checkSlots counts the fills checking and committing, shared by the
	// tenants — see WithFillChecks. recordTimeout overrides
	// fillRecordTimeout, for tests.
	checkSlots    *tenantSlots
	recordTimeout time.Duration
	// spoolServeFor overrides how long a reader keeps a committed file's
	// spool (spoolServeFor), for tests.
	spoolServeFor time.Duration

	// Leaser, when set, makes the replicas of a deployment agree on who
	// fetches a cold artifact — see FetchLeaser. leaseTTL, leasePoll and
	// leaseRecheck override its timing, for tests.
	// OnDigestChange, when set, receives a DigestChange in place of the
	// default log line.
	OnDigestChange func(context.Context, DigestChange)
	digestChanges  metric.Int64Counter
	// reputationUnchecked counts names the reputation check let through
	// because it had nothing to compare them with (ReputationCoverage).
	reputationUnchecked metric.Int64Counter

	Leaser       FetchLeaser
	leaseTTL     time.Duration
	leasePoll    time.Duration
	leaseRecheck time.Duration

	// Pauses, when set, shares the throttle windows this replica opens with
	// the deployment's others — see PauseSharer and SharePauses.
	Pauses PauseSharer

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

	// Settings resolves a tenant's effective settings, for the controls
	// that read them (disabled ecosystems, fail-closed governance, content
	// verification). Nil reads every setting as unset.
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
	// off" posture as Blocklist/Reputation/Jobs/Catalog
	// below. Set via WithEntitlement.
	Entitlement entitlement.Checker

	// Health is the optional passive upstream-health hook — see
	// HealthTracker's doc. Nil (the default) means no health is ever
	// recorded or available — every existing caller/test is unaffected.
	// Unlike Quota (populated from an adapter's own observed response
	// headers), Health is recorded directly by internal/api's fetch call
	// sites, since the failure signal it needs (a genuine upstream error
	// vs. one of this package's own policy/quota decisions) is only
	// distinguishable after Deliver or FetchWithAdapter has
	// already returned.
	Health HealthTracker
	// HealthDistributed is Health's Valkey-backed alternative
	// (enterprise/health/valkey) — same Entitlement-gated selection
	// posture as QuotaDistributed (see that field's doc and
	// SelectHealthTracker). Nil unless enterprise + KURRA_VALKEY_ADDR is
	// configured.
	HealthDistributed HealthTracker

	// Blocklist optionally applies a manually-set verdict (an admin's
	// denylist/isolate action — see BlocklistChecker's doc). Nil by
	// default, meaning no override is possible — an enterprise-only
	// capability. It is checked unconditionally, at both of deliver's call
	// sites — a cache hit and a miss (populate) — since "prevent further
	// downloads" has to also stop an artifact that was already cached
	// before it was blocked.
	Blocklist BlocklistChecker

	// Refusals optionally indexes every artifact a gate refuses (Blocklist,
	// Reputation, Age), since a refused pull never reaches Catalog. Nil
	// records nothing.
	Refusals RefusalRecorder

	// Reputation optionally gates a not-yet-fetched artifact's name for
	// typo-squatting/name-abuse risk — see ReputationChecker's doc and
	// the typosquatting design. Nil by default (no-op); checked before
	// Blocklist at both call sites (see Blocklist's doc) since it's
	// pure in-memory string comparison, cheaper than any
	// BlocklistChecker implementation. Unlike Blocklist's
	// fail-open error handling elsewhere in this file, a Reputation.Check
	// error fails secure — see checkReputation's doc comment.
	Reputation ReputationChecker

	// Age optionally enforces a minimum release age — see AgeChecker's
	// doc. Nil by default (no policy); checked after Blocklist at the
	// same two call sites, fail-secure on error.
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
	// is cached — see SBOMTrigger's doc. Nil by default (no-op), an
	// enterprise-only capability like Blocklist.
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
	metadataRequests      metric.Int64Counter
	upstreamFetchDuration metric.Float64Histogram
	rateLimitWait         metric.Float64Histogram
	inflightWait          metric.Float64Histogram
	fqWait                metric.Float64Histogram
	fqLockWait            metric.Float64Histogram
	slotHeldWaiting       metric.Int64Counter
	promoteDuration       metric.Float64Histogram
	commitDuration        metric.Float64Histogram
	fillActive            metric.Int64UpDownCounter
	fillDuration          metric.Float64Histogram
	fillWait              metric.Float64Histogram
	fillSubscribers       metric.Int64Histogram
	spoolRefused          metric.Int64Counter
	refusals              metric.Int64Counter
	fillDiscarded         metric.Int64Counter
	spoolWriteDuration    metric.Float64Histogram
	backoffEvents         metric.Int64Counter
	// observed is set by WithObservability, so the dispatchers time their
	// lock waits only when something records them.
	observed bool

	// goroutines runs the work a fetch leaves behind after its response, such
	// as every coalesced fill. Never nil — see WithGoroutines.
	goroutines *safego.Group
	// fillStopCtx stops the coalesced fills when it ends — see
	// WithFillStopContext.
	fillStopCtx context.Context
}

// Option configures optional Gateway behavior. See New.
type Option func(*Gateway)

// WithUpstreamRateLimit caps each tenant's requests to each upstream to rps
// per second, with bursts up to burst, in each budget: artifact fetches, and
// metadata reads unless WithUpstreamMetadataRateLimit sets those apart (in
// either order). It overrides the package defaults
// (defaultUpstreamRate/defaultUpstreamBurst) and uses the in-memory backend;
// pass rps <= 0 to disable rate limiting (e.g. in tests).
func WithUpstreamRateLimit(rps float64, burst int) Option {
	return func(g *Gateway) {
		g.limiter.configure(ratelimit.NewTokenBucket(), rps, float64(burst))
	}
}

// WithUpstreamMetadataRateLimit gives metadata reads (UpstreamMetadata) their
// own rps and burst, apart from artifact fetches. rps <= 0 disables the
// metadata budget only.
func WithUpstreamMetadataRateLimit(rps float64, burst int) Option {
	return func(g *Gateway) {
		g.limiter.configureMetadata(rps, float64(burst))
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
		g.limiter.configure(backend, rps, float64(burst))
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

// WithGoroutines runs the Gateway's detached background work on g, so a
// shutdown can wait for it with g.Wait and a panic in it is logged and counted
// instead of ending the process. Without it the Gateway uses a private group
// that nothing waits on. A nil g is ignored.
func WithGoroutines(g *safego.Group) Option {
	return func(gw *Gateway) {
		if g != nil {
			gw.goroutines = g
		}
	}
}

// WithFillStopContext stops the coalesced fills (a cold file, a live metadata
// document) still running when ctx ends. A fill runs apart from the requests
// waiting on it and may outlive them all, so a server ends ctx once its
// listeners have drained, not when shutdown begins. Without it fills are never
// stopped. A nil ctx is ignored.
func WithFillStopContext(ctx context.Context) Option {
	return func(g *Gateway) {
		if ctx != nil {
			g.fillStopCtx = ctx
		}
	}
}

// goDetached starts a coalesced fill on g's goroutines under name, stopped by
// g's fill stop context. Both are read per fill.
func (g *Gateway) goDetached(name string) func(ctx context.Context, fn func(context.Context)) {
	return func(ctx context.Context, fn func(context.Context)) {
		goDetached(g.goroutines, name, g.fillStopCtx, ctx, fn)
	}
}

// New returns a Gateway that resolves each tenant's store through buckets,
// and applies any options. With no WithUpstreamRateLimit option, upstream
// requests are still rate-limited, using package defaults — see
// defaultUpstreamRate — and the in-flight caps apply their defaults unless
// WithUpstreamInflight, WithUpstreamInflightTotal and WithUpstreamHostLimits
// set them.
func New(buckets BucketResolver, opts ...Option) *Gateway {
	g := &Gateway{
		Buckets:     buckets,
		limiter:     newUpstreamLimiter(defaultUpstreamRate, defaultUpstreamBurst),
		backoff:     newUpstreamBackoff(),
		metaCache:   newMetadataCache(defaultMetadataCacheSize),
		stopCtx:     context.Background(),
		fillStopCtx: context.Background(),

		inflightCaps: newUpstreamInflight(),

		fills:        shardmap.New[*fillSession](shardmap.DefaultShards),
		tailOffUntil: shardmap.New[time.Time](shardmap.DefaultShards),
		spoolBudget:  newSpoolBudget(defaultSpoolBudgetBytes),
		serveBudget:  newSpoolBudget(defaultSpoolServeBudgetBytes),
		spoolMaxFile: defaultSpoolMaxFileBytes,
		directSlots:  newTenantSlots(StorageDirectFillsFor(debug.SetMemoryLimit(-1), DefaultFillPartBytes)),
		partWorkers:  defaultPartWorkers,
		checkSlots:   newTenantSlots(defaultFillChecksFor(runtime.GOMAXPROCS(0))),
		goroutines:   safego.NewGroup(slog.Default(), nil),
	}
	g.metaGroup = newSingleflightGroupOn(g.goDetached("cache.metadata_fill"))
	defaultObservability(g)
	for _, opt := range opts {
		opt(g)
	}
	var lockWait func(kind string) func(time.Duration)
	if g.observed {
		lockWait = func(kind string) func(time.Duration) {
			attrs := metric.WithAttributes(attribute.String("dispatcher", kind))
			return func(d time.Duration) { g.fqLockWait.Record(context.Background(), d.Seconds(), attrs) }
		}
	}
	g.inflightCaps.start(lockWait)
	if g.inflightCaps.fair {
		g.inflightCaps.hosts.OnPause(g.pauseOpened)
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
