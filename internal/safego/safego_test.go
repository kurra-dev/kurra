package safego

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// syncBuffer is a log sink safe for the goroutines under test.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// testGroup returns a Group over a real counter and a captured log.
func testGroup(t *testing.T) (*Group, *sdkmetric.ManualReader, *syncBuffer) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })
	counter, err := PanicCounter(mp)
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	return NewGroup(slog.New(slog.NewTextHandler(logs, nil)), counter), reader, logs
}

// panicCount returns the recorded panics for name, and the metric's name.
func panicCount(t *testing.T, r *sdkmetric.ManualReader, name string) (int64, string) {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				continue
			}
			for _, dp := range sum.DataPoints {
				if v, ok := dp.Attributes.Value(attribute.Key("name")); ok && v.AsString() == name {
					return dp.Value, m.Name
				}
			}
		}
	}
	return 0, ""
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func wait(t *testing.T, g *Group) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := g.Wait(ctx); err != nil {
		t.Fatalf("Wait: %v", err)
	}
}

func TestGo_RecoversPanicLogsAndCounts(t *testing.T) {
	g, reader, logs := testGroup(t)

	g.Go(context.Background(), "boom", func(context.Context) { panic("kaboom") })
	wait(t, g)

	n, metricName := panicCount(t, reader, "boom")
	if n != 1 || metricName != "goroutine.panics" {
		t.Fatalf("panics = %d on %q, want 1 on goroutine.panics", n, metricName)
	}
	out := logs.String()
	for _, want := range []string{"level=ERROR", "name=boom", "kaboom", "safego_test.go"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

func TestGo_NilCounterAndLogger(t *testing.T) {
	g := NewGroup(nil, nil)
	g.Go(context.Background(), "boom", func(context.Context) { panic("kaboom") })
	wait(t, g)
}

func TestGo_PassesContextUntouched(t *testing.T) {
	type key struct{}
	g := NewGroup(nil, nil)
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "v"))
	cancel() // already cancelled: Go must not detach or replace it
	got := make(chan context.Context, 1)
	g.Go(ctx, "ctx", func(c context.Context) { got <- c })
	wait(t, g)
	if c := <-got; c != ctx {
		t.Fatalf("fn received %v, want the caller's context", c)
	}
}

func TestWait_NothingRunning(t *testing.T) {
	g := NewGroup(nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := g.Wait(ctx); err != nil {
		t.Fatalf("Wait on an idle group with a dead context = %v, want nil", err)
	}
}

func TestWait_ReturnsWhenDrained(t *testing.T) {
	g := NewGroup(nil, nil)
	release := make(chan struct{})
	var finished atomic.Int32
	for range 5 {
		g.Go(context.Background(), "work", func(context.Context) {
			<-release
			finished.Add(1)
		})
	}
	waited := make(chan error, 1)
	go func() { waited <- g.Wait(context.Background()) }()

	select {
	case err := <-waited:
		t.Fatalf("Wait returned %v with work running", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-waited; err != nil {
		t.Fatalf("Wait = %v", err)
	}
	if finished.Load() != 5 {
		t.Fatalf("finished = %d, want 5", finished.Load())
	}
}

func TestWait_DeadlineNamesStragglers(t *testing.T) {
	g, _, logs := testGroup(t)
	release := make(chan struct{})
	defer close(release)
	g.Go(context.Background(), "slow-put", func(context.Context) { <-release })
	g.Go(context.Background(), "slow-put", func(context.Context) { <-release })
	g.Go(context.Background(), "slow-hook", func(context.Context) { <-release })
	g.Go(context.Background(), "quick", func(context.Context) {})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := g.Wait(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait = %v, want DeadlineExceeded", err)
	}
	out := logs.String()
	if !strings.Contains(out, "slow-put") || !strings.Contains(out, "slow-hook") || strings.Contains(out, "quick") {
		t.Fatalf("log should name exactly the stragglers:\n%s", out)
	}
	if !strings.Contains(out, "count=3") {
		t.Fatalf("log should count 3 stragglers:\n%s", out)
	}
}

// Work started while Wait is blocked is neither refused nor missed: Wait does
// not return until it has finished too.
func TestGo_DuringWait(t *testing.T) {
	g := NewGroup(nil, nil)
	started := make(chan struct{})
	release := make(chan struct{})
	var nested atomic.Bool
	g.Go(context.Background(), "parent", func(ctx context.Context) {
		close(started)
		<-release
		g.Go(ctx, "child", func(context.Context) {
			time.Sleep(20 * time.Millisecond)
			nested.Store(true)
		})
	})
	<-started

	waited := make(chan error, 1)
	go func() { waited <- g.Wait(context.Background()) }()
	time.Sleep(10 * time.Millisecond) // Wait is blocked now
	close(release)

	if err := <-waited; err != nil {
		t.Fatalf("Wait = %v", err)
	}
	if !nested.Load() {
		t.Fatal("Wait returned before the goroutine started during it finished")
	}
}

// Concurrent Go and Wait on an idle group is what sync.WaitGroup forbids; this
// is the race detector's check that Group allows it.
func TestGo_ConcurrentWithWaitRace(t *testing.T) {
	g := NewGroup(nil, nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 200 {
				g.Go(context.Background(), "w", func(context.Context) {})
			}
		}()
		go func() {
			defer wg.Done()
			for range 200 {
				_ = g.Wait(context.Background())
			}
		}()
	}
	wg.Wait()
	wait(t, g)
}

func TestSupervise_RestartsAfterPanicsThenStopsOnNormalReturn(t *testing.T) {
	g, reader, _ := testGroup(t)
	g.backoffMin, g.backoffMax = time.Millisecond, 4*time.Millisecond

	var calls int
	g.Supervise(context.Background(), "loop", func(context.Context) {
		calls++
		if calls <= 3 {
			panic("again")
		}
	})
	if calls != 4 {
		t.Fatalf("calls = %d, want 4 (3 panics, then a normal return that ends it)", calls)
	}
	if n, _ := panicCount(t, reader, "loop"); n != 3 {
		t.Fatalf("panics counted = %d, want 3", n)
	}
}

func TestSupervise_BackoffDoublesToCeilingAndResetsAfterAStableRun(t *testing.T) {
	g, _, _ := testGroup(t)
	g.backoffMin, g.backoffMax, g.stableAfter = time.Second, 8*time.Second, 50*time.Millisecond
	var slept []time.Duration
	g.sleep = func(_ context.Context, d time.Duration) bool {
		slept = append(slept, d)
		return true
	}

	var calls int
	g.Supervise(context.Background(), "loop", func(context.Context) {
		calls++
		switch {
		case calls <= 6:
			panic("fast")
		case calls == 7:
			time.Sleep(80 * time.Millisecond) // a stable run, then a panic
			panic("late")
		case calls == 8:
			panic("fast again")
		}
	})
	want := []time.Duration{1, 2, 4, 8, 8, 8, 1, 2}
	for i := range want {
		want[i] *= time.Second
	}
	if !slices.Equal(slept, want) {
		t.Fatalf("backoffs = %v, want %v", slept, want)
	}
}

func TestSupervise_StopsOnContext(t *testing.T) {
	t.Run("while running", func(t *testing.T) {
		g := NewGroup(nil, nil)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			g.Supervise(ctx, "loop", func(ctx context.Context) { <-ctx.Done() })
		}()
		cancel()
		<-done
	})
	t.Run("during the pause after a panic", func(t *testing.T) {
		g := NewGroup(nil, nil) // real sleep, 1s pause
		ctx, cancel := context.WithCancel(context.Background())
		var calls atomic.Int32
		done := make(chan struct{})
		go func() {
			defer close(done)
			g.Supervise(ctx, "loop", func(context.Context) {
				calls.Add(1)
				panic("x")
			})
		}()
		waitFor(t, "first panic", func() bool { return calls.Load() == 1 })
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second / 2):
			t.Fatal("Supervise did not stop during its backoff pause")
		}
		if calls.Load() != 1 {
			t.Fatalf("calls = %d, want no restart after cancel", calls.Load())
		}
	})
	t.Run("already done", func(t *testing.T) {
		g := NewGroup(nil, nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		g.Supervise(ctx, "loop", func(context.Context) { t.Error("fn ran with a dead context") })
	})
}

func TestSupervise_IsNotCountedByWait(t *testing.T) {
	g := NewGroup(nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	go g.Supervise(ctx, "loop", func(ctx context.Context) { close(started); <-ctx.Done() })
	<-started
	wait(t, g)
}

func TestNoGoroutineLeak(t *testing.T) {
	leaked := func() bool {
		buf := make([]byte, 1<<20)
		return strings.Contains(string(buf[:runtime.Stack(buf, true)]), "safego.(*Group)")
	}

	g, _, _ := testGroup(t)
	g.backoffMin, g.backoffMax = time.Microsecond, time.Microsecond
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := range 50 {
		g.Go(ctx, "one", func(context.Context) {
			if i%2 == 0 {
				panic("p")
			}
		})
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.Supervise(ctx, "loop", func(ctx context.Context) {
				if i%3 == 0 {
					panic("p")
				}
				<-ctx.Done()
			})
		}()
	}
	wait(t, g)
	cancel()
	wg.Wait()
	waitFor(t, "safego goroutines to exit", func() bool { return !leaked() })
}
