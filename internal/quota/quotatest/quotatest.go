// Package quotatest holds the behaviour every quota.Ledger must show, run
// against the in-memory store here and against the Valkey store in the
// enterprise tree.
package quotatest

import (
	"context"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- test support, not security-sensitive
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/quota"
)

// Ledger runs the conformance cases, each on a ledger from newLedger. Keys
// are distinct per case, so newLedger may hand back one shared store.
func Ledger(t *testing.T, newLedger func(t *testing.T) quota.Ledger) {
	cases := []struct {
		name string
		run  func(t *testing.T, l quota.Ledger, key string)
	}{
		{"concurrent reserves stop at the last unit", concurrentReservesStopAtTheLastUnit},
		{"answers in reverse order never count more than is left", reversedAnswers},
		{"answers in any order never send past the limit", anyOrder},
		{"an answer to a request that took no unit resyncs", positionResyncs},
		{"an answer of unknown place only lowers the count", untrackedOnlyLowers},
		{"a refund gives the unit back", refundGivesBack},
		{"none left refuses until the wait is over", exhaustedUntilReset},
		{"a spent count lets one request find out once nothing is in flight", spentCountProbes},
		{"a key never answered for is not counted down", unknownKeyAllows},
		{"a check takes nothing", checkTakesNothing},
		{"the fair share follows its reference model", shareReferenceModel},
		{"a tenant that spent first under a larger share waits while the others take what is left", spentFirst},
		{"an idle tenant's claim lapses", idleClaimLapses},
		{"a refunded pull is not counted against the tenant's share", refundedPullIsNotUse},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t, newLedger(t), Key(t))
		})
	}
}

// Key is a key unique to the test.
func Key(t *testing.T) string {
	return "quotatest:" + t.Name() + ":" + time.Now().Format(time.RFC3339Nano)
}

// Now is the time the cases run at.
var Now = time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)

// Answer is an upstream's report of remaining out of limit, its window an
// hour.
func Answer(limit, remaining int) *quota.Quota {
	return &quota.Quota{Limit: limit, Remaining: remaining, ResetAt: Now.Add(time.Hour), ObservedAt: Now}
}

// Seed sets key's count to remaining of limit, as an answer to a request of
// unknown place with nothing in flight would.
func Seed(t *testing.T, l quota.Ledger, key string, limit, remaining int) {
	t.Helper()
	Settle(t, l, key, Solo, quota.Settlement{Answer: Answer(limit, remaining)})
}

// Settle settles s on key, failing the test on a store error.
func Settle(t *testing.T, l quota.Ledger, key string, claim quota.Claim, s quota.Settlement) {
	t.Helper()
	if s.Now.IsZero() {
		s.Now = Now
	}
	if err := l.Settle(context.Background(), key, claim, s); err != nil {
		t.Fatal(err)
	}
}

// Answered settles r, a reserved request the upstream counted, with an answer
// of remaining out of limit.
func Answered(t *testing.T, l quota.Ledger, key string, claim quota.Claim, r quota.Reservation, limit, remaining int) {
	t.Helper()
	Settle(t, l, key, claim, quota.Settlement{Reservation: r, Tracked: true, Reserved: true, Sent: true, Answer: Answer(limit, remaining)})
}

// Remaining is key's count now.
func Remaining(t *testing.T, l quota.Ledger, key string) int {
	t.Helper()
	q, ok, err := l.Get(context.Background(), key)
	if err != nil || !ok {
		t.Fatalf("Get(%s) = %v, %v", key, ok, err)
	}
	return q.Remaining
}

// Reserve takes one unit for claim at now, failing the test on a store error.
func Reserve(t *testing.T, l quota.Ledger, key string, claim quota.Claim, now time.Time) quota.Outcome {
	t.Helper()
	out, err := l.Reserve(context.Background(), key, claim, true, now)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Solo is a tenant of a key nobody else draws on.
var Solo = quota.Claim{Tenant: "t1"}

func concurrentReservesStopAtTheLastUnit(t *testing.T, l quota.Ledger, key string) {
	Seed(t, l, key, 100, 10)
	var granted, refused atomic.Int64
	var wg sync.WaitGroup
	for range 64 {
		wg.Go(func() {
			out, err := l.Reserve(context.Background(), key, Solo, true, Now)
			switch {
			case err != nil:
				t.Error(err)
			case out.Refused == quota.RefusedNone:
				granted.Add(1)
			default:
				refused.Add(1)
			}
		})
	}
	wg.Wait()
	if granted.Load() != 10 || refused.Load() != 54 {
		t.Fatalf("granted %d, refused %d, want 10 and 54", granted.Load(), refused.Load())
	}
	if got := Remaining(t, l, key); got != 0 {
		t.Fatalf("remaining %d, want 0", got)
	}
}

// 32 requests go together and reach the upstream last first: each answer, in
// that order, leaves the count at no more than the 68 left, and the next
// request, sent alone, sets it right.
func reversedAnswers(t *testing.T, l quota.Ledger, key string) {
	Seed(t, l, key, 100, 100)
	var sent []quota.Reservation
	for range 32 {
		sent = append(sent, Reserve(t, l, key, Solo, Now).Reservation)
	}
	for i := len(sent) - 1; i >= 0; i-- {
		Answered(t, l, key, Solo, sent[i], 100, 99-(len(sent)-1-i))
		if got := Remaining(t, l, key); got > 68 {
			t.Fatalf("after the answer to request %d, remaining %d: more than the 68 left", i, got)
		}
	}
	r := Reserve(t, l, key, Solo, Now).Reservation
	Answered(t, l, key, Solo, r, 100, 67)
	if got := Remaining(t, l, key); got != 67 {
		t.Fatalf("after a request sent alone, remaining %d, want 67", got)
	}
}

// anyOrder sends requests and lets them reach a fake upstream, and come back,
// in a random order, checking that the count never says more is left than the
// upstream will have once what is on its way has reached it; then it pulls one
// at a time until the upstream has none left. The upstream refuses at most the
// one request that found out.
func anyOrder(t *testing.T, l quota.Ledger, key string) {
	const limit = 60
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a repeatable test order, not security
	Seed(t, l, key, limit, limit)
	left := limit
	type pending struct {
		r        quota.Reservation
		reserved bool
		answer   int // -1 until it reaches the upstream
	}
	var inflight []*pending
	refusedByUpstream := 0
	arrive := func(p *pending) {
		switch {
		case !p.reserved:
			p.answer = left
		case left == 0:
			p.answer = 0
			refusedByUpstream++
		default:
			left--
			p.answer = left
		}
	}
	settle := func(i int) {
		p := inflight[i]
		inflight = append(inflight[:i], inflight[i+1:]...)
		Settle(t, l, key, Solo, quota.Settlement{Reservation: p.r, Tracked: true, Reserved: p.reserved, Sent: true, Answer: Answer(limit, p.answer)})
	}
	check := func(step int) {
		toCome := 0
		for _, p := range inflight {
			if p.reserved && p.answer < 0 {
				toCome++
			}
		}
		if got := Remaining(t, l, key); got > left-toCome {
			t.Fatalf("step %d: remaining %d, but the upstream will have %d", step, got, left-toCome)
		}
	}
	for step := range 400 {
		switch op := rng.IntN(10); {
		case op < 4:
			out := Reserve(t, l, key, Solo, Now)
			if out.Refused == quota.RefusedNone {
				inflight = append(inflight, &pending{r: out.Reservation, reserved: true, answer: -1})
			}
		case op < 5:
			r, err := l.Position(context.Background(), key)
			if err != nil {
				t.Fatal(err)
			}
			inflight = append(inflight, &pending{r: r, answer: -1})
		case op < 8:
			var waiting []*pending
			for _, p := range inflight {
				if p.answer < 0 {
					waiting = append(waiting, p)
				}
			}
			if len(waiting) > 0 {
				arrive(waiting[rng.IntN(len(waiting))])
			}
		default:
			var answered []int
			for i, p := range inflight {
				if p.answer >= 0 {
					answered = append(answered, i)
				}
			}
			if len(answered) > 0 {
				settle(answered[rng.IntN(len(answered))])
			}
		}
		check(step)
	}
	for _, p := range inflight {
		if p.answer < 0 {
			arrive(p)
		}
	}
	for len(inflight) > 0 {
		settle(0)
	}
	for range 2 * limit {
		out := Reserve(t, l, key, Solo, Now)
		if out.Refused != quota.RefusedNone {
			break
		}
		p := &pending{r: out.Reservation, reserved: true, answer: -1}
		inflight = append(inflight, p)
		arrive(p)
		settle(0)
	}
	if left != 0 {
		t.Fatalf("the ledger stopped with %d of the upstream's pulls left", left)
	}
	if refusedByUpstream > 1 {
		t.Fatalf("the upstream refused %d requests, want at most the one that found out", refusedByUpstream)
	}
}

func positionResyncs(t *testing.T, l quota.Ledger, key string) {
	Seed(t, l, key, 100, 20)
	for i := range 4 {
		Answered(t, l, key, Solo, Reserve(t, l, key, Solo, Now).Reservation, 100, 19-i)
	}
	at, err := l.Position(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		Reserve(t, l, key, Solo, Now)
	}
	// The HEAD sent after four GETs: the upstream reports 10 left, as someone
	// else on the egress has pulled too.
	Settle(t, l, key, Solo, quota.Settlement{Reservation: at, Tracked: true, Answer: Answer(100, 10)})
	if got := Remaining(t, l, key); got != 8 {
		t.Fatalf("remaining %d, want 8: the two GETs sent after the HEAD are still to come off", got)
	}
}

func untrackedOnlyLowers(t *testing.T, l quota.Ledger, key string) {
	Seed(t, l, key, 100, 20)
	for range 3 {
		Reserve(t, l, key, Solo, Now)
	}
	Settle(t, l, key, Solo, quota.Settlement{Answer: Answer(100, 18), Inflight: 3})
	if got := Remaining(t, l, key); got != 15 {
		t.Fatalf("remaining %d, want 15 (18 less 3 in flight)", got)
	}
	Settle(t, l, key, Solo, quota.Settlement{Answer: Answer(100, 40)})
	if got := Remaining(t, l, key); got != 15 {
		t.Fatalf("remaining %d, want 15: an answer of unknown place never raises the count", got)
	}
}

func refundGivesBack(t *testing.T, l quota.Ledger, key string) {
	Seed(t, l, key, 100, 5)
	out := Reserve(t, l, key, Solo, Now)
	if got := Remaining(t, l, key); got != 4 {
		t.Fatalf("remaining %d after a reservation, want 4", got)
	}
	Settle(t, l, key, Solo, quota.Settlement{Reservation: out.Reservation, Tracked: true, Reserved: true})
	if got := Remaining(t, l, key); got != 5 {
		t.Fatalf("remaining %d after the refund, want 5", got)
	}
}

func exhaustedUntilReset(t *testing.T, l quota.Ledger, key string) {
	Seed(t, l, key, 100, 0)
	out := Reserve(t, l, key, Solo, Now)
	if out.Refused != quota.RefusedExhausted || !out.RetryAt.Equal(Now.Add(time.Hour)) {
		t.Fatalf("with none left: %+v, want refused until the hour is up", out)
	}
	out = Reserve(t, l, key, Solo, Now.Add(time.Hour+time.Second))
	if out.Refused != quota.RefusedNone {
		t.Fatalf("after the wait: %+v, want granted", out)
	}
	if got := Remaining(t, l, key); got != 99 {
		t.Fatalf("remaining %d after the wait, want the limit less one", got)
	}
}

func spentCountProbes(t *testing.T, l quota.Ledger, key string) {
	Seed(t, l, key, 100, 2)
	a, b := Reserve(t, l, key, Solo, Now), Reserve(t, l, key, Solo, Now)
	out := Reserve(t, l, key, Solo, Now)
	if out.Refused != quota.RefusedExhausted || out.RetryAt.After(Now.Add(time.Minute)) {
		t.Fatalf("with two in flight and none counted left: %+v, want refused for a moment", out)
	}
	// Both fail after they were sent, with no answer: the count stays spent.
	for _, r := range []quota.Outcome{a, b} {
		Settle(t, l, key, Solo, quota.Settlement{Reservation: r.Reservation, Tracked: true, Reserved: true, Sent: true})
	}
	probe := Reserve(t, l, key, Solo, Now)
	if probe.Refused != quota.RefusedNone {
		t.Fatalf("nothing in flight, the upstream never said none was left: %+v, want one to go", probe)
	}
	if out := Reserve(t, l, key, Solo, Now); out.Refused != quota.RefusedExhausted {
		t.Fatalf("beside the one finding out: %+v, want refused", out)
	}
	Answered(t, l, key, Solo, probe.Reservation, 100, 40)
	if got := Remaining(t, l, key); got != 40 {
		t.Fatalf("after its answer, remaining %d, want 40", got)
	}
}

func unknownKeyAllows(t *testing.T, l quota.Ledger, key string) {
	a, b := Reserve(t, l, key, Solo, Now), Reserve(t, l, key, Solo, Now)
	if a.Refused != quota.RefusedNone || b.Refused != quota.RefusedNone {
		t.Fatalf("reservations of an unknown key: %+v, %+v", a, b)
	}
	if a.Reservation.Seq <= 0 || b.Reservation.Seq != a.Reservation.Seq+1 {
		t.Fatalf("sequences %d, %d, want consecutive from 1", a.Reservation.Seq, b.Reservation.Seq)
	}
	if _, ok, err := l.Get(context.Background(), key); err != nil || ok {
		t.Fatalf("Get of a key never answered for = %v, %v, want nothing", ok, err)
	}
}

func checkTakesNothing(t *testing.T, l quota.Ledger, key string) {
	Seed(t, l, key, 100, 1)
	for range 3 {
		out, err := l.Reserve(context.Background(), key, Solo, false, Now)
		if err != nil || out.Refused != quota.RefusedNone {
			t.Fatalf("check = %+v, %v", out, err)
		}
	}
	if got := Remaining(t, l, key); got != 1 {
		t.Fatalf("remaining %d after checks, want 1", got)
	}
}
