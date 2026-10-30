package upstreamcred

import (
	"fmt"
	"math"
)

// MaxRateLimit bounds both fields of a RateLimit. A limit above the
// deployment's own changes nothing, so a larger value is never needed.
const MaxRateLimit = 10000

// RateLimit caps the calls kurra makes to an upstream with a credential,
// from every mirror that references it, artifact fetches and metadata reads
// together. It can only lower what kurra sends: the deployment's limits still
// apply on top.
type RateLimit struct {
	// RequestsPerSecond is the sustained rate, fractions allowed (0.5 is one
	// call every two seconds).
	RequestsPerSecond float64 `json:"requests_per_second"`
	// Burst is how many calls may go at once after a quiet spell.
	Burst int `json:"burst"`
} //@name UpstreamRateLimit

// DefaultBurst is the burst of a limit given only a rate: the rate rounded
// up, at least 1.
func DefaultBurst(requestsPerSecond float64) int {
	if requestsPerSecond > MaxRateLimit {
		return MaxRateLimit
	}
	return max(1, int(math.Ceil(requestsPerSecond)))
}

// Validate reports the first field of l that is out of range, as an
// *InvalidError on upstream_rate_limit.<field>.
func (l RateLimit) Validate() error {
	if !(l.RequestsPerSecond > 0) || l.RequestsPerSecond > MaxRateLimit {
		return invalid("upstream_rate_limit.requests_per_second", fmt.Sprintf("must be more than 0 and at most %d", MaxRateLimit))
	}
	if l.Burst < 1 || l.Burst > MaxRateLimit {
		return invalid("upstream_rate_limit.burst", fmt.Sprintf("must be between 1 and %d", MaxRateLimit))
	}
	return nil
}
