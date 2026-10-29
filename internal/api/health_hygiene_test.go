package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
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

// heldAdapter answers once release is closed.
type heldAdapter struct {
	release chan struct{}
	calls   atomic.Int64
}

func (a *heldAdapter) Name() string { return "docker" }

func (a *heldAdapter) Fetch(ctx context.Context, _ registry.Artifact) (io.ReadCloser, error) {
	a.calls.Add(1)
	<-a.release
	return io.NopCloser(strings.NewReader("manifest-bytes")), nil
}

// A request that waited on another's fetch and was given up by its own client
// says nothing about the upstream.
func TestServeArtifact_ACancelledFollowerRecordsNoHealthFailure(t *testing.T) {
	adapter := &heldAdapter{release: make(chan struct{})}
	gw := cache.New(storagetest.Shared{Store: memstore.New()})
	tracker := health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)
	gw.Health = tracker
	deps := Deps{Gateway: gw, Usage: &usagetest.Store{}}

	leaderDone := make(chan struct{})
	go func() {
		defer close(leaderDone)
		c, _ := newHealthTestContext(t)
		serveArtifact(c, deps, ociArtifact(), adapter)
	}()
	for adapter.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}

	c, rec := newHealthTestContext(t)
	ctx, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(ctx)
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	serveArtifact(c, deps, ociArtifact(), adapter)
	close(adapter.release)
	<-leaderDone

	if rec.Code != statusClientClosedRequest {
		t.Fatalf("the cancelled follower was answered %d, want %d", rec.Code, statusClientClosedRequest)
	}
	summary, _ := tracker.Status(context.Background(), healthKey("t1", "up1"))
	if summary.Failures != 0 {
		t.Fatalf("Failures = %d, want 0: a client giving up is not an upstream failure", summary.Failures)
	}
}

// A context error is the upstream's while the client's request is still on.
func TestHandleFetchError_AContextErrorWhileTheClientWaitsIsAnUpstreamFailure(t *testing.T) {
	gw := &cache.Gateway{Health: health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)}
	c, rec := newHealthTestContext(t)
	art := ociArtifact()

	handleFetchError(c, Deps{Gateway: gw}, art, fmt.Errorf("dial: %w", context.DeadlineExceeded))

	summary, _ := gw.Health.Status(context.Background(), healthKey("t1", "up1"))
	if summary.Failures != 1 || rec.Code != http.StatusBadGateway {
		t.Fatalf("Failures = %d, status %d; want 1 and 502", summary.Failures, rec.Code)
	}
}

// storageFailed is an error the cache reports for a failed storage call.
type storageFailed struct{}

func (storageFailed) Error() string        { return "storage/s3: put: connection reset" }
func (storageFailed) Is(target error) bool { return target == cache.ErrStorage }

// A storage failure is not the upstream's; an upstream body that stalled
// during a storage write still is.
func TestHandleFetchError_StorageFailuresAreNotUpstreamFailures(t *testing.T) {
	art := ociArtifact()
	for _, tc := range []struct {
		name     string
		err      error
		failures int
	}{
		{"storage", fmt.Errorf("cache: write storage: %w", storageFailed{}), 0},
		{"upstream stalled", fmt.Errorf("cache: fetch upstream: %w", cache.ErrUpstreamStalled), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gw := &cache.Gateway{Health: health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth)}
			c, rec := newHealthTestContext(t)
			handleFetchError(c, Deps{Gateway: gw}, art, tc.err)
			summary, _ := gw.Health.Status(context.Background(), healthKey("t1", "up1"))
			if summary.Failures != tc.failures || rec.Code != http.StatusBadGateway {
				t.Fatalf("Failures = %d, status %d; want %d and 502", summary.Failures, rec.Code, tc.failures)
			}
			if !errors.Is(tc.err, cache.ErrStorage) && tc.failures == 0 {
				t.Fatal("test error must match cache.ErrStorage")
			}
		})
	}
}
