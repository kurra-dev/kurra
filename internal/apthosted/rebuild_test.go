package apthosted_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/aptpackage"
)

// gatedStore holds every index rebuild at its first step until release is
// closed, and fails the first one when fail is set.
type gatedStore struct {
	aptpackage.Store
	checks   atomic.Int64 // LatestSnapshot calls, the last store call before a rebuild is shared
	rebuilds atomic.Int64
	entered  chan struct{}
	release  chan struct{}
	fail     atomic.Bool
}

var errRebuild = errors.New("index storage unavailable")

func newGatedStore(s aptpackage.Store) *gatedStore {
	return &gatedStore{Store: s, entered: make(chan struct{}, 64), release: make(chan struct{})}
}

func (g *gatedStore) LatestSnapshot(ctx context.Context, tenantID, registryID, suite string) (aptpackage.Snapshot, error) {
	g.checks.Add(1)
	return g.Store.LatestSnapshot(ctx, tenantID, registryID, suite)
}

func (g *gatedStore) ListListed(ctx context.Context, tenantID, registryID, suite string) ([]aptpackage.Listed, error) {
	g.rebuilds.Add(1)
	g.entered <- struct{}{}
	<-g.release
	if g.fail.CompareAndSwap(true, false) {
		return nil, errRebuild
	}
	return g.Store.ListListed(ctx, tenantID, registryID, suite)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const concurrentReaders = 16

// staleBurst publishes a package, holds the publisher's rebuild, sends
// concurrentReaders index requests that all find the suite behind, waits for
// them to reach the shared rebuild and releases it. It returns the readers'
// responses and the publisher's status.
func staleBurst(t *testing.T, e *env, g *gatedStore) ([]*httptest.ResponseRecorder, int) {
	t.Helper()
	published := make(chan int, 1)
	go func() {
		published <- e.upload(t, e.hosted, uploadForm{data: deb{name: "fresh", version: "1.0", arch: "amd64"}.bytes(), suite: "stable"}).Code
	}()
	<-g.entered
	before := g.checks.Load()
	responses := make(chan *httptest.ResponseRecorder, concurrentReaders)
	for range concurrentReaders {
		go func() { responses <- e.getMember("/apt/corp/dists/stable/main/binary-amd64/Packages") }()
	}
	waitFor(t, "every reader to find the suite behind", func() bool { return g.checks.Load() >= before+concurrentReaders })
	time.Sleep(100 * time.Millisecond) // from the check to joining the rebuild
	close(g.release)
	out := make([]*httptest.ResponseRecorder, 0, concurrentReaders)
	for range concurrentReaders {
		out = append(out, <-responses)
	}
	return out, <-published
}

func TestConcurrentStaleIndexRequestsShareOneRebuild(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", deb{name: "base", version: "1.0", arch: "amd64"})
	g := newGatedStore(e.store)
	e.handler.Store = g

	responses, published := staleBurst(t, e, g)
	if published != http.StatusCreated {
		t.Fatalf("publish: status %d", published)
	}
	for i, rec := range responses {
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Package: fresh") {
			t.Fatalf("reader %d: status %d, body %q; want the index with the new package", i, rec.Code, rec.Body.String())
		}
	}
	if n := g.rebuilds.Load(); n != 1 {
		t.Fatalf("%d rebuilds for one publish and %d concurrent readers, want 1", n, concurrentReaders)
	}

	// A request after the rebuild serves its snapshot without another.
	rec := e.getMember("/apt/corp/dists/stable/main/binary-amd64/Packages")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Package: fresh") {
		t.Fatalf("later reader: status %d", rec.Code)
	}
	if n := g.rebuilds.Load(); n != 1 {
		t.Fatalf("a later request rebuilt again: %d rebuilds", n)
	}
}

func TestAFailedSharedRebuildFailsEveryWaiterAndTheNextRequestRetries(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", deb{name: "base", version: "1.0", arch: "amd64"})
	g := newGatedStore(e.store)
	g.fail.Store(true)
	e.handler.Store = g

	responses, published := staleBurst(t, e, g)
	if published != http.StatusCreated {
		t.Fatalf("publish: status %d (a failed regeneration still lists the package)", published)
	}
	for i, rec := range responses {
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("reader %d: status %d, want 502 from the shared rebuild's failure", i, rec.Code)
		}
	}
	if n := g.rebuilds.Load(); n != 1 {
		t.Fatalf("%d rebuilds, want the one that failed", n)
	}

	rec := e.getMember("/apt/corp/dists/stable/main/binary-amd64/Packages")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Package: fresh") {
		t.Fatalf("the request after the failure: status %d, body %q; want a fresh rebuild", rec.Code, rec.Body.String())
	}
	if n := g.rebuilds.Load(); n != 2 {
		t.Fatalf("%d rebuilds, want a retry after the failure", n)
	}
}
