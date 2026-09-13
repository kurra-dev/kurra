package quota

import (
	"context"
	"net/http"
	"time"

	"github.com/kurra-dev/kurra/internal/cache"
)

// Adapter implements cache.UpstreamQuota on top of a Store, translating
// between this package's Docker-Hub-shaped Quota and cache's generic
// UpstreamQuotaSnapshot — the seam that lets cache.Gateway stay entirely
// unaware this package, or Docker Hub specifically, exists. Every build
// wires an Adapter over a MemStore unconditionally (see cmd/kurra's
// ratelimit wiring) — quota visibility is free; only the Valkey-backed
// Store an Adapter can also wrap (enterprise/quota/valkey) is gated
// behind entitlement.FeatureDistributedRuntime.
type Adapter struct {
	Store Store
}

func (a Adapter) Check(ctx context.Context, key string) (cache.UpstreamQuotaSnapshot, bool, error) {
	q, ok, err := a.Store.Get(ctx, key)
	if err != nil || !ok {
		return cache.UpstreamQuotaSnapshot{}, ok, err
	}
	return cache.UpstreamQuotaSnapshot{
		Exhausted: q.Exhausted(time.Now()),
		Limit:     q.Limit,
		Remaining: q.Remaining,
		ResetAt:   q.ResetAt,
	}, true, nil
}

func (a Adapter) Observe(ctx context.Context, key string, headers http.Header) {
	q, ok := ParseDockerHubHeaders(headers, time.Now())
	if !ok {
		return
	}
	// Best-effort: a write failure here just means the next fetch won't
	// benefit from this observation, never fails the fetch that produced it.
	_ = a.Store.Set(ctx, key, q)
}
