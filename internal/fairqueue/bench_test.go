package fairqueue

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/eventclock"
)

// BenchmarkDispatcher_AcquireRelease takes and gives back a slot from
// concurrent callers spread over tenants and four hosts, on the real clock.
// Under "room" the caps never bind, so it measures the lock and the
// bookkeeping; under "bound" at most half the callers fit, so it measures
// queueing and hand-off too. lockwait-ns/op is the time spent waiting for
// the dispatcher's lock; refused/op counts the bounds' refusals, each
// retried at once.
func BenchmarkDispatcher_AcquireRelease(b *testing.B) {
	for _, mode := range []string{"room", "bound"} {
		for _, conc := range []int{1, 64, 1000} {
			for _, tenants := range []int{1, 10, 300} {
				b.Run(fmt.Sprintf("%s/concurrent=%d/tenants=%d", mode, conc, tenants), func(b *testing.B) {
					benchAcquireRelease(b, mode, conc, tenants)
				})
			}
		}
	}
}

func benchAcquireRelease(b *testing.B, mode string, conc, tenants int) {
	perHost := 1 << 16
	if mode == "bound" {
		perHost = max(1, conc/8)
	}
	var lockWait, refused atomic.Int64
	d := New(eventclock.Real{}, Config{
		PerHost: perHost, QueueWait: time.Minute,
		LockWait: func(w time.Duration) { lockWait.Add(int64(w)) },
	})
	d.SetTenantCount(tenants)
	reqs := make([]Request, conc)
	for i := range reqs {
		tn := fmt.Sprintf("t%d", i%tenants)
		reqs[i] = Request{Tenant: tn, Principal: fmt.Sprintf("%s-p%d", tn, i%3), Mirror: fmt.Sprintf("m%d", i%2), Host: fmt.Sprintf("h%d", i%4)}
	}
	ctx := context.Background()
	var next atomic.Int64
	var wg sync.WaitGroup
	b.ReportAllocs()
	b.ResetTimer()
	for g := range conc {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := reqs[g]
			for next.Add(1) <= int64(b.N) {
				release, err := d.Acquire(ctx, r)
				var busy *Busy
				switch {
				case errors.As(err, &busy):
					refused.Add(1)
				case err != nil:
					b.Error(err)
					return
				}
				release()
			}
		}()
	}
	wg.Wait()
	b.StopTimer()
	b.ReportMetric(float64(lockWait.Load())/float64(b.N), "lockwait-ns/op")
	b.ReportMetric(float64(refused.Load())/float64(b.N), "refused/op")
	if s := d.Stats(); s.Waiting != 0 || s.Executing != 0 {
		b.Fatalf("left %+v", s)
	}
}

// BenchmarkDispatcher_HandOff releases a slot and queues a replacement while
// the replica total binds, so each release hands its slot to a waiter picked
// across every host with waiters.
func BenchmarkDispatcher_HandOff(b *testing.B) {
	for _, hosts := range []int{1, 16, 256} {
		b.Run(fmt.Sprintf("hosts=%d", hosts), func(b *testing.B) {
			d := New(eventclock.NewFake(start), Config{PerHost: 8, Total: 64, QueueWait: time.Hour})
			d.SetTenantCount(2)
			var running []*entry
			d.onStart = func(e *entry) { running = append(running, e) }
			submit := func(r Request) {
				hs := d.table.ref(r.Host)
				d.lock()
				defer d.unlock()
				d.tickLocked()
				var busy *Busy
				if _, err := d.submitLocked(r, hs); err != nil && !errors.As(err, &busy) {
					b.Fatal(err)
				}
			}
			reqs := make([]Request, 0, 20*hosts)
			for i := range cap(reqs) {
				reqs = append(reqs, Request{Tenant: fmt.Sprintf("t%d", i%20), Principal: "p", Mirror: "m", Host: fmt.Sprintf("h%d", i%hosts)})
			}
			reqFor := func(i int) Request { return reqs[i%len(reqs)] }
			// Within every bound: at most 56 per host and 400 in all.
			for i := range min(56*hosts, 400) {
				submit(reqFor(i))
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				e := running[0]
				running = running[1:]
				e.release()
				submit(reqFor(i))
			}
		})
	}
}
