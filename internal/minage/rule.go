package minage

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// lookupConcurrency bounds parallel upstream reads while resolving the
// versions a listing gives no times for.
const lookupConcurrency = 8

var _ cache.AgeRuler = (*Checker)(nil)

// AgeRule implements cache.AgeRuler. A nil rule means the listing needs no
// filtering: the ecosystem is not covered or no policy is set.
func (c *Checker) AgeRule(ctx context.Context, principal auth.Principal, art registry.Artifact, times cache.ReleaseTimer) (cache.AgeRule, error) {
	if !times.Covered() {
		return nil, nil
	}
	settings, err := c.Settings.EffectiveSettings(ctx, principal.TenantID)
	if err != nil {
		return nil, fmt.Errorf("minage: settings: %w", err)
	}
	policy := tenancy.MinAge(settings, art.Ecosystem)
	if policy.Age <= 0 {
		return nil, nil
	}
	// A version the gate holds for when it was first seen cannot be marked
	// from the upstream's time alone; the gate still refuses it.
	track := times.Authority().Asserted()
	if track && policy.FirstSeenFloor {
		return nil, nil
	}
	return &rule{c: c, principal: principal, art: art, times: times, policy: policy, track: track, now: c.now()}, nil
}

// rule filters one package's listing under one tenant's policy.
type rule struct {
	c         *Checker
	principal auth.Principal
	art       registry.Artifact
	times     cache.ReleaseTimer
	policy    tenancy.MinAgePolicy
	// track is set when first-seen times are recorded for the ecosystem.
	track bool
	now   time.Time
}

// Refusal applies the same decision the download gate does and returns its
// reason (which names the policy's age), or "" when the version is allowed.
// The exemption and advisory-fix lookups only run for a version the age alone
// would refuse, and a lookup that fails leaves it refused.
func (r *rule) Refusal(ctx context.Context, version string, releasedAt time.Time) string {
	in := Input{Now: r.now, Policy: r.policy, ReleasedAt: releasedAt}
	d := Evaluate(in)
	if !d.Blocked {
		return ""
	}
	art := r.art
	art.Version = version
	if r.c.Exemptions != nil {
		ex, err := r.c.Exemptions.Exempt(ctx, r.principal, art)
		if err != nil {
			return d.Reason
		}
		in.Exemption = ex
	}
	if r.policy.SecurityFixBypass && r.c.Fixes != nil {
		fixes, err := r.c.Fixes.FixesAdvisory(ctx, art)
		if err != nil {
			slog.WarnContext(ctx, "minage: advisory fix lookup failed; marking the version refused", "ecosystem", art.Ecosystem, "name", art.Name, "version", version, "err", err)
		}
		in.FixesAdvisory = fixes
	}
	if d = Evaluate(in); d.Blocked {
		return d.Reason
	}
	return ""
}

// ReleaseTimes resolves the times of versions a listing states none for. The
// first unresolved version is read alone: when one read answers the whole
// package, the rest are then found in the store, and when it answers one
// version the remainder are read in parallel.
func (r *rule) ReleaseTimes(ctx context.Context, versions []string) map[string]time.Time {
	out := make(map[string]time.Time, len(versions))
	var pending []string
	for _, v := range versions {
		if t, found := r.known(ctx, v); found {
			if !t.IsZero() {
				out[v] = t
			}
			continue
		}
		pending = append(pending, v)
	}
	if len(pending) == 0 {
		return out
	}

	if t := r.fetch(ctx, pending[0]); !t.IsZero() {
		out[pending[0]] = t
	}
	var rest []string
	for _, v := range pending[1:] {
		if t, found := r.known(ctx, v); found {
			if !t.IsZero() {
				out[v] = t
			}
			continue
		}
		rest = append(rest, v)
	}

	var mu sync.Mutex
	sem := make(chan struct{}, lookupConcurrency)
	var wg sync.WaitGroup
	for _, v := range rest {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if t := r.fetch(ctx, v); !t.IsZero() {
				mu.Lock()
				out[v] = t
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return out
}

func (r *rule) key(version string) Key {
	return Key{TenantID: r.principal.TenantID, RegistryID: r.art.RegistryID, Ecosystem: r.art.Ecosystem, Name: r.art.Name, Version: version}
}

// known reads memory then the store; found is false when neither has an
// answer, and a found zero time is a remembered "unknown".
func (r *rule) known(ctx context.Context, version string) (time.Time, bool) {
	k := r.key(version)
	if o, found := r.c.memo.get(k); found {
		return o.ReleasedAt, true
	}
	if r.c.Store != nil {
		if e, ok, err := r.c.Store.Get(ctx, k); err == nil && ok {
			r.c.memo.put(k, observation{Entry: e})
			return e.ReleasedAt, true
		}
	}
	return time.Time{}, false
}

func (r *rule) fetch(ctx context.Context, version string) time.Time {
	art := r.art
	art.Version = version
	o, err := r.c.observe(ctx, r.key(version), art, func(ctx context.Context) (map[string]time.Time, error) {
		return r.times.ReleaseTimesFor(ctx, version)
	}, r.track, r.policy.Age)
	if err != nil {
		slog.WarnContext(ctx, "minage: release time lookup failed for a listing", "ecosystem", r.art.Ecosystem, "name", r.art.Name, "version", version, "err", err)
		return time.Time{}
	}
	return o.ReleasedAt
}
