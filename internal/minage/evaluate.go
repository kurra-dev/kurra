// Package minage enforces a minimum release age: a version is refused until
// it has been published for a configured number of days. The settings live
// in internal/tenancy (an organization sets a floor, a tenant can only be
// stricter); this package decides, per artifact, whether the policy lets it
// through.
package minage

import (
	"fmt"
	"time"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Exemption is a waiver of the policy for one artifact, from an
// ExemptionProvider.
type Exemption struct {
	Exempt bool
	// Reason is recorded in the verdict, e.g. "approved by <triager>".
	Reason string
}

// Input is everything Evaluate needs; it does no I/O.
type Input struct {
	Now    time.Time
	Policy tenancy.MinAgePolicy
	// ReleasedAt is the upstream publish time; zero when unknown.
	ReleasedAt time.Time
	Exemption  Exemption
	// FixesAdvisory is true when the version fixes a known advisory.
	FixesAdvisory bool
	// Floor makes the policy count from the later of ReleasedAt and
	// FirstSeen, for an upstream whose publish times a publisher can choose.
	// It needs a ReleasedAt: a version with no stated time stays unknown.
	Floor bool
	// FirstSeen is when this registry first saw the version.
	FirstSeen time.Time
}

// Decision is Evaluate's result.
type Decision struct {
	Blocked bool
	Reason  string
	// Waived says why a policy that would otherwise block let the artifact
	// through; empty when it didn't need to.
	Waived string
	// ReleasedAt is the upstream's statement, even when the policy counted
	// from FirstSeen instead.
	ReleasedAt  time.Time
	AvailableAt time.Time
	// Floored is true when FirstSeen, not ReleasedAt, set AvailableAt.
	Floored   bool
	FirstSeen time.Time
}

// Evaluate applies the policy to one artifact.
func Evaluate(in Input) Decision {
	d := Decision{ReleasedAt: in.ReleasedAt}
	if in.Policy.Age <= 0 {
		return d
	}
	effective := in.ReleasedAt
	if in.Floor && !effective.IsZero() {
		seen := in.FirstSeen
		if seen.IsZero() || seen.After(in.Now) {
			seen = in.Now
		}
		if seen.After(effective) {
			effective, d.Floored, d.FirstSeen = seen, true, seen
		}
	}
	if !effective.IsZero() {
		d.AvailableAt = effective.Add(in.Policy.Age)
		if !in.Now.Before(d.AvailableAt) {
			return d
		}
	}

	switch {
	case in.Exemption.Exempt:
		d.Waived = in.Exemption.Reason
		if d.Waived == "" {
			d.Waived = "exempt from the minimum release age"
		}
		return d
	case in.Policy.SecurityFixBypass && in.FixesAdvisory:
		d.Waived = "fixes a known advisory"
		return d
	}

	if in.ReleasedAt.IsZero() {
		if !in.Policy.BlockUnknown {
			return d
		}
		d.Blocked = true
		d.Reason = fmt.Sprintf("release time unknown; policy requires %s", formatAge(in.Policy.Age))
		return d
	}
	d.Blocked = true
	if d.Floored {
		d.Reason = fmt.Sprintf("first seen here %s ago (the upstream states %s ago, which this ecosystem lets a publisher choose); policy requires %s (available %s)",
			formatAge(max(in.Now.Sub(d.FirstSeen), 0)), formatAge(max(in.Now.Sub(in.ReleasedAt), 0)), formatAge(in.Policy.Age), d.AvailableAt.UTC().Format("2006-01-02"))
		return d
	}
	d.Reason = fmt.Sprintf("released %s ago; policy requires %s (available %s)",
		formatAge(max(in.Now.Sub(in.ReleasedAt), 0)), formatAge(in.Policy.Age), d.AvailableAt.UTC().Format("2006-01-02"))
	return d
}

func formatAge(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		n := int(d / (24 * time.Hour))
		return plural(n, "day")
	case d >= time.Hour:
		return plural(int(d/time.Hour), "hour")
	}
	return plural(int(d/time.Minute), "minute")
}

func plural(n int, unit string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", unit)
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
