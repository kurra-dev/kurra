package cache

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var errBoom = errors.New("boom")

func TestSingleflightGroup_CoalescesConcurrentCalls(t *testing.T) {
	g := newSingleflightGroup()

	const callers = 20
	release := make(chan struct{})
	var calls atomic.Int32

	var done sync.WaitGroup
	done.Add(callers)

	errs := make([]error, callers)
	for i := range callers {
		go func(i int) {
			defer done.Done()
			errs[i] = g.Do("k", func() error {
				calls.Add(1)
				<-release // hold the call open until every caller has queued up
				return nil
			})
		}(i)
	}

	// Give every goroutine a chance to reach Do and either become the
	// leader or start waiting on it before we let the leader finish.
	time.Sleep(50 * time.Millisecond)
	close(release)
	done.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("fn called %d times, want 1", got)
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d: unexpected error: %v", i, err)
		}
	}
}

func TestSingleflightGroup_PropagatesError(t *testing.T) {
	g := newSingleflightGroup()

	wantErr := errBoom
	var wg sync.WaitGroup
	errs := make([]error, 5)
	release := make(chan struct{})

	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = g.Do("k", func() error {
				<-release
				return wantErr
			})
		}(i)
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	for i, err := range errs {
		if err != wantErr {
			t.Fatalf("caller %d: got err %v, want %v", i, err, wantErr)
		}
	}
}

func TestSingleflightGroup_SequentialCallsBothRun(t *testing.T) {
	g := newSingleflightGroup()

	var calls atomic.Int32
	fn := func() error {
		calls.Add(1)
		return nil
	}

	if err := g.Do("k", fn); err != nil {
		t.Fatalf("first Do: %v", err)
	}
	if err := g.Do("k", fn); err != nil {
		t.Fatalf("second Do: %v", err)
	}

	// Once a call for "k" has completed and been evicted from the group,
	// a later call for the same key must run again, not replay the first
	// call's (now stale) result.
	if got := calls.Load(); got != 2 {
		t.Fatalf("fn called %d times, want 2", got)
	}
}
