// Package health tracks a rolling success/failure sample for upstream
// fetches, purely passively: it never issues a request of its own, only
// summarizes outcomes internal/api already observed from real traffic.
// This is deliberate — an earlier design considered an on-demand active
// probe (re-fetch an artifact to test a credential right now) and
// rejected it: it would reopen the SSRF surface internal/registry/oci's
// package doc describes kurra having already been hardened against
// (never build a request from a caller-supplied host), and it would spend
// the tenant's own upstream rate-limit budget on every check. A
// traffic-derived signal has neither problem, at the cost of reporting
// "not enough traffic yet" for an upstream nothing has recently fetched
// from.
//
// Core (this package): the cache.HealthTracker interface (defined in
// internal/cache, since that's the seam Gateway.Health/HealthDistributed
// expose) and MemTracker, a process-local implementation — every build
// gets single-instance health tracking for free, same posture
// internal/quota takes for MemStore. The Valkey-backed implementation, so
// an observation from one HA replica is visible to every other one, is
// enterprise/health/valkey (entitlement.FeatureDistributedRuntime) — a
// distinct capability, not a prerequisite for health tracking existing
// at all.
package health

import "time"

// DefaultWindow is the trailing window MemTracker summarizes over.
const DefaultWindow = time.Hour

// DefaultBucketWidth is the granularity DefaultWindow is divided into.
const DefaultBucketWidth = time.Minute

// MinSamples is the minimum number of samples (successes + failures)
// Classify requires before reporting a real status — below this, a
// single request's outcome would otherwise read as a misleading 100% or
// 0%, so Classify reports "unknown" instead.
const MinSamples = 5

// Classify maps a summary to "ok" (>=95% success), "degraded" (50-95%),
// "down" (<50%), or "unknown" (fewer than MinSamples samples in the
// window — not enough traffic to say anything yet).
func Classify(successes, failures int) string {
	total := successes + failures
	if total < MinSamples {
		return "unknown"
	}
	rate := float64(successes) / float64(total)
	switch {
	case rate >= 0.95:
		return "ok"
	case rate >= 0.50:
		return "degraded"
	default:
		return "down"
	}
}
