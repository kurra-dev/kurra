package quotatest

import (
	"context"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- test support, not security-sensitive
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/quota"
)

// window is the share window of the share cases: 6 h in 24 buckets of 15 min,
// a tenant active for 30 min after it last pulled or was refused.
const (
	window = 6 * time.Hour
	bucket = window / 24
	active = window / 12
)

func shared(tenant string) quota.Claim {
	return quota.Claim{Tenant: tenant, Shared: true, Window: window}
}

// answerAt is an answer at now of remaining out of limit.
func answerAt(now time.Time, limit, remaining int) *quota.Quota {
	return &quota.Quota{Limit: limit, Remaining: remaining, ResetAt: now.Add(window), ObservedAt: now}
}

// pull reserves a unit for tenant at now and, granted, settles it with the
// answer the upstream gives, remaining out of limit after it.
func pull(t *testing.T, l quota.Ledger, key, tenant string, now time.Time, limit int, remaining func() int) quota.Outcome {
	t.Helper()
	out := Reserve(t, l, key, shared(tenant), now)
	if out.Refused == quota.RefusedNone {
		Settle(t, l, key, shared(tenant), quota.Settlement{Reservation: out.Reservation, Tracked: true, Reserved: true, Sent: true, Answer: answerAt(now, limit, remaining()), Now: now})
	}
	return out
}

// resync is a HEAD's answer at now: remaining out of limit, nothing spent.
func resync(t *testing.T, l quota.Ledger, key string, now time.Time, limit, remaining int) {
	t.Helper()
	r, err := l.Position(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	Settle(t, l, key, shared(""), quota.Settlement{Reservation: r, Tracked: true, Answer: answerAt(now, limit, remaining), Now: now})
}

// shareModel is the reference the ledger's share is checked against: each
// tenant's pulls and refusals as they happened, and the upstream's count.
type shareModel struct {
	limit  int
	pulls  map[string][]time.Time // each tenant's pulls
	seen   map[string]time.Time   // when each tenant last pulled or was refused
	upPull []time.Time            // every pull the upstream counted
}

func (m *shareModel) bucketOf(at time.Time) int64 { return at.UnixNano() / int64(bucket) }

// used is tenant's pulls in the 24 buckets up to now's.
func (m *shareModel) used(tenant string, now time.Time) int {
	cur, n := m.bucketOf(now), 0
	for _, at := range m.pulls[tenant] {
		if b := m.bucketOf(at); b > cur-24 && b <= cur {
			n++
		}
	}
	return n
}

// left is what the upstream has left at now: its limit less the pulls of the
// last window.
func (m *shareModel) left(now time.Time) int {
	n := 0
	for _, at := range m.upPull {
		if now.Sub(at) < window {
			n++
		}
	}
	return m.limit - n
}

// decide is what tenant asking at now is owed: granted, refused for its share
// or refused for nothing left, with the share and what the other active
// tenants are owed.
func (m *shareModel) decide(tenant string, now time.Time) (quota.Refusal, int, int) {
	left := m.left(now)
	if left <= 0 {
		return quota.RefusedExhausted, 0, 0
	}
	var others []string
	for name, at := range m.seen {
		if name != tenant && at.After(now.Add(-active)) {
			others = append(others, name)
		}
	}
	n := len(others) + 1
	s := m.limit / n
	if m.limit%n != 0 {
		s++
	}
	owed := 0
	for _, u := range others {
		owed += max(0, s-m.used(u, now))
	}
	if m.used(tenant, now) >= s && left-1 < owed {
		return quota.RefusedShare, s, owed
	}
	return quota.RefusedNone, s, owed
}

// Random tenants arrive, pull and go idle for long spells, and the upstream's
// count is resynced before each request as a HEAD would. Every decision of the
// ledger is the model's, and each holds the share's properties: nobody under
// their share is refused while anything is left; nobody takes past their share
// what an active tenant is still owed; nothing nobody is owed is withheld; and
// a tenant idle for 30 minutes is owed nothing.
func shareReferenceModel(t *testing.T, l quota.Ledger, key string) {
	const limit = 40
	rng := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // a repeatable test order, not security
	m := &shareModel{limit: limit, pulls: map[string][]time.Time{}, seen: map[string]time.Time{}}
	tenants := []string{"a", "b", "c", "d", "e"}
	awake := map[string]time.Time{}
	now := Now
	seen := map[quota.Refusal]int{}
	defer func() {
		if seen[quota.RefusedNone] == 0 || seen[quota.RefusedShare] == 0 || seen[quota.RefusedExhausted] == 0 {
			t.Errorf("the run saw %v: want grants and both refusals", seen)
		}
	}()
	for step := range 3000 {
		now = now.Add(time.Duration(rng.IntN(int(4 * time.Minute))))
		// Tenants fall asleep for up to two hours, and wake.
		for _, name := range tenants {
			if now.After(awake[name]) && rng.IntN(20) == 0 {
				awake[name] = now.Add(time.Duration(rng.IntN(int(90 * time.Minute))))
			}
		}
		var up []string
		for _, name := range tenants {
			if now.Before(awake[name]) {
				up = append(up, name)
			}
		}
		if len(up) == 0 {
			continue
		}
		tenant := up[rng.IntN(len(up))]
		resync(t, l, key, now, limit, m.left(now))

		want, s, owed := m.decide(tenant, now)
		left, used := m.left(now), m.used(tenant, now)
		out := pull(t, l, key, tenant, now, limit, func() int { return m.left(now) - 1 })
		if out.Refused != want {
			t.Fatalf("step %d: %s (used %d, share %d, others owed %d, left %d) = %v, the model says %v",
				step, tenant, used, s, owed, left, out.Refused, want)
		}
		seen[out.Refused]++
		switch out.Refused {
		case quota.RefusedNone:
			m.pulls[tenant] = append(m.pulls[tenant], now)
			m.upPull = append(m.upPull, now)
			if used >= s && left-1 < owed {
				t.Fatalf("step %d: %s took past its share what others are owed", step, tenant)
			}
		case quota.RefusedShare:
			if used < s {
				t.Fatalf("step %d: %s refused under its share with %d left", step, tenant, left)
			}
			if owed <= left-1 {
				t.Fatalf("step %d: %s refused a pull nobody is owed", step, tenant)
			}
			if !out.RetryAt.After(now) || out.RetryAt.After(now.Add(window)) {
				t.Fatalf("step %d: retry at %s, want within the window", step, out.RetryAt)
			}
		}
		m.seen[tenant] = now
	}
}

// Three tenants share a limit of 90. One pulls 50 while it is the only one
// active, under a share of 90; the other two then pull once each, so each
// share is 30 and they are owed 58 between them where only 38 are left. The
// first is refused until its pulls age out of the window, and the other two
// take what is left first come, each up to its share of 30.
func spentFirst(t *testing.T, l quota.Ledger, key string) {
	const limit = 90
	left := limit
	remaining := func() int { left--; return left }
	Seed(t, l, key, limit, limit)
	now := Now
	for range 50 {
		if out := pull(t, l, key, "first", now, limit, remaining); out.Refused != quota.RefusedNone {
			t.Fatalf("alone on the key: %+v", out)
		}
	}
	now = now.Add(time.Minute)
	for _, name := range []string{"second", "third"} {
		if out := pull(t, l, key, name, now, limit, remaining); out.Refused != quota.RefusedNone {
			t.Fatalf("%s's first pull: %+v", name, out)
		}
	}

	out := pull(t, l, key, "first", now, limit, remaining)
	if out.Refused != quota.RefusedShare {
		t.Fatalf("the first tenant, over its share of 30: %+v, want refused for its share", out)
	}
	if early, late := Now.Add(window-bucket), Now.Add(window); out.RetryAt.Before(early) || out.RetryAt.After(late) {
		t.Fatalf("retry at %s, want when its 50 pulls leave the window, between %s and %s", out.RetryAt, early, late)
	}

	got := 0
	for pull(t, l, key, "second", now, limit, remaining).Refused == quota.RefusedNone {
		got++
	}
	if got != 29 || left != 9 {
		t.Fatalf("the second took %d more, leaving %d; want 29 more, to its share of 30, leaving 9", got, left)
	}
	got = 0
	for pull(t, l, key, "third", now, limit, remaining).Refused == quota.RefusedNone {
		got++
	}
	if got != 9 || left != 0 {
		t.Fatalf("the third took %d more, leaving %d; want the 9 left", got, left)
	}
	if out := pull(t, l, key, "third", now, limit, remaining); out.Refused != quota.RefusedExhausted {
		t.Fatalf("with none left: %+v, want exhausted", out)
	}
}

// Two tenants share a limit of 60: at 30 each, one has its share and the
// other has used 5, so the first may not take the 25 the other is owed. Once
// the other has been idle 30 minutes, the first is the only active tenant and
// takes them.
func idleClaimLapses(t *testing.T, l quota.Ledger, key string) {
	const limit = 60
	left := limit
	remaining := func() int { left--; return left }
	Seed(t, l, key, limit, limit)
	now := Now
	for range 5 {
		pull(t, l, key, "idle", now, limit, remaining)
	}
	for range 30 {
		if out := pull(t, l, key, "busy", now, limit, remaining); out.Refused != quota.RefusedNone {
			t.Fatalf("under its share: %+v", out)
		}
	}
	// 25 left, all owed to the idle tenant.
	if out := pull(t, l, key, "busy", now, limit, remaining); out.Refused != quota.RefusedShare {
		t.Fatalf("at its share with 25 owed to the other: %+v, want refused", out)
	}
	now = now.Add(active + time.Second)
	if out := pull(t, l, key, "busy", now, limit, remaining); out.Refused != quota.RefusedNone {
		t.Fatalf("after the other's 30 minutes idle: %+v, want granted", out)
	}
}

func refundedPullIsNotUse(t *testing.T, l quota.Ledger, key string) {
	const limit = 10
	Seed(t, l, key, limit, limit)
	now := Now
	left := limit
	remaining := func() int { left--; return left }
	pull(t, l, key, "other", now, limit, remaining)
	for range 4 {
		pull(t, l, key, "t", now, limit, remaining)
	}
	// Its fifth never leaves: given back, it is not counted toward its share
	// of 5, so it may still take one.
	out := Reserve(t, l, key, shared("t"), now)
	Settle(t, l, key, shared("t"), quota.Settlement{Reservation: out.Reservation, Tracked: true, Reserved: true, Now: now})
	if got := pull(t, l, key, "t", now, limit, remaining); got.Refused != quota.RefusedNone {
		t.Fatalf("after a refund: %+v, want its fifth pull granted", got)
	}
	if got := pull(t, l, key, "t", now, limit, remaining); got.Refused != quota.RefusedShare {
		t.Fatalf("its sixth: %+v, want refused for its share of 5", got)
	}
}
