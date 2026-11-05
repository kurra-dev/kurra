package cache

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// CheckReputation runs art's name through Gateway.Reputation, if
// configured, and returns the full Verdict — including a Warn
// ("suspicious") decision, which internal/api surfaces as a response
// header rather than a hard block (see the typosquatting design). This is the
// entry point internal/api's ecosystem handlers call directly, before
// Deliver/FetchWithAdapter ever runs, so they have the full Verdict to act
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
	g.noteReputationData(ctx, span, principal.TenantID, art.Ecosystem)
	return verdict, nil
}

// ReputationHasData reports whether Gateway.Reputation has names to compare
// ecosystem's packages with. known is false when there is no checker, or when
// the checker does not say (ReputationCoverage), which is taken to mean it
// covers every ecosystem: an Allow from a checker with nothing to compare with is
// otherwise indistinguishable from an Allow after a real comparison.
func (g *Gateway) ReputationHasData(ecosystem string) (hasData, known bool) {
	if g.Reputation == nil {
		return false, false
	}
	r, ok := g.Reputation.(ReputationCoverage)
	if !ok {
		return false, false
	}
	return r.HasReputationData(ecosystem), true
}

// noteReputationData records, on the check's span and in a counter, that a name
// was let through because there was nothing to compare it with, so an ecosystem
// without data shows up as unchecked and not as clean.
func (g *Gateway) noteReputationData(ctx context.Context, span trace.Span, tenantID, ecosystem string) {
	hasData, known := g.ReputationHasData(ecosystem)
	if !known {
		return
	}
	span.SetAttributes(attribute.Bool("reputation.data_available", hasData))
	if !hasData {
		g.reputationUnchecked.Add(ctx, 1, metric.WithAttributes(tenantAttr(tenantID), attribute.String("ecosystem", ecosystem)))
	}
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
	g.noteReputationData(ctx, span, principal.TenantID, art.Ecosystem)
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
