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
	"github.com/kurra-dev/kurra/internal/netguard"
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
}

// ReleaseTimer looks up an artifact's upstream publish time through the
// adapter, credential and rate limit of the request being checked.
type ReleaseTimer interface {
	// Covered reports whether the adapter states release times at all.
	Covered() bool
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

// AgeRule decides which versions a metadata document should hide. It is
// the listing-side half of the policy: AgeChecker refuses a download, the
// rule keeps a too-new version out of what a resolver sees, so it falls
// back to an older one instead of failing.
type AgeRule interface {
	// Hides reports whether a version published at releasedAt (zero when
	// unknown) is hidden. It applies the same decision as the download
	// gate, exemptions and advisory fixes included.
	Hides(ctx context.Context, version string, releasedAt time.Time) bool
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
		return &ErrAgeBlocked{Artifact: art, Verdict: AgeVerdict{Blocked: true, Reason: "release age check failed"}}
	}
	span.SetAttributes(attribute.Bool("age.blocked", verdict.Blocked))
	if verdict.Blocked {
		span.SetStatus(codes.Error, "blocked")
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
	ctx = netguard.ContextWithOrgID(ctx, t.principal.OrganizationID)
	if err := t.g.checkBackoff(t.principal.TenantID, art, t.adapter); err != nil {
		return nil, err
	}
	if err := t.g.WaitUpstream(ctx, t.principal, art, t.adapter); err != nil {
		return nil, fmt.Errorf("cache: rate limit: %w", err)
	}
	cred, err := t.g.ResolveCredential(ctx, t.principal, art)
	if err != nil {
		return nil, err
	}
	return ra.ReleaseTimes(ctx, art, cred)
}
