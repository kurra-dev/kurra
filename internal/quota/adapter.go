package quota

import (
	"context"
	"net/http"
	"time"

	"github.com/kurra-dev/kurra/internal/cache"
)

// Adapter implements cache.QuotaLedger on top of a Store, translating
// between this package's Docker-Hub-shaped Quota and cache's generic
// UpstreamQuotaSnapshot — the seam that lets cache.Gateway stay entirely
// unaware this package, or Docker Hub specifically, exists. Every build
// wires an Adapter over a MemStore unconditionally (see cmd/kurra's
// ratelimit wiring) — quota visibility is free; only the Valkey-backed
// Store an Adapter can also wrap (enterprise/quota/valkey) is gated
// behind entitlement.FeatureDistributedRuntime.
//
// Over a Store that is not a Ledger nothing is counted out: a request is
// refused only once an answer has reported nothing left.
type Adapter struct {
	Store Store
}

func (a Adapter) Check(ctx context.Context, key string) (cache.UpstreamQuotaSnapshot, bool, error) {
	q, ok, err := a.Store.Get(ctx, key)
	if err != nil || !ok {
		return cache.UpstreamQuotaSnapshot{}, ok, err
	}
	return snapshot(q, time.Now()), true, nil
}

func snapshot(q Quota, now time.Time) cache.UpstreamQuotaSnapshot {
	return cache.UpstreamQuotaSnapshot{
		Exhausted:  q.Exhausted(now),
		Limit:      q.Limit,
		Remaining:  q.Remaining,
		ResetAt:    q.ResetAt,
		ObservedAt: q.ObservedAt,
	}
}

func (a Adapter) Observe(ctx context.Context, key string, headers http.Header) {
	a.Settle(ctx, key, cache.QuotaClaim{}, cache.QuotaSettlement{Headers: headers})
}

// Admit implements cache.QuotaLedger.
func (a Adapter) Admit(ctx context.Context, key string, claim cache.QuotaClaim) error {
	_, err := a.reserve(ctx, key, claim, false)
	return err
}

// Reserve implements cache.QuotaLedger. A store that cannot decide lets the
// request through, unnumbered: the count protects the upstream's limit, which
// the upstream enforces anyway.
func (a Adapter) Reserve(ctx context.Context, key string, claim cache.QuotaClaim) (cache.QuotaReservation, error) {
	return a.reserve(ctx, key, claim, true)
}

func (a Adapter) reserve(ctx context.Context, key string, claim cache.QuotaClaim, take bool) (cache.QuotaReservation, error) {
	now := time.Now()
	l, ok := a.Store.(Ledger)
	if !ok {
		if snap, found, err := a.Check(ctx, key); err == nil && found && snap.Exhausted {
			return cache.QuotaReservation{}, &cache.ErrUpstreamQuotaExhausted{Quota: snap}
		}
		return cache.QuotaReservation{}, nil
	}
	out, err := l.Reserve(ctx, key, a.claim(claim), take, now)
	if err != nil {
		return cache.QuotaReservation{}, nil
	}
	if out.Refused != RefusedNone {
		snap := snapshot(out.Quota, now)
		snap.Exhausted, snap.ResetAt = true, out.RetryAt
		return cache.QuotaReservation{}, &cache.ErrUpstreamQuotaExhausted{Quota: snap, Share: out.Refused == RefusedShare}
	}
	return toCache(out.Reservation, true), nil
}

func toCache(r Reservation, tracked bool) cache.QuotaReservation {
	return cache.QuotaReservation{Seq: r.Seq, Settled: r.Settled, Bucket: r.Bucket, Tracked: tracked}
}

func (a Adapter) claim(c cache.QuotaClaim) Claim {
	return Claim{Tenant: c.Tenant, Shared: c.Shared}
}

// Position implements cache.QuotaLedger.
func (a Adapter) Position(ctx context.Context, key string) cache.QuotaReservation {
	l, ok := a.Store.(Ledger)
	if !ok {
		return cache.QuotaReservation{}
	}
	r, err := l.Position(ctx, key)
	if err != nil {
		return cache.QuotaReservation{}
	}
	return toCache(r, true)
}

// Settle implements cache.QuotaLedger. Best-effort: a write failure here just
// means the next fetch won't benefit from this answer, never fails the fetch
// that produced it.
func (a Adapter) Settle(ctx context.Context, key string, claim cache.QuotaClaim, s cache.QuotaSettlement) {
	now := time.Now()
	var answer *Quota
	if q, ok := ParseDockerHubHeaders(s.Headers, now); ok {
		answer = &q
	}
	l, isLedger := a.Store.(Ledger)
	if !isLedger {
		if answer != nil {
			_ = a.Store.Set(ctx, key, *answer)
		}
		return
	}
	// A reservation the store could not place took nothing there.
	r := s.Reservation
	reserved := s.Reserved && r.Tracked
	if answer == nil && !reserved {
		return
	}
	_ = l.Settle(ctx, key, a.claim(claim), Settlement{
		Reservation: Reservation{Seq: r.Seq, Settled: r.Settled, Bucket: r.Bucket},
		Tracked:     r.Tracked, Reserved: reserved, Sent: s.Sent,
		Answer: answer, Inflight: s.Inflight, Now: now,
	})
}

var _ cache.QuotaLedger = Adapter{}
