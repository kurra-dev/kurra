package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/config"
)

// fakeNow is a clock a test moves by hand. Its base is far in the future so
// the real-time contexts built from it have not expired.
type fakeNow struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeNow() *fakeNow { return &fakeNow{t: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)} }

func (f *fakeNow) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.t
}

func (f *fakeNow) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.t = f.t.Add(d)
}

func clockOn(f *fakeNow, budget time.Duration) *shutdownClock {
	c := newShutdownClock(budget)
	c.now = f.now
	return c
}

func deadlineOf(t *testing.T, ctx context.Context) time.Time {
	t.Helper()
	d, ok := ctx.Deadline()
	if !ok {
		t.Fatal("context has no deadline")
	}
	return d
}

func TestShutdownClock_DeadlineIsFixedByTheFirstCall(t *testing.T) {
	f := newFakeNow()
	c := clockOn(f, 25*time.Second)
	start := f.now()

	first := c.Deadline()
	f.advance(7 * time.Second)
	var wg sync.WaitGroup
	got := make([]time.Time, 8)
	for i := range got {
		wg.Add(1)
		go func() { defer wg.Done(); got[i] = c.Deadline() }()
	}
	wg.Wait()

	if want := start.Add(25 * time.Second); !first.Equal(want) {
		t.Fatalf("first Deadline = %v, want %v", first, want)
	}
	for i, d := range got {
		if !d.Equal(first) {
			t.Errorf("caller %d saw %v, want %v", i, d, first)
		}
	}
}

func TestShutdownClock_NothingStartsTheClockBeforeTheFirstCall(t *testing.T) {
	f := newFakeNow()
	c := clockOn(f, 25*time.Second)
	f.advance(time.Hour)
	if want := f.now().Add(25 * time.Second); !c.Deadline().Equal(want) {
		t.Fatalf("Deadline = %v, want %v: construction must not start the clock", c.Deadline(), want)
	}
}

// The windows a configuration gives each part of a shutdown. A drain timeout of
// zero is the shutdown as it was before the drain had its own budget.
func TestShutdownBudget_Windows(t *testing.T) {
	const s = time.Second
	cases := []struct {
		name                  string
		grace, timeout, drain time.Duration
		wantDrain, wantBrief  time.Duration
		wantBudget, wantJobs  time.Duration
		wantSoftStop          time.Duration
	}{
		{"defaults", 5 * s, 25 * s, 5 * time.Minute, 5 * time.Minute, 20 * s, 310 * s, 30 * s, 25 * s},
		{"drain off", 5 * s, 25 * s, 0, 20 * s, 20 * s, 30 * s, 30 * s, 25 * s},
		{"drain shorter than the timeout's window", 5 * s, 60 * s, 30 * s, 55 * s, 55 * s, 65 * s, 65 * s, 60 * s},
		{"no grace", 0, 10 * s, time.Minute, time.Minute, 5 * s, 65 * s, 10 * s, 5 * s},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Config{ShutdownAcceptGrace: tc.grace, ShutdownTimeout: tc.timeout, ShutdownDrainTimeout: tc.drain}
			for _, w := range []struct {
				what      string
				got, want time.Duration
			}{
				{"listenerDrain", listenerDrain(cfg), tc.wantDrain},
				{"briefDrain", briefDrain(cfg), tc.wantBrief},
				{"shutdownBudget", shutdownBudget(cfg), tc.wantBudget},
				{"jobsBudget", jobsBudget(cfg), tc.wantJobs},
				{"softStopTimeout", softStopTimeout(jobsBudget(cfg)), tc.wantSoftStop},
			} {
				if w.got != w.want {
					t.Errorf("%s = %v, want %v", w.what, w.got, w.want)
				}
			}
		})
	}
}

// A drain that takes its whole window leaves the final steps the flush reserve
// after it, and the shutdown ends at shutdownBudget; one that ends early leaves
// the jobs' deadline alone.
func TestShutdownClock_DrainWindowsOnTheClock(t *testing.T) {
	const s = time.Second
	for _, tc := range []struct {
		name         string
		drainTook    time.Duration // after the grace
		wantDeadline func(cfg config.Config) time.Duration
	}{
		{"the whole window", 5 * time.Minute, shutdownBudget},
		{"a moment", 2 * s, jobsBudget},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Config{ShutdownAcceptGrace: 5 * s, ShutdownTimeout: 25 * s, ShutdownDrainTimeout: 5 * time.Minute}
			f := newFakeNow()
			c := clockOn(f, jobsBudget(cfg))
			start := f.now()
			c.Deadline()
			f.advance(cfg.ShutdownAcceptGrace)
			dataCtx, cancelData := c.CtxSince(cfg.ShutdownAcceptGrace+listenerDrain(cfg), flushFloor)
			defer cancelData()
			if got := deadlineOf(t, dataCtx).Sub(f.now()); got != listenerDrain(cfg) {
				t.Errorf("listeners get %v after the grace, listenerDrain says %v", got, listenerDrain(cfg))
			}
			briefCtx, cancelBrief := c.CtxSince(cfg.ShutdownAcceptGrace+briefDrain(cfg), flushFloor)
			defer cancelBrief()
			if got := deadlineOf(t, briefCtx).Sub(f.now()); got != briefDrain(cfg) {
				t.Errorf("brief listeners get %v after the grace, briefDrain says %v", got, briefDrain(cfg))
			}
			f.advance(tc.drainTook)
			c.Extend(flushReserve)
			if got, want := c.Deadline().Sub(start), tc.wantDeadline(cfg); got != want {
				t.Errorf("deadline %v after the start, want %v", got, want)
			}
		})
	}
}

func TestShutdownClock_ExtendNeverShortens(t *testing.T) {
	f := newFakeNow()
	c := clockOn(f, 30*time.Second)
	first := c.Deadline()
	c.Extend(time.Second)
	if !c.Deadline().Equal(first) {
		t.Fatalf("Extend moved the deadline from %v to %v", first, c.Deadline())
	}
	f.advance(40 * time.Second)
	c.Extend(5 * time.Second)
	if want := f.now().Add(5 * time.Second); !c.Deadline().Equal(want) {
		t.Fatalf("deadline after Extend = %v, want %v", c.Deadline(), want)
	}
}

// The windows for the default budget and for the smallest one config accepts,
// at several moments after the clock started.
func TestShutdownClock_DerivedContexts(t *testing.T) {
	const s = time.Second
	cases := []struct {
		name         string
		budget       time.Duration
		elapsed      time.Duration // since the first Deadline call
		wantListen   time.Duration // CtxBefore(flushReserve, flushFloor), from the start
		wantStop     time.Duration // CtxBefore(stopMargin, flushFloor)
		wantFlush    time.Duration // Ctx(flushFloor)
		wantSoftStop time.Duration
	}{
		{"default budget, at the start", 25 * s, 0, 20 * s, 22 * s, 25 * s, 20 * s},
		{"default budget, 20s in: the floor outranks the listener window", 25 * s, 20 * s, 21 * s, 22 * s, 25 * s, 20 * s},
		{"default budget, past the stop margin", 25 * s, 23 * s, 24 * s, 24 * s, 25 * s, 20 * s},
		{"default budget, past the deadline: floors apply", 25 * s, 30 * s, 31 * s, 31 * s, 31 * s, 20 * s},
		{"smallest accepted budget", 10 * s, 0, 5 * s, 7 * s, 10 * s, 5 * s},
		{"smallest accepted budget, past the deadline", 10 * s, 12 * s, 13 * s, 13 * s, 13 * s, 5 * s},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeNow()
			c := clockOn(f, tc.budget)
			start := f.now()
			c.Deadline()
			f.advance(tc.elapsed)

			for _, w := range []struct {
				what string
				ctx  func() (context.Context, context.CancelFunc)
				want time.Duration
			}{
				{"listeners", func() (context.Context, context.CancelFunc) { return c.CtxBefore(flushReserve, flushFloor) }, tc.wantListen},
				{"job stop", func() (context.Context, context.CancelFunc) { return c.CtxBefore(stopMargin, flushFloor) }, tc.wantStop},
				{"flush", func() (context.Context, context.CancelFunc) { return c.Ctx(flushFloor) }, tc.wantFlush},
			} {
				ctx, cancel := w.ctx()
				if got := deadlineOf(t, ctx).Sub(start); got != w.want {
					t.Errorf("%s window ends %v after the start, want %v", w.what, got, w.want)
				}
				cancel()
			}
			if got := softStopTimeout(tc.budget); got != tc.wantSoftStop {
				t.Errorf("softStopTimeout = %v, want %v", got, tc.wantSoftStop)
			}
		})
	}
}

func TestShutdownClock_ShareGivesEachCloseItsOwnWindow(t *testing.T) {
	f := newFakeNow()
	c := clockOn(f, 20*time.Second)
	start := f.now()
	c.Deadline()

	ctx, cancel := c.Share(2, flushFloor)
	defer cancel()
	if got := deadlineOf(t, ctx).Sub(start); got != 10*time.Second {
		t.Errorf("first close of two ends %v after the start, want 10s", got)
	}

	// The first close used all its half; the second gets what is left, all of it.
	f.advance(10 * time.Second)
	ctx2, cancel2 := c.Share(1, flushFloor)
	defer cancel2()
	if got := deadlineOf(t, ctx2).Sub(start); got != 20*time.Second {
		t.Errorf("last close ends %v after the start, want 20s", got)
	}

	// Past the deadline a close still gets its floor.
	f.advance(30 * time.Second)
	ctx3, cancel3 := c.Share(2, flushFloor)
	defer cancel3()
	if got := deadlineOf(t, ctx3).Sub(f.now()); got != flushFloor {
		t.Errorf("close after the deadline gets %v, want the %v floor", got, flushFloor)
	}
}

// config.Validate rejects a smaller budget, so these must hold for every budget
// it accepts: a zero soft-stop window would make River wait for jobs forever.
func TestShutdownBudget_MinimumLeavesEveryWindowPositive(t *testing.T) {
	min := config.MinShutdownTimeout
	if min < flushReserve+stopMargin+2*time.Second {
		t.Fatalf("MinShutdownTimeout %v is below flushReserve + stopMargin + 2s", min)
	}
	if softStopTimeout(min) <= 0 {
		t.Fatalf("softStopTimeout(%v) = %v, want > 0", min, softStopTimeout(min))
	}
	// A budget below the minimum is the case Validate exists to refuse.
	below := min - time.Second
	if below-flushReserve-stopMargin >= 2*time.Second {
		t.Fatalf("a %v budget would still leave 2s of slack: raise the minimum with it", below)
	}
	if err := (config.Config{ShutdownTimeout: below, PresignTTL: time.Minute, SettingsCacheTTL: time.Second, UsageFlushInterval: time.Second}).Validate(); err == nil {
		t.Fatalf("Validate accepted a %v shutdown budget", below)
	}
}

func TestCloseWithin(t *testing.T) {
	t.Run("returns when fn does, and runs it once", func(t *testing.T) {
		ran := 0
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		closeWithin(ctx, "quick", func() error { ran++; return nil })
		if ran != 1 {
			t.Fatalf("fn ran %d times", ran)
		}
	})
	t.Run("an error from fn is logged, not returned or hung on", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		closeWithin(ctx, "failing", func() error { return errors.New("boom") })
	})
	t.Run("abandons a blocked fn at the deadline", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		start := time.Now()
		closeWithin(ctx, "stuck", func() error { <-release; return nil })
		if took := time.Since(start); took < 40*time.Millisecond || took > time.Second {
			t.Fatalf("closeWithin took %v, want about the 50ms deadline", took)
		}
	})
}

// serve starts a server the way startServer does, on a listener the test owns.
func serve(t *testing.T, h http.Handler) (*listener, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &listener{srv: &http.Server{Handler: h}, errc: make(chan error, 1), forcedMsg: "test listener forced closed"}
	go func() {
		if err := l.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			l.errc <- err
			return
		}
		l.errc <- nil
	}()
	return l, ln.Addr().String()
}

func slowHandler(started chan<- struct{}, release <-chan struct{}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		started <- struct{}{}
		<-release
	})
}

func TestShutdownListeners_DrainsConcurrentlyAndWaitsForServe(t *testing.T) {
	startedA, releaseA := make(chan struct{}, 1), make(chan struct{})
	a, addrA := serve(t, slowHandler(startedA, releaseA))
	b, addrB := serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	go func() { _, _ = http.Get("http://" + addrA + "/") }()
	<-startedA // A has a request in flight that will not finish for a while

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- shutdownListeners(ctx, a, b) }()

	// B must stop accepting while A is still draining.
	deadline := time.Now().Add(time.Second)
	for {
		c, err := net.DialTimeout("tcp", addrB, 100*time.Millisecond)
		if err != nil {
			break
		}
		_ = c.Close()
		if time.Now().After(deadline) {
			t.Fatal("listener B kept accepting while A drained: shutdown is serial")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case <-done:
		t.Fatal("shutdownListeners returned while A still had a request in flight")
	default:
	}

	close(releaseA)
	if clean := <-done; !clean {
		t.Error("clean = false, want true: A drained inside the window")
	}
}

func TestShutdownListeners_ForcesCloseAtTheDeadlineAndSkipsAnExitedListener(t *testing.T) {
	started, release := make(chan struct{}, 1), make(chan struct{})
	defer close(release)
	stuck, addr := serve(t, slowHandler(started, release))
	go func() { _, _ = http.Get("http://" + addr + "/") }()
	<-started

	// A listener that failed: its error was read by the caller already.
	failed := &listener{srv: &http.Server{}, errc: make(chan error, 1), forcedMsg: "unused", exited: true}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if clean := shutdownListeners(ctx, stuck, failed); clean {
		t.Error("clean = true, want false: the stuck listener was forced closed")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("took %v, want about the 100ms window", took)
	}
}

func TestListener_DoneOnNilNeverFires(t *testing.T) {
	var l *listener
	select {
	case <-l.done():
		t.Fatal("a nil listener's channel fired")
	default:
	}
}
