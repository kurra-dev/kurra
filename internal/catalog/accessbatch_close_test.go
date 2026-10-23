package catalog

import (
	"context"
	"testing"
	"time"
)

// hangingRecorder is a BatchRecorder whose writes wait for their context to
// end, like a database that has stopped answering.
type hangingRecorder struct {
	fakeRecorder
	entered chan struct{}
}

func (h *hangingRecorder) RecordAccessBatch(ctx context.Context, _ []AccessCount) error {
	select {
	case h.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestAccessBatcher_CloseHonoursItsContext(t *testing.T) {
	cases := []struct {
		name string
		// interval is also the timeout of a background flush: Start makes one
		// that outlasts the Close deadline below.
		interval time.Duration
		start    bool
	}{
		{"final flush against a stuck database", time.Hour, false},
		{"a background flush still in flight", 400 * time.Millisecond, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &hangingRecorder{entered: make(chan struct{}, 1)}
			b := NewAccessBatcher(h, tc.interval)
			_ = b.RecordAccess(context.Background(), "a")
			if tc.start {
				b.Start()
				select {
				case <-h.entered:
				case <-time.After(5 * time.Second):
					t.Fatal("the background flush never started")
				}
			}

			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			start := time.Now()
			b.Close(ctx)
			if took := time.Since(start); took > 250*time.Millisecond {
				t.Fatalf("Close took %v with a 50ms context", took)
			}
		})
	}
}

func TestAccessBatcher_SecondCloseDoesNothing(t *testing.T) {
	f := &fakeRecorder{}
	b := NewAccessBatcher(f, time.Hour)
	b.Close(context.Background())
	_ = b.RecordAccess(context.Background(), "a")
	b.Close(context.Background())
	if f.counts()["a"] != 0 {
		t.Fatal("a second Close flushed")
	}
}
