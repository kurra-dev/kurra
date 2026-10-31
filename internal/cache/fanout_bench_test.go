package cache

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/safego"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

const (
	// fanOutCallers is how many requests ask for one cold file at once.
	fanOutCallers = 50
	// fanOutRate is how fast the upstream sends, in bytes per second.
	fanOutRate = 4 << 20
	// fanOutSize is the file's size: half a second at fanOutRate.
	fanOutSize = 2 << 20
	// fanOutHeldAfter is how long after cancelling its context a request may
	// take to return before it counts as a handler held by the fill.
	fanOutHeldAfter = 20 * time.Millisecond
)

// rateAdapter sends size bytes per fetch at rate bytes per second, and counts
// the fetches and the bytes sent.
type rateAdapter struct {
	fakeAdapter
	size, rate int64
	calls      loadtest.Counter
	sent       atomic.Int64
}

func (a *rateAdapter) Fetch(ctx context.Context, _ registry.Artifact) (io.ReadCloser, error) {
	a.calls.Add(1)
	return io.NopCloser(&rateReader{ctx: ctx, left: a.size, rate: a.rate, start: time.Now(), sent: &a.sent}), nil
}

// FetchMetadata answers a document of size bytes after the time rate takes to
// send it.
func (a *rateAdapter) FetchMetadata(ctx context.Context, _ registry.Artifact, _ *registry.Credential, _ string) (registry.MetadataResult, error) {
	a.calls.Add(1)
	t := time.NewTimer(time.Duration(a.size) * time.Second / time.Duration(a.rate))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return registry.MetadataResult{}, ctx.Err()
	case <-t.C:
	}
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: make([]byte, a.size), ContentType: "application/json"}, nil
}

var _ registry.MetadataAdapter = (*rateAdapter)(nil)

// rateReader is left bytes sent no faster than rate, from start.
type rateReader struct {
	ctx   context.Context
	left  int64
	rate  int64
	start time.Time
	done  int64
	sent  *atomic.Int64
}

func (r *rateReader) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n := min(int64(len(p)), 32<<10, r.left)
	if d := time.Duration(r.done+n)*time.Second/time.Duration(r.rate) - time.Since(r.start); d > 0 {
		t := time.NewTimer(d)
		select {
		case <-r.ctx.Done():
			t.Stop()
			return 0, r.ctx.Err()
		case <-t.C:
		}
	}
	clear(p[:n])
	r.done += n
	r.left -= n
	r.sent.Add(n)
	return int(n), nil
}

// fanOutStats is what BenchmarkMiss_FanOutSlowUpstream and its metadata twin
// measure beyond loadtest.Run's own numbers.
type fanOutStats struct {
	// held is the requests still inside the gateway fanOutHeldAfter after
	// their own context ended.
	held      loadtest.Gauge
	followers loadtest.Latencies
	// cancelledReturn sums how long the cancelled request took to return.
	cancelledReturn atomic.Int64
}

// fanOutOp returns one operation: fanOutCallers requests for a cold file
// named after the operation. The first starts the fill; the others join once
// the upstream is sending; the first then cancels its own context once
// cancelDue reports true. call is one request; it returns an error unless it
// got the whole file.
func fanOutOp(stats *fanOutStats, upstream *rateAdapter, cancelDue func(since time.Time) bool, call func(ctx context.Context, name string) error) func(ctx context.Context) error {
	var next atomic.Int64
	return func(ctx context.Context) error {
		name := "pkg-" + strconv.FormatInt(next.Add(1), 10)
		calls := upstream.calls.Load()
		upstream.sent.Store(0)

		firstCtx, cancelFirst := context.WithCancel(ctx)
		defer cancelFirst()
		firstDone := make(chan struct{})
		go func() {
			defer close(firstDone)
			_ = call(firstCtx, name)
		}()
		for upstream.calls.Load() == calls {
			time.Sleep(100 * time.Microsecond)
		}
		started := time.Now()

		var wg sync.WaitGroup
		errs := make(chan error, fanOutCallers-1)
		for range fanOutCallers - 1 {
			wg.Go(func() {
				t := time.Now()
				if err := call(ctx, name); err != nil {
					errs <- err
					return
				}
				stats.followers.Record(time.Since(t))
			})
		}

		for !cancelDue(started) {
			time.Sleep(100 * time.Microsecond)
		}
		cancelled := time.Now()
		cancelFirst()
		select {
		case <-firstDone:
		case <-time.After(fanOutHeldAfter):
			stats.held.Inc()
			<-firstDone
			stats.held.Dec()
		}
		stats.cancelledReturn.Add(int64(time.Since(cancelled)))

		wg.Wait()
		close(errs)
		return <-errs
	}
}

func (s *fanOutStats) report(b *testing.B, upstream *rateAdapter) {
	b.Helper()
	s.held.ReportPeak(b, "handlers-held")
	s.followers.Report(b, "follower")
	b.ReportMetric(float64(s.cancelledReturn.Load())/float64(b.N)/float64(time.Millisecond), "cancelled-return-ms")
	upstream.calls.ReportPerOp(b, "upstream-calls/op")
}

func fanOutGateway(b *testing.B, store countingStore) *Gateway {
	b.Helper()
	group := safego.NewGroup(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	b.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = group.Wait(ctx)
	})
	return New(storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0), WithGoroutines(group))
}

// BenchmarkMiss_FanOutSlowUpstream is fanOutCallers requests for one cold file
// from an upstream sending at fanOutRate, where the request that started the
// fill leaves at 10%. handlers-held is whether that request is held until the
// fill ends; cancelled-return-ms is how long it takes to return; the others
// must still get the file from one upstream call.
func BenchmarkMiss_FanOutSlowUpstream(b *testing.B) {
	store := newCountingStore(2 * time.Millisecond)
	gw := fanOutGateway(b, store)
	upstream := &rateAdapter{fakeAdapter: fakeAdapter{name: "npm"}, size: fanOutSize, rate: fanOutRate}
	var stats fanOutStats
	tenth := upstream.size / 10
	op := fanOutOp(&stats, upstream,
		func(time.Time) bool { return upstream.sent.Load() >= tenth },
		func(ctx context.Context, name string) error {
			art := registry.Artifact{Ecosystem: "npm", Name: name, Version: "1.0.0", Path: name + "-1.0.0.tgz"}
			rc, _, err := gw.FetchWithAdapter(ctx, robustnessPrincipal, art, upstream)
			if err != nil {
				return err
			}
			defer func() { _ = rc.Close() }()
			n, err := io.Copy(io.Discard, rc)
			if err == nil && n != upstream.size {
				err = fmt.Errorf("read %d bytes, want %d", n, upstream.size)
			}
			return err
		})
	store.ops.reset()
	loadtest.Run(b, 1, op)
	stats.report(b, upstream)
	store.ops.report(b)
}

// BenchmarkMetadataLive_FanOutSlowUpstream is BenchmarkMiss_FanOutSlowUpstream
// for a live metadata document of the same size.
func BenchmarkMetadataLive_FanOutSlowUpstream(b *testing.B) {
	gw := fanOutGateway(b, newCountingStore(0))
	upstream := &rateAdapter{fakeAdapter: fakeAdapter{name: "npm"}, size: fanOutSize, rate: fanOutRate}
	var stats fanOutStats
	tenth := time.Duration(upstream.size) * time.Second / time.Duration(upstream.rate) / 10
	op := fanOutOp(&stats, upstream,
		func(started time.Time) bool { return time.Since(started) >= tenth },
		func(ctx context.Context, name string) error {
			res, err := gw.FetchMetadataLiveStale(ctx, metadataBenchPrincipal, registry.Artifact{Ecosystem: "npm", Name: name}, upstream)
			if err != nil {
				return err
			}
			if res.StatusCode != http.StatusOK || int64(len(res.Body)) != upstream.size {
				return fmt.Errorf("status %d with %d bytes", res.StatusCode, len(res.Body))
			}
			return nil
		})
	loadtest.Run(b, 1, op)
	stats.report(b, upstream)
}
