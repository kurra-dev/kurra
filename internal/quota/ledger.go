package quota

import (
	"context"
	"time"
)

// Ledger is a Store that counts units out as requests are sent, so requests
// sent together cannot spend past the last unit, and that sets its count back
// from each answer's headers without counting twice what is still on its way.
//
// Each reservation takes the next sequence number of its key, and notes how
// many of the key's reservations had settled by then. An answer reports what
// the upstream had left when its request reached it. Requests sent together
// reach the upstream in any order, so every reservation that was unsettled
// when this one was sent, or was taken since, may still come off: the count
// is the header's remaining less those. It is never more than what is left,
// and the newest answer replaces it, so it rises again as overlapping requests
// settle. When it reaches zero without the upstream having said so, one
// request goes once nothing is in flight, to find out. An answer to a request
// whose place is unknown (the store could not number it) can only lower the
// count, to the header's remaining less the requests the caller has in flight.
type Ledger interface {
	Store
	// Reserve checks that claim may take a unit of key now and, when take is
	// set, takes it in the same step. A refusal is an Outcome with Refused set,
	// not an error; an error means the store could not decide.
	Reserve(ctx context.Context, key string, claim Claim, take bool, now time.Time) (Outcome, error)
	// Position is where key's count stands now, for a request that takes no
	// unit but whose answer reports the quota.
	Position(ctx context.Context, key string) (Reservation, error)
	// Settle ends a request: it gives back the unit of one that was not sent,
	// and sets the count from its answer.
	Settle(ctx context.Context, key string, claim Claim, s Settlement) error
}

// Claim is who takes a unit, and how the key is shared.
type Claim struct {
	Tenant string
	// Shared is a key every tenant's requests draw on (the anonymous egress
	// of an upstream), which is shared out fairly between them.
	Shared bool
	// Window is the trailing window a shared key's use is counted over;
	// zero is ShareWindow().
	Window time.Duration
}

// Reservation is where one request stands in its key's count.
type Reservation struct {
	// Seq is the request's sequence number, from Reserve; from Position, the
	// last one handed out.
	Seq int64
	// Settled is how many of the key's reservations had settled before it.
	Settled int64
	// Bucket is the share bucket a unit was counted in.
	Bucket int64
}

// Settlement is how one request ended.
type Settlement struct {
	Reservation Reservation
	// Tracked is whether Reservation came from the store; Reserved whether
	// the request took a unit; Sent whether the upstream counted it.
	Tracked, Reserved, Sent bool
	// Answer is the quota its answer reported, nil for none.
	Answer *Quota
	// Inflight is how many of the key's reservations the caller has on their
	// way, for an answer that is not Tracked.
	Inflight int64
	Now      time.Time
}

// Refusal says why a claim may not take a unit.
type Refusal uint8

const (
	// RefusedNone: the claim may take a unit.
	RefusedNone Refusal = iota
	// RefusedExhausted: nothing is left until RetryAt.
	RefusedExhausted
	// RefusedShare: the claim's tenant has used its share of a shared key,
	// and what is left is owed to other tenants until RetryAt.
	RefusedShare
)

// Outcome is what Reserve decided.
type Outcome struct {
	Refused     Refusal
	RetryAt     time.Time
	Reservation Reservation
	// Quota is the key's count after the decision; zero when nothing is
	// known of it.
	Quota Quota
}

// settleRetry is when a request refused because the count ran out, without
// the upstream having said so, may ask again: by then the requests in flight
// have mostly settled and set the count from their answers.
const settleRetry = time.Second

// keyState is one key's count.
type keyState struct {
	q Quota
	// has is whether an answer has set q; zero whether that answer said
	// nothing was left.
	has, zero bool
	// seq is the last sequence handed out, settled how many reservations
	// have settled.
	seq, settled int64
	// tenants is each tenant's use of a shared key.
	tenants map[string]*tenantUse
}

// known reports whether an answer has set the count.
func (s *keyState) known() bool { return s.has }

// reserve is Reserve on s.
func (s *keyState) reserve(claim Claim, take bool, now time.Time) Outcome {
	if s.known() && s.q.Remaining <= 0 {
		switch {
		case !now.Before(s.q.ResetAt) && s.q.Limit > 0:
			// The wait the upstream gave is over: assume the whole limit
			// back until an answer says otherwise.
			s.q.Remaining, s.zero = s.q.Limit, false
		case s.zero && now.Before(s.q.ResetAt):
			s.refused(claim, now)
			return Outcome{Refused: RefusedExhausted, RetryAt: s.q.ResetAt, Quota: s.q}
		case s.seq > s.settled:
			s.refused(claim, now)
			return Outcome{Refused: RefusedExhausted, RetryAt: now.Add(settleRetry), Quota: s.q}
		}
		// Nothing in flight, and the upstream never said none was left: this
		// one goes, and its answer sets the count.
	}
	var use *tenantUse
	var c shareClock
	if claim.Shared {
		c = newShareClock(now, claim.Window)
		if s.tenants == nil {
			s.tenants = map[string]*tenantUse{}
		}
		prune(s.tenants, c)
		if use = s.tenants[claim.Tenant]; use == nil {
			use = &tenantUse{}
			s.tenants[claim.Tenant] = use
		}
		// The share applies once an answer has given the limit.
		if s.known() && s.q.Limit > 0 {
			share, owed := share(s.tenants, claim.Tenant, s.q.Limit, c)
			if use.used(c) >= share && s.q.Remaining-1 < owed {
				s.refused(claim, now)
				return Outcome{Refused: RefusedShare, RetryAt: use.below(c, share), Quota: s.q}
			}
		}
	}
	if !take {
		return Outcome{Quota: s.q}
	}
	r := Reservation{Seq: s.seq + 1, Settled: s.settled}
	s.seq++
	if s.known() {
		s.q.Remaining--
	}
	if use != nil {
		r.Bucket = c.cur
		use.add(c.cur)
		use.active = now
	}
	return Outcome{Reservation: r, Quota: s.q}
}

// refused counts a refused tenant of a shared key active: it still wants its
// share.
func (s *keyState) refused(claim Claim, now time.Time) {
	if !claim.Shared {
		return
	}
	if s.tenants == nil {
		s.tenants = map[string]*tenantUse{}
	}
	if s.tenants[claim.Tenant] == nil {
		s.tenants[claim.Tenant] = &tenantUse{}
	}
	s.tenants[claim.Tenant].active = now
}

// position is Position on s.
func (s *keyState) position() Reservation {
	return Reservation{Seq: s.seq, Settled: s.settled}
}

// settle is Settle on s.
func (s *keyState) settle(claim Claim, st Settlement) {
	if st.Reserved {
		s.settled++
		if !st.Sent && claim.Shared && s.tenants[claim.Tenant] != nil {
			s.tenants[claim.Tenant].remove(st.Reservation.Bucket)
		}
		if !st.Sent && s.known() {
			s.q.Remaining++
			if s.q.Limit > 0 {
				s.q.Remaining = min(s.q.Remaining, s.q.Limit)
			}
		}
	}
	if st.Answer == nil {
		return
	}
	a := *st.Answer
	switch {
	case st.Tracked:
		// Every reservation unsettled when this request was sent, or taken
		// since, other than its own, may still reach the upstream after it.
		after := s.seq - st.Reservation.Settled
		if st.Reserved {
			after--
		}
		s.q.Remaining = a.Remaining - int(after)
	case s.known():
		s.q.Remaining = min(s.q.Remaining, a.Remaining-int(st.Inflight))
	default:
		s.q.Remaining = a.Remaining - int(st.Inflight)
	}
	if a.Limit > 0 {
		s.q.Limit = a.Limit
	}
	s.q.ResetAt, s.q.ObservedAt = a.ResetAt, a.ObservedAt
	s.has, s.zero = true, a.Remaining <= 0
}
