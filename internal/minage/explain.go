package minage

import (
	"context"
	"fmt"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

var _ cache.AgeExplainer = (*Checker)(nil)

// ExplainAge implements cache.AgeExplainer: the same decision CheckAge makes,
// reported as a state instead of a refusal. An error means the checker could
// not decide, including a lookup that ran out of time.
func (c *Checker) ExplainAge(ctx context.Context, principal auth.Principal, art registry.Artifact, times cache.ReleaseTimer) (cache.AgeExplanation, error) {
	version, covered := times.Version()
	if !covered {
		return cache.AgeExplanation{State: cache.AgeNotApplicable}, nil
	}
	settings, err := c.Settings.EffectiveSettings(ctx, principal.TenantID)
	if err != nil {
		return cache.AgeExplanation{}, fmt.Errorf("minage: settings: %w", err)
	}
	policy := tenancy.MinAge(settings, art.Ecosystem)
	if policy.Age <= 0 {
		return cache.AgeExplanation{State: cache.AgeNoPolicy}, nil
	}

	in := Input{Now: c.now(), Policy: policy}
	if c.Exemptions != nil {
		if in.Exemption, err = c.Exemptions.Exempt(ctx, principal, art); err != nil {
			return cache.AgeExplanation{}, fmt.Errorf("minage: exemption: %w", err)
		}
	}
	if !in.Exemption.Exempt {
		k := Key{TenantID: principal.TenantID, RegistryID: art.RegistryID, Ecosystem: art.Ecosystem, Name: art.Name, Version: version}
		track := times.Authority().Asserted()
		obs, err := c.observe(ctx, k, art, times.ReleaseTimes, track, policy.Age)
		if err != nil {
			return cache.AgeExplanation{}, fmt.Errorf("minage: %w", err)
		}
		in.ReleasedAt, in.FirstSeen, in.Floor = obs.ReleasedAt, obs.FirstSeen, track && policy.FirstSeenFloor
		if err := ctx.Err(); in.ReleasedAt.IsZero() && err != nil {
			return cache.AgeExplanation{}, fmt.Errorf("minage: release time lookup: %w", err)
		}
		if policy.SecurityFixBypass && c.Fixes != nil {
			// A failed lookup leaves the policy applying, as in CheckAge.
			in.FixesAdvisory, _ = c.Fixes.FixesAdvisory(ctx, art)
		}
	}

	d := Evaluate(in)
	state := cache.AgeAllowed
	switch {
	case d.Waived != "":
		// Waived before the publish time mattered: an exemption skips the
		// lookup, so a zero time is not "unknown" here.
	case d.ReleasedAt.IsZero():
		state = cache.AgeUnknown
	case d.Blocked:
		state = cache.AgeBlocked
	}
	reason := d.Reason
	if reason == "" {
		reason = allowedReason(in, d)
	}
	return cache.AgeExplanation{
		State:       state,
		Reason:      reason,
		Blocked:     d.Blocked,
		PolicyAge:   policy.Age,
		ReleasedAt:  d.ReleasedAt,
		AvailableAt: d.AvailableAt,
		FirstSeenAt: d.FirstSeen,
		Floored:     d.Floored,
		Waived:      d.Waived,
	}, nil
}

// allowedReason says why an allowed artifact is allowed.
func allowedReason(in Input, d Decision) string {
	switch {
	case d.Waived != "" && d.ReleasedAt.IsZero():
		return fmt.Sprintf("policy requires %s; waived", formatAge(in.Policy.Age))
	case d.ReleasedAt.IsZero():
		return fmt.Sprintf("release time unknown; allowed by policy (requires %s)", formatAge(in.Policy.Age))
	case d.Floored && d.Waived != "":
		return fmt.Sprintf("first seen here %s ago; policy requires %s, waived", formatAge(max(in.Now.Sub(d.FirstSeen), 0)), formatAge(in.Policy.Age))
	case d.Floored:
		return fmt.Sprintf("first seen here %s ago; policy requires %s", formatAge(max(in.Now.Sub(d.FirstSeen), 0)), formatAge(in.Policy.Age))
	case d.Waived != "":
		return fmt.Sprintf("released %s ago; policy requires %s, waived", formatAge(max(in.Now.Sub(d.ReleasedAt), 0)), formatAge(in.Policy.Age))
	}
	return fmt.Sprintf("released %s ago; policy requires %s", formatAge(max(in.Now.Sub(d.ReleasedAt), 0)), formatAge(in.Policy.Age))
}
