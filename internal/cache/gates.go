package cache

import (
	"context"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// The controls that need no bytes, in the one order they run. Each serving
// path calls these instead of listing the checks itself, so a control added
// here reaches every path; TestNameGates_RefuseOnEveryPath is what holds a path
// to that. A control's own failure posture lives in its check function.

// checkNameGates runs the controls that need only an artifact's name and
// version: whether its ecosystem is enabled, reputation, the blocklist and the
// minimum release age. Cheap ones first, so a refused artifact costs as little
// as possible.
func (g *Gateway) checkNameGates(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
	if err := g.checkEcosystemEnabled(ctx, principal, art); err != nil {
		return err
	}
	if err := g.checkReputation(ctx, principal, art); err != nil {
		return err
	}
	if err := g.checkBlocklist(ctx, principal, art); err != nil {
		return err
	}
	return g.checkAge(ctx, principal, art, adapter)
}

// CheckNameGates runs the controls that need only an artifact's name and
// version, for a serving path that must learn something from the upstream
// before it can call Deliver and wants a refused artifact to cost nothing
// there.
func (g *Gateway) CheckNameGates(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
	return g.checkNameGates(ctx, principal, art, adapter)
}

// CheckExactNameGates runs the controls that match an artifact's name exactly:
// whether its ecosystem is enabled, and the blocklist. A serving path that
// only has candidate names for what it is about to fetch runs these over each
// one, leaving the name-similarity checks for the name it resolves.
func (g *Gateway) CheckExactNameGates(ctx context.Context, principal auth.Principal, art registry.Artifact) error {
	if err := g.checkEcosystemEnabled(ctx, principal, art); err != nil {
		return err
	}
	return g.checkBlocklist(ctx, principal, art)
}

// checkPolicyGates runs the registry signature and build attestation policies
// from the records kept for the file stored at key (or, with key empty, from a
// live check).
func (g *Gateway) checkPolicyGates(ctx context.Context, principal auth.Principal, art registry.Artifact, key string, adapter registry.Adapter) error {
	if err := g.checkSignature(ctx, principal, art, key, adapter, nil); err != nil {
		return err
	}
	return g.checkAttestation(ctx, principal, art, key, adapter, nil)
}

// clearToServe is every control that applies to bytes already in storage at
// key. A stored object is served only after it, whoever stored it and however
// long ago: on a hit, and again after a cold fetch or a wait for one.
func (g *Gateway) clearToServe(ctx context.Context, principal auth.Principal, art registry.Artifact, key string, adapter registry.Adapter) error {
	if err := g.checkNameGates(ctx, principal, art, adapter); err != nil {
		return err
	}
	return g.checkPolicyGates(ctx, principal, art, key, adapter)
}
