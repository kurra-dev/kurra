package hosted

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRebuilds_ConcurrentCallersShareOneRun(t *testing.T) {
	var r Rebuilds
	var runs atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{})
	fn := func(context.Context) error {
		if runs.Add(1) == 1 {
			close(started)
		}
		<-release
		return nil
	}

	const callers = 16
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	wg.Go(func() { errs <- r.Do(context.Background(), "k", fn) })
	<-started
	for range callers - 1 {
		wg.Go(func() { errs <- r.Do(context.Background(), "k", fn) })
	}
	time.Sleep(50 * time.Millisecond) // let the others join
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("Do = %v", err)
		}
	}
	if n := runs.Load(); n != 1 {
		t.Fatalf("fn ran %d times for %d concurrent callers, want 1", n, callers)
	}

	// A call after the run ended runs fn again.
	if err := r.Do(context.Background(), "k", func(context.Context) error { runs.Add(1); return nil }); err != nil || runs.Load() != 2 {
		t.Fatalf("a later call: err %v, runs %d, want a second run", err, runs.Load())
	}
}

func TestRebuilds_AFailureReachesEveryWaiterAndTheNextCallRetries(t *testing.T) {
	var r Rebuilds
	boom := errors.New("storage down")
	release, started := make(chan struct{}), make(chan struct{})
	var once sync.Once
	fn := func(context.Context) error {
		once.Do(func() { close(started) })
		<-release
		return boom
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	wg.Go(func() { errs <- r.Do(context.Background(), "k", fn) })
	<-started
	for range 3 {
		wg.Go(func() { errs <- r.Do(context.Background(), "k", fn) })
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, boom) {
			t.Fatalf("Do = %v, want the run's error", err)
		}
	}
	if err := r.Do(context.Background(), "k", func(context.Context) error { return nil }); err != nil {
		t.Fatalf("the call after a failure = %v, want a fresh run", err)
	}
}

func TestRebuilds_AWaiterLeavesWithItsContextAndTheRunGoesOn(t *testing.T) {
	var r Rebuilds
	release, done := make(chan struct{}), make(chan error, 1)
	fn := func(ctx context.Context) error {
		<-release
		done <- ctx.Err()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	if err := r.Do(ctx, "k", fn); !errors.Is(err, context.Canceled) {
		t.Fatalf("Do = %v, want the caller's cancellation", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("the run's context ended with its caller's: %v", err)
	}
}

func TestRebuilds_KeysAreIndependent(t *testing.T) {
	var r Rebuilds
	release := make(chan struct{})
	go func() { _ = r.Do(context.Background(), "a", func(context.Context) error { <-release; return nil }) }()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := r.Do(ctx, "b", func(context.Context) error { return nil }); err != nil {
		t.Fatalf("a run of another key waited: %v", err)
	}
}

func TestRebuilds_APanicIsAnError(t *testing.T) {
	var r Rebuilds
	if err := r.Do(context.Background(), "k", func(context.Context) error { panic("bad index") }); err == nil {
		t.Fatal("Do = nil after a panic")
	}
}
