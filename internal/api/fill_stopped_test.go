package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/health"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// requireFillStopped checks a stopped fill was answered 503 with Retry-After
// and recorded no health failure.
func requireFillStopped(t *testing.T, rec *httptest.ResponseRecorder, tracker *health.MemTracker) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("status %d, Retry-After %q; want 503 and 1", rec.Code, rec.Header().Get("Retry-After"))
	}
	summary, _ := tracker.Status(context.Background(), healthKey("t1", "up1"))
	if summary.Failures != 0 {
		t.Fatalf("Failures = %d, want 0: a fill stopped by shutdown is not an upstream failure", summary.Failures)
	}
}

func TestHandleFetchError_AStoppedFillIsA503AndNoUpstreamFailure(t *testing.T) {
	tracker := health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)
	c, rec := newHealthTestContext(t)
	handleFetchError(c, Deps{Gateway: &cache.Gateway{Health: tracker}}, ociArtifact(), fmt.Errorf("deliver: %w", cache.ErrFillStopped))
	requireFillStopped(t, rec, tracker)
}

func TestOCIFetchError_AStoppedFillIsA503AndNoUpstreamFailure(t *testing.T) {
	tracker := health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)
	c, rec := newHealthTestContext(t)
	ociFetchError(c, Deps{Gateway: &cache.Gateway{Health: tracker}}, ociArtifact(), cache.ErrFillStopped)
	requireFillStopped(t, rec, tracker)
	var body struct {
		Errors []struct{ Code string } `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Errors) == 0 || body.Errors[0].Code != "UNAVAILABLE" {
		t.Fatalf("error body %q: %v", rec.Body.String(), err)
	}
}

// stoppableAdapter's fetch waits until its context ends.
type stoppableAdapter struct{ calls atomic.Int64 }

func (a *stoppableAdapter) Name() string { return "docker" }

func (a *stoppableAdapter) Fetch(ctx context.Context, _ registry.Artifact) (io.ReadCloser, error) {
	a.calls.Add(1)
	<-ctx.Done()
	return nil, ctx.Err()
}

// A request waiting on a fill the gateway stops is told to retry, and the
// upstream is not blamed.
func TestServeArtifact_AFillStoppedByShutdownIsA503(t *testing.T) {
	stop, stopFills := context.WithCancel(context.Background())
	gw := cache.New(storagetest.Shared{Store: memstore.New()}, cache.WithFillStopContext(stop))
	tracker := health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)
	gw.Health = tracker
	adapter := &stoppableAdapter{}

	c, rec := newHealthTestContext(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveArtifact(c, Deps{Gateway: gw, Usage: &usagetest.Store{}}, ociArtifact(), adapter)
	}()
	for adapter.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	stopFills()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the request waiting on the stopped fill did not return")
	}
	requireFillStopped(t, rec, tracker)
}
