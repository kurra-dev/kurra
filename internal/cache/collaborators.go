package cache

import (
	"context"
	"net/http"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// The interfaces below are the optional collaborators a Gateway is wired with.
// Each is nil by default, which disables what it provides.

// SettingsResolver resolves a tenant's effective settings — satisfied by
// tenancy.CachedEffectiveSettings. A narrow seam so internal/cache doesn't
// need to depend on internal/org or internal/tenancy's Store types, just
// the one method it actually calls.
type SettingsResolver interface {
	EffectiveSettings(ctx context.Context, tenantID string) (map[string]any, error)
}

// ReputationChecker evaluates a not-yet-fetched artifact's name for
// typo-squatting/name-abuse risk — see the typosquatting design. Distinct from
// BlocklistChecker (a manual admin decision): this runs pre-fetch,
// on the name alone, at the same two call sites BlocklistChecker does —
// checkReputation is what enforces it, with an explicitly different
// (fail-secure) error posture than checkBlocklist's. The real
// implementation is internal/typosquat.Checker; nil here (the default)
// disables the gate entirely.
type ReputationChecker interface {
	Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error)
}

// ReputationCoverage is implemented by a ReputationChecker that knows which
// ecosystems it has names to compare against. For one it has none for, Check
// can only answer Allow, which says nothing about the name; the gateway, the
// API and the console use this to say so instead of reporting a clean result.
// A checker that does not implement it is taken to cover every ecosystem.
type ReputationCoverage interface {
	HasReputationData(ecosystem string) bool
}

// BlocklistChecker resolves a manual admin override for an artifact — the
// enterprise-only "denylist"/"isolate" governance capability (see
// the architecture doc's "Extending kurra" section). It is a direct
// admin decision, made from the artifact's name and version. A
// Verdict of policy.Allow (the default when nothing is configured) means
// no override is in effect.
//
// A non-nil error means the checker could not decide. The gateway turns it
// into the tenant's posture (refuse, or serve) and never reads it as an
// Allow. An implementation that combines several checkers must return the
// strongest Block it obtained as a verdict with a nil error, in preference
// to an error from another of them, and must not let a failed checker stop
// the others from being asked.
type BlocklistChecker interface {
	Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error)
}

// BlocklistVersionsChecker is a BlocklistChecker that can also judge many
// versions of art's package at once, as a listing needs: the verdict of each
// version is the one Check would give art with that Version, keyed by the
// version as given. Only verdicts other than Allow are returned; a version
// missing from the map is allowed.
type BlocklistVersionsChecker interface {
	CheckVersions(ctx context.Context, principal auth.Principal, art registry.Artifact, versions []string) (map[string]policy.Verdict, error)
}

// HostedBlocks is what the manual blocks refuse among one ecosystem's packages
// for a tenant, hosted or mirrored: what a hosted artifact is refused by, and
// all a mirror's listing is marked from. It serves documents that list every
// package of a registry at once, and listings too long to judge version by
// version.
type HostedBlocks interface {
	// Blocked returns the verdict refusing name at version, and whether
	// there is one.
	Blocked(name, version string) (policy.Verdict, bool)
	// Fingerprint changes whenever an answer of Blocked may have.
	Fingerprint() string
}

// BlocklistEcosystemChecker is a BlocklistChecker that can answer for every
// package of an ecosystem at once from the manual blocks: those of its hosted
// packages (hosted) or those of its mirrors' packages, which are overridden
// apart.
type BlocklistEcosystemChecker interface {
	HostedBlocks(ctx context.Context, principal auth.Principal, ecosystem string, hosted bool) (HostedBlocks, error)
}

// SBOMTrigger optionally requests SBOM generation for a freshly-cached
// docker/helm artifact, or the extraction of a homebrew bottle's embedded
// SBOM — see the SBOM design. Structural, not typed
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
	// ObservedAt is when an answer last reported the quota; zero when no
	// store says.
	ObservedAt time.Time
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

// QuotaLedger is an UpstreamQuota that counts units out as requests are sent,
// so requests sent together cannot spend past the last one, and sets its
// count from each answer without counting twice what is still on its way.
// Every refusal is an *ErrUpstreamQuotaExhausted, its Artifact left for the
// caller to fill in.
type QuotaLedger interface {
	UpstreamQuota
	// Admit is Reserve's check without taking a unit.
	Admit(ctx context.Context, key string, claim QuotaClaim) error
	// Reserve takes one unit of key for claim, in one step with the check
	// that claim may take it.
	Reserve(ctx context.Context, key string, claim QuotaClaim) (QuotaReservation, error)
	// Position is where key's count stands, for a request that takes no unit
	// but whose answer reports the quota.
	Position(ctx context.Context, key string) QuotaReservation
	// Settle ends a request of key: a reserved unit of one that was not sent
	// is given back, and its answer's headers set the count.
	Settle(ctx context.Context, key string, claim QuotaClaim, s QuotaSettlement)
}

// QuotaClaim is who takes a unit of a quota.
type QuotaClaim struct {
	Tenant string
	// Shared is a key every tenant draws on (an upstream's anonymous egress).
	Shared bool
}

// QuotaReservation is where one request stands in its quota's count.
type QuotaReservation struct {
	Seq, Settled, Bucket int64
	// Tracked is false when the ledger could not place the request.
	Tracked bool
}

// QuotaSettlement is how one request of a quota ended.
type QuotaSettlement struct {
	Reservation QuotaReservation
	// Reserved is whether it took a unit, Sent whether the upstream counted
	// it.
	Reserved, Sent bool
	// Inflight is how many of the key's reservations this replica has on
	// their way.
	Inflight int64
	// Headers are its answer's, nil for none.
	Headers http.Header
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

// HealthReasonRecorder is implemented by a HealthTracker that keeps why a key
// last failed, for a failure whose cause the caller knows. Optional: a
// tracker without it counts the failure and keeps no reason.
type HealthReasonRecorder interface {
	RecordFailureReason(ctx context.Context, key, reason string)
}

// HealthReasonCredentialRejected is the reason of a failure the upstream
// answered with 401 or 403: the credential kurra holds for it was refused.
const HealthReasonCredentialRejected = /* #nosec G101 -- a reason label, not a credential */ "credential_rejected"

// HealthSummary is a point-in-time rollup of one key's trailing-window
// samples.
type HealthSummary struct {
	Successes int
	Failures  int
	// Window is the tracker's configured window (e.g. 1h) — surfaced so a
	// caller can report it without hardcoding it a second time.
	Window time.Duration
	// Reason is the most recent failure reason recorded in the window, ""
	// when none was.
	Reason string
}

// Total is the number of samples HealthSummary covers.
func (s HealthSummary) Total() int { return s.Successes + s.Failures }
