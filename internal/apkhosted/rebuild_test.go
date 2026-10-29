package apkhosted_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/apkpackage"
)

// gatedStore holds every index rebuild at its first step until release is
// closed, and fails the first one when fail is set.
type gatedStore struct {
	apkpackage.Store
	checks   atomic.Int64 // LatestSnapshot calls, the last store call before a rebuild is shared
	rebuilds atomic.Int64
	entered  chan struct{}
	release  chan struct{}
	fail     atomic.Bool
}

var errRebuild = errors.New("index storage unavailable")

func newGatedStore(s apkpackage.Store) *gatedStore {
	return &gatedStore{Store: s, entered: make(chan struct{}, 64), release: make(chan struct{})}
}

func (g *gatedStore) LatestSnapshot(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef) (apkpackage.Snapshot, error) {
	g.checks.Add(1)
	return g.Store.LatestSnapshot(ctx, tenantID, registryID, repo)
}

func (g *gatedStore) ListListed(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef) ([]apkpackage.Package, error) {
	g.rebuilds.Add(1)
	g.entered <- struct{}{}
	<-g.release
	if g.fail.CompareAndSwap(true, false) {
		return nil, errRebuild
	}
	return g.Store.ListListed(ctx, tenantID, registryID, repo)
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

const (
	concurrentReaders = 16
	indexPath         = branch + "/main/x86_64/APKINDEX.tar.gz"
)

// staleBurst publishes a package, holds the publisher's rebuild, sends
// concurrentReaders index requests that all find the repository behind,
// waits for them to reach the shared rebuild and releases it.
func staleBurst(t *testing.T, e *env, g *gatedStore) ([]*httptest.ResponseRecorder, int) {
	t.Helper()
	p := pkg{name: "fresh", version: "1.0-r0", arch: "x86_64"}
	published := make(chan int, 1)
	go func() {
		published <- e.upload(t, e.hosted, uploadForm{data: p.bytes(), filename: p.filename(), branch: branch}).Code
	}()
	<-g.entered
	before := g.checks.Load()
	responses := make(chan *httptest.ResponseRecorder, concurrentReaders)
	for range concurrentReaders {
		go func() { responses <- e.get(e.hosted, indexPath, tokenMember) }()
	}
	waitFor(t, "every reader to find the repository behind", func() bool { return g.checks.Load() >= before+concurrentReaders })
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
	e.publish(t, e.hosted, pkg{name: "base", version: "1.0-r0", arch: "x86_64"})
	old := e.readIndex(t, e.hosted, "x86_64")
	g := newGatedStore(e.store)
	e.handler.Store = g

	responses, published := staleBurst(t, e, g)
	if published != http.StatusCreated {
		t.Fatalf("publish: status %d", published)
	}
	fresh := responses[0].Body.String()
	for i, rec := range responses {
		if rec.Code != http.StatusOK || rec.Body.String() == string(old) || rec.Body.String() != fresh {
			t.Fatalf("reader %d: status %d; want the one new index", i, rec.Code)
		}
	}
	if n := g.rebuilds.Load(); n != 1 {
		t.Fatalf("%d rebuilds for one publish and %d concurrent readers, want 1", n, concurrentReaders)
	}
	if names := e.indexNames(t, e.hosted, "x86_64"); len(names) != 2 || g.rebuilds.Load() != 1 {
		t.Fatalf("later reader: index lists %v after %d rebuilds; want base and fresh and no rebuild", names, g.rebuilds.Load())
	}
}

func TestAFailedSharedRebuildFailsEveryWaiterAndTheNextRequestRetries(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, pkg{name: "base", version: "1.0-r0", arch: "x86_64"})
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
	if names := e.indexNames(t, e.hosted, "x86_64"); len(names) != 2 {
		t.Fatalf("the request after the failure lists %v, want base and fresh", names)
	}
	if n := g.rebuilds.Load(); n != 2 {
		t.Fatalf("%d rebuilds, want a retry after the failure", n)
	}
}
