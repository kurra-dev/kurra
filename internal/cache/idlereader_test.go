package cache

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// slowSource sends one byte per Read after a pause, after first sending fast.
type slowSource struct {
	fast  *bytes.Reader
	pause time.Duration
}

func (s *slowSource) Read(p []byte) (int, error) {
	if s.fast != nil && s.fast.Len() > 0 {
		return s.fast.Read(p)
	}
	time.Sleep(s.pause)
	p[0] = 'x'
	return 1, nil
}

func (s *slowSource) Close() error { return nil }

func guarded(rc io.ReadCloser, minRate int64, grace, window time.Duration) io.ReadCloser {
	g := &Gateway{upstreamMinRate: minRate, upstreamMinRateGrace: grace, upstreamIdleTimeout: time.Second}
	r := g.withIdleTimeout(rc)
	r.(*idleReader).window = window
	return r
}

// A consumer that is slow to come back for more does not count against the
// upstream: the floor is measured over time spent waiting on it.
func TestIdleReader_ASlowConsumerDoesNotTripTheFloor(t *testing.T) {
	body := strings.Repeat("x", 3000)
	r := guarded(io.NopCloser(strings.NewReader(body)), 10_000, 20*time.Millisecond, time.Second)
	buf := make([]byte, 100)
	deadline := time.Now().Add(300 * time.Millisecond)
	var err error
	for err == nil && time.Now().Before(deadline) {
		_, err = r.Read(buf)
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("a slow consumer of a fast upstream got %v", err)
	}
}

// An upstream that is itself slow is ended once the grace has passed.
func TestIdleReader_ASlowUpstreamTripsTheFloor(t *testing.T) {
	r := guarded(&slowSource{pause: 2 * time.Millisecond}, 10_000, 30*time.Millisecond, time.Second)
	if _, err := io.Copy(io.Discard, r); !errors.Is(err, ErrUpstreamStalled) {
		t.Fatalf("got %v, want ErrUpstreamStalled", err)
	}
}

// A fast start does not buy a body that then slows to a trickle a pass for
// the rest of the transfer: the rate is that of the recent window.
func TestIdleReader_ATrickleAfterAFastStartIsEnded(t *testing.T) {
	src := &slowSource{fast: bytes.NewReader(bytes.Repeat([]byte("x"), 8<<20)), pause: 2 * time.Millisecond}
	r := guarded(src, 10_000, 30*time.Millisecond, 100*time.Millisecond)
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, r)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrUpstreamStalled) {
			t.Fatalf("got %v, want ErrUpstreamStalled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a trickle after a fast start is still being read")
	}
}

// The stall names the upstream as the leg that ended the transfer.
func TestErrUpstreamStalled_NamesTheUpstream(t *testing.T) {
	var term interface{ TransferTerminator() string }
	if !errors.As(ErrUpstreamStalled, &term) || term.TransferTerminator() != "upstream_timeout" {
		t.Fatalf("ErrUpstreamStalled does not name the upstream as the terminator")
	}
}
