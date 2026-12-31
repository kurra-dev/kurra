package cache

import (
	"context"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// RefusalRecorder indexes an artifact a gate refused. Implementations must
// not block or fail the request; *blockindex.Recorder satisfies it.
type RefusalRecorder interface {
	Record(ctx context.Context, e blockindex.Event)
}

// recordRefusal indexes verdict's refusal of art under each gate it names,
// or under fallbackGate when it names none.
func (g *Gateway) recordRefusal(ctx context.Context, principal auth.Principal, art registry.Artifact, verdict policy.Verdict, fallbackGate string) {
	g.recordRefusalUntil(ctx, principal, art, verdict, fallbackGate, nil)
}

// RecordReputationRefusal indexes a reputation refusal made before the
// gateway's own check ran, such as a route's pre-check.
func (g *Gateway) RecordReputationRefusal(ctx context.Context, principal auth.Principal, art registry.Artifact, verdict policy.Verdict) {
	g.recordRefusal(ctx, principal, art, verdict, policy.GateReputation)
}

// recordAgeRefusal indexes a minimum-release-age refusal with the time the
// version clears the policy, when known, so the entry can resolve then.
func (g *Gateway) recordAgeRefusal(ctx context.Context, principal auth.Principal, art registry.Artifact, v AgeVerdict) {
	var availableAt *time.Time
	if !v.AvailableAt.IsZero() {
		availableAt = &v.AvailableAt
	}
	g.recordRefusalUntil(ctx, principal, art, policy.Verdict{Decision: policy.Block, Reasons: []string{v.Reason}}, policy.GateMinAge, availableAt)
}

func (g *Gateway) recordRefusalUntil(ctx context.Context, principal auth.Principal, art registry.Artifact, verdict policy.Verdict, fallbackGate string, availableAt *time.Time) {
	if g.Refusals == nil || verdict.Decision != policy.Block {
		return
	}
	art = catalogArtifact(art)
	gates := verdict.Gates
	if len(gates) == 0 {
		gates = []string{fallbackGate}
	}
	seen := make(map[string]bool, len(gates))
	for _, gate := range gates {
		if seen[gate] {
			continue
		}
		seen[gate] = true
		g.Refusals.Record(ctx, blockindex.Event{
			TenantID:    principal.TenantID,
			Ecosystem:   art.Ecosystem,
			Name:        art.Name,
			Version:     art.Version,
			Path:        art.Path,
			Gate:        gate,
			Decision:    verdict.Decision,
			Reasons:     verdict.Reasons,
			References:  verdict.References,
			AvailableAt: availableAt,
			BlockedBy:   verdict.DecidedBy,
		})
	}
}
