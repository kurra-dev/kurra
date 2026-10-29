package cache

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// AgeVerdict is an AgeChecker's decision about one artifact.
type AgeVerdict struct {
	// Blocked is true when the artifact is too new, or its age is unknown
	// and the policy blocks unknown.
	Blocked bool
	// Reason says why, for the response and the logs.
	Reason string
	// ReleasedAt is the upstream publish time; zero when unknown.
	ReleasedAt time.Time
	// AvailableAt is when the artifact clears the policy; zero when that
	// can't be known (unknown release time).
	AvailableAt time.Time
	// FirstSeenAt is when this registry first saw the version, set when
	// Floored.
	FirstSeenAt time.Time
	// Floored is true when the policy counted from FirstSeenAt because the
	// upstream's publish time is one a publisher can choose.
	Floored bool
}

// ReleaseTimer looks up an artifact's upstream publish time through the
// adapter, credential and rate limit of the request being checked.
type ReleaseTimer interface {
	// Covered reports whether the adapter states release times at all.
	Covered() bool
	// Authority says who states the publish times; meaningful only when
	// Covered.
	Authority() registry.TimeAuthority
	// Version names the package version the artifact refers to. ok is false
	// when the adapter has no release times, or the artifact is not a
	// versioned package file: the policy does not cover it.
	Version() (version string, ok bool)
	// ReleaseTimes fetches the publish times of the artifact's package,
	// keyed by version.
	ReleaseTimes(ctx context.Context) (map[string]time.Time, error)
	// ReleaseTimesFor is ReleaseTimes for another version of the same
	// package, for an upstream that states one version per read.
	ReleaseTimesFor(ctx context.Context, version string) (map[string]time.Time, error)
}

// AgeRule decides which versions a metadata document should mark as refused.
// It is the listing-side half of the policy: AgeChecker refuses a download,
// the rule says in a listing which versions that will be, with the reason, so
// a client that reaches the refusal has already been told why.
type AgeRule interface {
	// Refusal returns why a version published at releasedAt (zero when
	// unknown) will be refused, or "" when it will not. It applies the same
	// decision as the download gate, exemptions and advisory fixes included,
	// and the reason names the policy's threshold.
	Refusal(ctx context.Context, version string, releasedAt time.Time) string
	// ReleaseTimes resolves publish times for versions a document lists
	// without them, from the store or upstream. A version it cannot resolve
	// is absent from the result.
	ReleaseTimes(ctx context.Context, versions []string) map[string]time.Time
}

// AgeRuler is implemented by an AgeChecker that can also filter listings.
// A nil rule means no filtering applies.
type AgeRuler interface {
	AgeRule(ctx context.Context, principal auth.Principal, art registry.Artifact, times ReleaseTimer) (AgeRule, error)
}

// AgeState names how the minimum release age policy treats one artifact, for
// display.
type AgeState string

const (
	// AgeAllowed: within policy (old enough, or waived).
	AgeAllowed AgeState = "allowed"
	// AgeBlocked: too new; the download is refused until AvailableAt.
	AgeBlocked AgeState = "blocked"
	// AgeUnknown: the upstream gave no publish time; Blocked says whether
	// that stops the download.
	AgeUnknown AgeState = "unknown"
	// AgeNoPolicy: the feature is available but no minimum age is set.
	AgeNoPolicy AgeState = "no_policy"
	// AgeLocked: the organization lacks the feature.
	AgeLocked AgeState = "locked"
	// AgeNotApplicable: the ecosystem states no trustworthy publish time,
	// or the file is not a versioned release.
	AgeNotApplicable AgeState = "not_applicable"
)

// AgeExplanation is what AgeExplainer reports about one artifact.
type AgeExplanation struct {
	State  AgeState
	Reason string
	// Blocked is true when the policy stops the download.
	Blocked bool
	// PolicyAge is the effective minimum age; zero when there is no policy.
	PolicyAge   time.Duration
	ReleasedAt  time.Time
	AvailableAt time.Time
	// FirstSeenAt and Floored are as on AgeVerdict.
	FirstSeenAt time.Time
	Floored     bool
	// Waived says why a too-new artifact is allowed anyway.
	Waived string
}

// AgeExplainer is implemented by an AgeChecker that can say why it decides
// as it does, for the package detail screen.
type AgeExplainer interface {
	ExplainAge(ctx context.Context, principal auth.Principal, art registry.Artifact, times ReleaseTimer) (AgeExplanation, error)
}

// ExplainAge reports how the policy treats art. Without a checker that can
// explain (every OSS build) the feature is simply not available.
func (g *Gateway) ExplainAge(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (AgeExplanation, error) {
	explainer, ok := g.Age.(AgeExplainer)
	if !ok {
		return AgeExplanation{State: AgeLocked}, nil
	}
	return explainer.ExplainAge(ctx, principal, art, &adapterReleaseTimer{g: g, principal: principal, art: art, adapter: adapter})
}

// Release times read for display are remembered briefly: a publish time never
// changes, and an upstream that has none is not asked again straight away.
const (
	releasedAtTTL        = 24 * time.Hour
	releasedAtUnknownTTL = 5 * time.Minute
	releasedAtMemoSize   = 5000
)

type releasedAtEntry struct {
	at      time.Time // zero: remembered as unknown
	expires time.Time
}

// ReleasedAt reads art's upstream publish time through its adapter, for
// display. It is not part of the policy, so it needs no licence; ok is false
// when the adapter states no times, the file is not a versioned release, or
// the upstream gave none. A lookup that fails is not remembered.
func (g *Gateway) ReleasedAt(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (at time.Time, ok bool) {
	ra, covered := adapter.(registry.ReleaseTimeAdapter)
	if !covered {
		return time.Time{}, false
	}
	key, keyed := ra.ReleaseVersion(art)
	if !keyed {
		return time.Time{}, false
	}
	memoKey := principal.TenantID + "\x00" + art.RegistryID + "\x00" + art.Ecosystem + "\x00" + art.Name + "\x00" + key
	if e, found := g.releasedAtGet(memoKey); found {
		return e.at, !e.at.IsZero()
	}

	times, err := (&adapterReleaseTimer{g: g, principal: principal, art: art, adapter: adapter}).ReleaseTimes(ctx)
	if err != nil {
		slog.WarnContext(ctx, "release time lookup failed", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
		return time.Time{}, false
	}
	at = times[key]
	g.releasedAtPut(memoKey, at)
	return at, !at.IsZero()
}

func (g *Gateway) releasedAtGet(key string) (releasedAtEntry, bool) {
	g.releasedAtMu.Lock()
	defer g.releasedAtMu.Unlock()
	e, ok := g.releasedAtMemo[key]
	if !ok || !time.Now().Before(e.expires) {
		delete(g.releasedAtMemo, key)
		return releasedAtEntry{}, false
	}
	return e, true
}

func (g *Gateway) releasedAtPut(key string, at time.Time) {
	g.releasedAtMu.Lock()
	defer g.releasedAtMu.Unlock()
	if g.releasedAtMemo == nil {
		g.releasedAtMemo = make(map[string]releasedAtEntry)
	}
	if _, exists := g.releasedAtMemo[key]; !exists && len(g.releasedAtMemo) >= releasedAtMemoSize {
		now := time.Now()
		for k, e := range g.releasedAtMemo {
			if !now.Before(e.expires) {
				delete(g.releasedAtMemo, k)
			}
		}
		for k := range g.releasedAtMemo {
			if len(g.releasedAtMemo) < releasedAtMemoSize-releasedAtMemoSize/10 {
				break
			}
			delete(g.releasedAtMemo, k)
		}
	}
	ttl := releasedAtTTL
	if at.IsZero() {
		ttl = releasedAtUnknownTTL
	}
	g.releasedAtMemo[key] = releasedAtEntry{at: at, expires: time.Now().Add(ttl)}
}

// MetadataAgeRule returns the rule for filtering art's package listing, or
// nil when none applies: no checker, an unlicensed organization, an
// ecosystem without release times, or no policy. Listing filtering is a
// convenience over the download gate, which still refuses what a document
// leaks, so a failure here serves the listing unfiltered.
func (g *Gateway) MetadataAgeRule(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) AgeRule {
	ruler, ok := g.Age.(AgeRuler)
	if !ok {
		return nil
	}
	timer := &adapterReleaseTimer{g: g, principal: principal, art: art, adapter: adapter}
	if !timer.Covered() {
		return nil
	}
	rule, err := ruler.AgeRule(ctx, principal, art, timer)
	if err != nil {
		slog.WarnContext(ctx, "minimum release age: serving the listing unfiltered", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
		return nil
	}
	return rule
}

// AgeChecker enforces a minimum release age on an artifact — the
// enterprise-only min-age policy. Like Reputation and Blocklist it is nil
// by default (no policy) and runs at all three fetch call sites, hit
// included: a threshold can be raised after an artifact was cached.
type AgeChecker interface {
	CheckAge(ctx context.Context, principal auth.Principal, art registry.Artifact, times ReleaseTimer) (AgeVerdict, error)
}

// ErrAgeBlocked is returned when Gateway.Age blocks an artifact for being
// too new, or for having no known release time.
type ErrAgeBlocked struct {
	Artifact registry.Artifact
	Verdict  AgeVerdict
}

func (e *ErrAgeBlocked) Error() string {
	reason := strings.TrimSpace(e.Verdict.Reason)
	if reason == "" {
		reason = "below the minimum release age"
	}
	return fmt.Sprintf("cache: artifact %s blocked: %s", e.Artifact.CacheKey(), reason)
}

// checkAge runs art through Gateway.Age, if configured. Fail-secure, like
// checkReputation: a checker that cannot decide blocks, since a control
// that silently opens on error does not hold.
func (g *Gateway) checkAge(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
	if g.Age == nil {
		return nil
	}
	ctx, span := g.tracer.Start(ctx, "cache.check_age", trace.WithAttributes(attribute.String("ecosystem", art.Ecosystem)))
	defer span.End()

	verdict, err := g.Age.CheckAge(ctx, principal, art, &adapterReleaseTimer{g: g, principal: principal, art: art, adapter: adapter})
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "age check failed")
		verdict = AgeVerdict{Blocked: true, Reason: "release age check failed"}
	}
	span.SetAttributes(attribute.Bool("age.blocked", verdict.Blocked))
	if verdict.Blocked {
		span.SetStatus(codes.Error, "blocked")
		g.recordAgeRefusal(ctx, principal, art, verdict)
		return &ErrAgeBlocked{Artifact: art, Verdict: verdict}
	}
	return nil
}

// adapterReleaseTimer is the ReleaseTimer for one request.
type adapterReleaseTimer struct {
	g         *Gateway
	principal auth.Principal
	art       registry.Artifact
	adapter   registry.Adapter
}

func (t *adapterReleaseTimer) Covered() bool {
	_, ok := t.adapter.(registry.ReleaseTimeAdapter)
	return ok
}

func (t *adapterReleaseTimer) Authority() registry.TimeAuthority {
	ra, ok := t.adapter.(registry.ReleaseTimeAdapter)
	if !ok {
		return registry.TimeUnspecified
	}
	return ra.ReleaseTimeAuthority()
}

func (t *adapterReleaseTimer) Version() (string, bool) {
	ra, ok := t.adapter.(registry.ReleaseTimeAdapter)
	if !ok {
		return "", false
	}
	return ra.ReleaseVersion(t.art)
}

// ReleaseTimes spends the same upstream budget a metadata fetch does: the
// per-upstream backoff window, the rate limit and the tenant's credential.
func (t *adapterReleaseTimer) ReleaseTimes(ctx context.Context) (map[string]time.Time, error) {
	return t.times(ctx, t.art)
}

func (t *adapterReleaseTimer) ReleaseTimesFor(ctx context.Context, version string) (map[string]time.Time, error) {
	art := t.art
	art.Version = version
	return t.times(ctx, art)
}

func (t *adapterReleaseTimer) times(ctx context.Context, art registry.Artifact) (map[string]time.Time, error) {
	ra, ok := t.adapter.(registry.ReleaseTimeAdapter)
	if !ok {
		return nil, fmt.Errorf("cache: adapter %s has no release times", t.adapter.Name())
	}
	call := UpstreamCall{Principal: t.principal, Artifact: art, Adapter: t.adapter, Kind: UpstreamMetadata, Throttled: true}
	return CallUpstream(ctx, t.g, call, func(ctx context.Context, cred *registry.Credential) (map[string]time.Time, error) {
		return ra.ReleaseTimes(ctx, art, cred)
	})
}
