package minage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	memoSize       = 20000
	memoUnknownTTL = time.Minute
	// memoKnownTTL bounds how long another replica's Forget or a lowered
	// first-seen takes to reach this one.
	memoKnownTTL  = 10 * time.Minute
	lookupTimeout = 30 * time.Second
)

// ExemptionProvider reports whether the policy is waived for an artifact.
// The Checker has none by default; a per-package allowlist or an approval
// flow plugs in here without touching Evaluate or the gate.
type ExemptionProvider interface {
	Exempt(ctx context.Context, principal auth.Principal, art registry.Artifact) (Exemption, error)
}

// FixChecker reports whether a version fixes a known advisory. Only
// consulted when the policy enables the security-fix bypass.
type FixChecker interface {
	FixesAdvisory(ctx context.Context, art registry.Artifact) (bool, error)
}

// FirstContact says when a tenant's registry first cached a version, from
// outside the release-time store (the cache catalog). Optional.
type FirstContact interface {
	FirstCached(ctx context.Context, tenantID string, art registry.Artifact) (at time.Time, found bool, err error)
}

// Checker is the cache.AgeChecker for the minimum release age policy. An
// ecosystem is covered when its adapter implements
// registry.ReleaseTimeAdapter; every other one passes untouched.
//
// Where the adapter's publish time is one a publisher can choose, the
// registry also records when it first saw each version and counts the age
// from the later of the two.
type Checker struct {
	// Settings resolves a tenant's effective settings. Required.
	Settings cache.SettingsResolver
	// Store keeps publish times and first-seen times across restarts.
	// Required for a publisher-stated ecosystem, whose first-seen time would
	// otherwise be forgotten and the window restarted; without it that check
	// is an error. Other ecosystems fall back to memory only.
	Store Store
	// FirstContact, when set, lets a version this registry cached before the
	// policy recorded it keep its earlier first-seen time.
	FirstContact FirstContact
	// Exemptions and Fixes are optional.
	Exemptions ExemptionProvider
	Fixes      FixChecker
	// Now defaults to time.Now.
	Now func() time.Time

	memo   *memo
	lookup singleflight.Group
}

// NewChecker builds a Checker over the required collaborators.
func NewChecker(settings cache.SettingsResolver, store Store) *Checker {
	c := &Checker{Settings: settings, Store: store}
	c.memo = newMemo(memoSize, memoUnknownTTL, memoKnownTTL, c.now)
	return c
}

// Forget drops everything recorded for a registry, from the store and from
// this process's memory. Other replicas drop theirs when it expires.
func (c *Checker) Forget(ctx context.Context, tenantID, registryID string) error {
	if registryID == "" {
		return errors.New("minage: forget needs a registry")
	}
	if c.Store != nil {
		if err := c.Store.Forget(ctx, tenantID, registryID); err != nil {
			return err
		}
	}
	c.memo.forgetRegistry(tenantID, registryID)
	return nil
}

var _ cache.AgeChecker = (*Checker)(nil)

// CheckAge implements cache.AgeChecker. An error means the checker could not
// decide; the gateway fails secure on it.
func (c *Checker) CheckAge(ctx context.Context, principal auth.Principal, art registry.Artifact, times cache.ReleaseTimer) (cache.AgeVerdict, error) {
	version, covered := times.Version()
	if !covered {
		return cache.AgeVerdict{}, nil
	}

	settings, err := c.Settings.EffectiveSettings(ctx, principal.TenantID)
	if err != nil {
		return cache.AgeVerdict{}, fmt.Errorf("minage: settings: %w", err)
	}
	policy := tenancy.MinAge(settings, art.Ecosystem)
	if policy.Age <= 0 {
		return cache.AgeVerdict{}, nil
	}

	in := Input{Now: c.now(), Policy: policy}
	if c.Exemptions != nil {
		if in.Exemption, err = c.Exemptions.Exempt(ctx, principal, art); err != nil {
			return cache.AgeVerdict{}, fmt.Errorf("minage: exemption: %w", err)
		}
	}
	if !in.Exemption.Exempt {
		k := Key{TenantID: principal.TenantID, RegistryID: art.RegistryID, Ecosystem: art.Ecosystem, Name: art.Name, Version: version}
		track := times.Authority().Asserted()
		obs, err := c.observe(ctx, k, art, times.ReleaseTimes, track, policy.Age)
		if err != nil {
			return cache.AgeVerdict{}, fmt.Errorf("minage: %w", err)
		}
		in.ReleasedAt, in.FirstSeen, in.Floor = obs.ReleasedAt, obs.FirstSeen, track && policy.FirstSeenFloor
		if policy.SecurityFixBypass && c.Fixes != nil {
			if in.FixesAdvisory, err = c.Fixes.FixesAdvisory(ctx, art); err != nil {
				slog.WarnContext(ctx, "minage: advisory fix lookup failed; applying the age policy", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
			}
		}
	}

	d := Evaluate(in)
	return cache.AgeVerdict{
		Blocked: d.Blocked, Reason: d.Reason, ReleasedAt: d.ReleasedAt, AvailableAt: d.AvailableAt,
		FirstSeenAt: d.FirstSeen, Floored: d.Floored,
	}, nil
}

// observe returns what is known of k's publish time and, when track is set,
// of when this registry first saw the version: from memory, the store or
// upstream (through fetch), in that order. A zero ReleasedAt means unknown,
// which min_age_unknown_action decides: upstream saying nothing for the
// version, or failing, both land there.
//
// track is set for an ecosystem whose publish time a publisher can choose.
// Its first-seen time is the store's, written once by whichever replica
// inserts first, and an error reading it is returned: a version whose
// first-seen time cannot be established must not be treated as old. A
// first-seen time is remembered only after the store has it.
func (c *Checker) observe(ctx context.Context, k Key, art registry.Artifact, fetch func(context.Context) (map[string]time.Time, error), track bool, age time.Duration) (observation, error) {
	if track && c.Store == nil {
		return observation{}, errors.New("first-seen time needs a store")
	}
	if o, found := c.memo.get(k); found {
		if !track || !o.wouldBeLowered(age, c.now()) || o.seeded {
			return o, nil
		}
		return c.seed(ctx, k, art, o, age), nil
	}
	if c.Store != nil {
		e, ok, err := c.Store.Get(ctx, k)
		switch {
		case err != nil && track:
			return observation{}, fmt.Errorf("release time store read: %w", err)
		case err != nil:
			slog.WarnContext(ctx, "minage: release time store read failed", "ecosystem", k.Ecosystem, "name", k.Name, "version", k.Version, "err", err)
		case ok:
			o := observation{Entry: e}
			if !track {
				c.memo.put(k, o)
				return o, nil
			}
			return c.seed(ctx, k, art, o, age), nil
		}
	}

	// Concurrent requests for the same version share one upstream read, which
	// runs detached from the caller so one disconnecting does not fail the
	// rest. It is keyed by version, not package: an upstream that states one
	// version per read would otherwise answer another version's request with
	// the wrong map. A read that returns the whole package still fills the
	// store for every version.
	pkg := k
	pkg.Version = ""
	flight := c.lookup.DoChan(fmt.Sprintf("%q", k), func() (any, error) {
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lookupTimeout)
		defer cancel()
		all, err := fetch(lctx)
		if err != nil {
			return nil, err
		}
		if c.Store != nil && len(all) > 0 {
			if err := c.Store.PutMany(lctx, pkg, all); err != nil {
				slog.WarnContext(ctx, "minage: release time store write failed", "ecosystem", k.Ecosystem, "name", k.Name, "err", err)
			}
		}
		return all, nil
	})
	// The read carries on detached, so a caller that gives up (a client
	// that disconnected, a screen with its own deadline) does not wait on it.
	var res singleflight.Result
	select {
	case res = <-flight:
	case <-ctx.Done():
		return observation{}, nil
	}
	if res.Err != nil {
		slog.WarnContext(ctx, "minage: release time lookup failed", "ecosystem", k.Ecosystem, "name", k.Name, "version", k.Version, "err", res.Err)
		return observation{}, nil
	}
	released := res.Val.(map[string]time.Time)[k.Version]
	if !track || released.IsZero() {
		o := observation{Entry: Entry{ReleasedAt: released}}
		c.memo.put(k, o)
		return o, nil
	}

	// Take the stored first-seen time, not this replica's: whichever replica
	// inserted first decided it. If the store cannot say, the version counts
	// as first seen now and is not remembered, so the window starts again
	// from a persisted time once the store is back.
	e, ok, err := c.Store.Get(ctx, k)
	if err != nil || !ok {
		slog.WarnContext(ctx, "minage: first-seen time not stored; counting from now", "ecosystem", k.Ecosystem, "name", k.Name, "version", k.Version, "err", err)
		return observation{Entry: Entry{ReleasedAt: released, FirstSeen: c.now()}}, nil
	}
	return c.seed(ctx, k, art, observation{Entry: e}, age), nil
}

// wouldBeLowered reports whether an earlier first contact could change the
// decision: the first-seen time, not the upstream's, sets the window and the
// window is still open.
func (o observation) wouldBeLowered(age time.Duration, now time.Time) bool {
	return !o.ReleasedAt.IsZero() && o.FirstSeen.After(o.ReleasedAt) && o.FirstSeen.Add(age).After(now)
}

// seed lowers o's first-seen time to when the catalog first cached the
// version, for a version this registry served before the policy recorded it.
// It only runs while the version would still be held, once per memo entry,
// and the result is remembered once it is stored.
func (c *Checker) seed(ctx context.Context, k Key, art registry.Artifact, o observation, age time.Duration) observation {
	if c.FirstContact == nil || o.seeded || !o.wouldBeLowered(age, c.now()) {
		c.memo.put(k, o)
		return o
	}
	at, found, err := c.FirstContact.FirstCached(ctx, k.TenantID, art)
	if err != nil {
		slog.WarnContext(ctx, "minage: first contact lookup failed; keeping the first-seen time", "ecosystem", k.Ecosystem, "name", k.Name, "version", k.Version, "err", err)
		return o
	}
	o.seeded = true
	if found && at.Before(o.FirstSeen) {
		o.FirstSeen = at
		if err := c.Store.LowerFirstSeen(ctx, k, at); err != nil {
			slog.WarnContext(ctx, "minage: lowering the first-seen time failed", "ecosystem", k.Ecosystem, "name", k.Name, "version", k.Version, "err", err)
			return o
		}
	}
	c.memo.put(k, o)
	return o
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}
