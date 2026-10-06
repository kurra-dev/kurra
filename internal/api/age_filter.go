package api

import (
	"context"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
)

// ageFilter hides too-new versions from one package's metadata listing so a
// resolver falls back to an older version instead of failing at download.
// The download gate (cache.Gateway.Age) is what enforces the policy; this is
// the listing-side convenience, so every method is safe on a nil *ageFilter
// (no policy applies: serve the document as it came).
type ageFilter struct {
	ctx  context.Context
	rule cache.AgeRule
}

// newAgeFilter returns the filter for art's package under the caller's
// tenant policy, or nil when none applies.
func newAgeFilter(ctx context.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) *ageFilter {
	if deps.Gateway == nil {
		return nil
	}
	rule := deps.Gateway.MetadataAgeRule(ctx, principal, art, adapter)
	if rule == nil {
		return nil
	}
	return &ageFilter{ctx: ctx, rule: rule}
}

// Active reports whether a policy applies.
func (f *ageFilter) Active() bool { return f != nil }

// Hides reports whether version, published at releasedAt (zero when the
// document gives no time), is kept out of the listing.
func (f *ageFilter) Hides(version string, releasedAt time.Time) bool {
	return f != nil && f.rule.Hides(f.ctx, version, releasedAt)
}

// Times resolves publish times for versions a document lists without any.
func (f *ageFilter) Times(versions []string) map[string]time.Time {
	if f == nil {
		return nil
	}
	return f.rule.ReleaseTimes(f.ctx, versions)
}
