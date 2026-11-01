package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/fairqueue"
	"github.com/kurra-dev/kurra/internal/registry"
)

// outcomeAdapter is an upstream at host whose n-th fetch is answered by
// fetch.
type outcomeAdapter struct {
	host  string
	n     atomic.Int32
	fetch func(n int) (io.ReadCloser, error)
}

func (a *outcomeAdapter) Name() string         { return "npm" }
func (a *outcomeAdapter) UpstreamHost() string { return a.host }
func (a *outcomeAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	return a.fetch(int(a.n.Add(1)))
}

// timeoutError is a transport's response-header timeout.
type timeoutError struct{}

func (timeoutError) Error() string   { return "net/http: timeout awaiting response headers" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

// stalledBody sends nothing until it is closed.
type stalledBody struct{ closed chan struct{} }

func (b *stalledBody) Read([]byte) (int, error) {
	<-b.closed
	return 0, errors.New("use of closed connection")
}

func (b *stalledBody) Close() error {
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
	return nil
}

// trickleBody sends a byte every few milliseconds, for ever.
type trickleBody struct{}

func (trickleBody) Read(p []byte) (int, error) {
	time.Sleep(3 * time.Millisecond)
	return copy(p, "x"), nil
}
func (trickleBody) Close() error { return nil }

func fetchCold(gw *Gateway, adapter registry.Adapter, name string) error {
	rc, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "a"}, coldArt(name), adapter)
	if err == nil {
		_, err = io.Copy(io.Discard, rc)
		_ = rc.Close()
	}
	return err
}

// Connect errors, response-header timeouts and bodies that stall count
// toward the host's breaker; once it opens, calls are refused at once without
// reaching the upstream.
func TestObserve_FailuresOpenTheBreaker(t *testing.T) {
	gw := inflightGateway(4, 0, WithUpstreamIdleTimeout(20*time.Millisecond))
	adapter := &outcomeAdapter{host: "dead.example", fetch: func(n int) (io.ReadCloser, error) {
		switch n {
		case 1, 2:
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
		case 3, 4:
			return nil, timeoutError{}
		}
		return &stalledBody{closed: make(chan struct{})}, nil
	}}
	for i := range 5 {
		if err := fetchCold(gw, adapter, fmt.Sprintf("f%d", i)); err == nil {
			t.Fatalf("fetch %d succeeded against a dead upstream", i)
		}
	}
	if s := gw.inflightCaps.hosts.Stats(); s.Open != 1 {
		t.Fatalf("hosts open = %d after 5 failures, want 1", s.Open)
	}
	err := fetchCold(gw, adapter, "after")
	var busy *ErrUpstreamBusy
	if !errors.As(err, &busy) || busy.Reason != string(fairqueue.ReasonUpstreamUnavailable) || busy.RetryAfter <= 0 {
		t.Fatalf("err = %v, want the open breaker's refusal", err)
	}
	if n := adapter.n.Load(); n != 5 {
		t.Fatalf("upstream fetches = %d, want 5: the open breaker must not reach it", n)
	}
	if s := gw.inflightCaps.hosts.Stats(); s.AIMDReductions != 1 {
		t.Fatalf("the cap was halved %d times on header timeouts within one period, want once", s.AIMDReductions)
	}
}

// A 4xx other than 429 is the upstream answering, and kurra's own cap on a
// body's time is not the host's doing: neither opens the breaker.
func TestObserve_AnswersAndOwnCutsDoNotOpenTheBreaker(t *testing.T) {
	t.Run("4xx", func(t *testing.T) {
		gw := inflightGateway(4, 0)
		adapter := &outcomeAdapter{host: "auth.example"}
		adapter.fetch = func(int) (io.ReadCloser, error) {
			return nil, &registry.ErrUpstreamStatus{StatusCode: http.StatusForbidden}
		}
		for i := range 10 {
			_ = fetchCold(gw, adapter, fmt.Sprintf("f%d", i))
		}
		if s := gw.inflightCaps.hosts.Stats(); s.Open != 0 {
			t.Fatal("403s opened the breaker")
		}
	})
	t.Run("max fetch time", func(t *testing.T) {
		gw := inflightGateway(4, 0, WithUpstreamMaxFetchTime(5*time.Millisecond))
		adapter := &outcomeAdapter{host: "slow.example", fetch: func(int) (io.ReadCloser, error) { return trickleBody{}, nil }}
		for i := range 6 {
			if err := fetchCold(gw, adapter, fmt.Sprintf("f%d", i)); !errors.Is(err, ErrUpstreamStalled) {
				t.Fatalf("fetch %d: %v, want the cut", i, err)
			}
		}
		if s := gw.inflightCaps.hosts.Stats(); s.Open != 0 {
			t.Fatal("bodies cut at the overall cap opened the breaker")
		}
	})
}

// A 429 from any call that honours throttling pauses the host for its
// caller: calls queued there are refused at once with the upstream's own
// status, as the window before the slot refuses.
func TestObserve_AThrottledCallPausesTheQueue(t *testing.T) {
	gw := inflightGateway(1, time.Minute)
	held := newHeldAdapter()
	adapter := hostHeldAdapter{held, "busy.example"}
	first := fetchInBackground(gw, auth.Principal{TenantID: "a"}, coldArt("a1"), adapter)
	waitUntil(t, "the slot is held", func() bool { return held.fetches.Load() == 1 })
	queued := fetchInBackground(gw, auth.Principal{TenantID: "b"}, coldArt("b1"), adapter)
	waitUntil(t, "the second fetch queues", func() bool { return gw.inflightCaps.artifact.Stats().Waiting == 1 })

	meta := UpstreamCall{Principal: auth.Principal{TenantID: "c"}, Artifact: registry.Artifact{Ecosystem: "npm", Name: "left-pad"}, Adapter: adapter, Kind: UpstreamMetadata, Throttled: true}
	if _, err := CallUpstream(context.Background(), gw, meta, func(context.Context, *registry.Credential) (int, error) {
		return 0, &registry.ErrUpstreamStatus{StatusCode: http.StatusTooManyRequests, RetryAfter: 30 * time.Second}
	}); err == nil {
		t.Fatal("want the 429")
	}
	select {
	case err := <-queued:
		var backoff *ErrUpstreamBackoff
		// The window is the Retry-After, spread up to a fifth later.
		if !errors.As(err, &backoff) || backoff.StatusCode != http.StatusTooManyRequests || backoff.RetryAfter <= 0 || backoff.RetryAfter > 36*time.Second {
			t.Fatalf("queued fetch: %v, want the upstream's 429 with what is left of its window", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the queued fetch waited out the pause")
	}
	close(held.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

// hostOutcome classifies how a call ended, and leaves out what says nothing
// of the host.
func TestHostOutcome(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	live := context.Background()
	for _, tc := range []struct {
		name     string
		ctx      context.Context
		err      error
		pausable bool
		want     fairqueue.Outcome
		reported bool
	}{
		{"served", live, nil, true, fairqueue.Outcome{Kind: fairqueue.OK}, true},
		{"404", live, &registry.ErrUpstreamStatus{StatusCode: 404}, true, fairqueue.Outcome{Kind: fairqueue.OK, Status: 404}, true},
		{"429", live, &registry.ErrUpstreamStatus{StatusCode: 429, RetryAfter: time.Second}, true, fairqueue.Outcome{Kind: fairqueue.Throttled, Status: 429, Pausable: true, RetryAfter: time.Second}, true},
		{"429 not throttled", live, &registry.ErrUpstreamStatus{StatusCode: 429}, false, fairqueue.Outcome{Kind: fairqueue.Throttled, Status: 429}, true},
		{"503", live, &registry.ErrUpstreamStatus{StatusCode: 503}, true, fairqueue.Outcome{Kind: fairqueue.Throttled, Status: 503, Pausable: true}, true},
		{"502", live, fmt.Errorf("wrapped: %w", &registry.ErrUpstreamStatus{StatusCode: 502}), true, fairqueue.Outcome{Kind: fairqueue.Failed, Status: 502}, true},
		{"connect", live, &net.OpError{Op: "dial", Err: errors.New("refused")}, true, fairqueue.Outcome{Kind: fairqueue.Failed}, true},
		{"header timeout", live, timeoutError{}, true, fairqueue.Outcome{Kind: fairqueue.Failed, Timeout: true}, true},
		{"stall", live, fmt.Errorf("cache: fetch upstream: %w", ErrUpstreamStalled), true, fairqueue.Outcome{Kind: fairqueue.Failed}, true},
		{"overall cap", live, errFetchTooLong, true, fairqueue.Outcome{}, false},
		{"caller left", ended, &net.OpError{Op: "read", Err: context.Canceled}, true, fairqueue.Outcome{}, false},
		{"cancelled", live, context.Canceled, true, fairqueue.Outcome{}, false},
		{"kurra's own", live, errors.New("decode failed"), true, fairqueue.Outcome{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := hostOutcome(tc.ctx, tc.err, tc.pausable)
			if ok != tc.reported || got != tc.want {
				t.Fatalf("hostOutcome = %+v, %v; want %+v, %v", got, ok, tc.want, tc.reported)
			}
		})
	}
}
