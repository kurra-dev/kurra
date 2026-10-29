package rpmhosted_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// gatedStore holds every repodata rebuild at its first step until release is
// closed, and fails the first one when fail is set.
type gatedStore struct {
	rpmpackage.Store
	checks   atomic.Int64 // CoveredGeneration calls, the last store call before a rebuild is shared
	rebuilds atomic.Int64
	entered  chan struct{}
	release  chan struct{}
	fail     atomic.Bool
}

var errRebuild = errors.New("metadata storage unavailable")

func newGatedStore(s rpmpackage.Store) *gatedStore {
	return &gatedStore{Store: s, entered: make(chan struct{}, 64), release: make(chan struct{})}
}

func (g *gatedStore) CoveredGeneration(ctx context.Context, tenantID, registryID string) (int64, error) {
	g.checks.Add(1)
	return g.Store.CoveredGeneration(ctx, tenantID, registryID)
}

func (g *gatedStore) ListReady(ctx context.Context, tenantID, registryID string) ([]rpmpackage.Package, error) {
	g.rebuilds.Add(1)
	g.entered <- struct{}{}
	<-g.release
	if g.fail.CompareAndSwap(true, false) {
		return nil, errRebuild
	}
	return g.Store.ListReady(ctx, tenantID, registryID)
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

// staleBurst uploads a package, holds the uploader's rebuild, sends
// concurrentReaders repomd.xml requests that all find the registry behind,
// waits for them to reach the shared rebuild and releases it.
func staleBurst(t *testing.T, e *env, g *gatedStore) ([]*httptest.ResponseRecorder, int) {
	t.Helper()
	pkg := headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm")
	uploaded := make(chan int, 1)
	go func() { uploaded <- e.upload(t, e.hosted, pkg).Code }()
	<-g.entered
	before := g.checks.Load()
	responses := make(chan *httptest.ResponseRecorder, concurrentReaders)
	for range concurrentReaders {
		go func() { responses <- e.getMember("/rpm/corp/repodata/repomd.xml") }()
	}
	waitFor(t, "every reader to find the registry behind", func() bool { return g.checks.Load() >= before+concurrentReaders })
	time.Sleep(100 * time.Millisecond) // from the check to joining the rebuild
	close(g.release)
	out := make([]*httptest.ResponseRecorder, 0, concurrentReaders)
	for range concurrentReaders {
		out = append(out, <-responses)
	}
	return out, <-uploaded
}

func TestConcurrentStaleRepodataRequestsShareOneRebuild(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	old := e.getMember("/rpm/corp/repodata/repomd.xml")
	requireStatus(t, old, http.StatusOK)
	g := newGatedStore(e.store)
	e.handler.Store = g

	responses, uploaded := staleBurst(t, e, g)
	if uploaded != http.StatusCreated {
		t.Fatalf("upload: status %d", uploaded)
	}
	fresh := responses[0].Body.String()
	for i, rec := range responses {
		if rec.Code != http.StatusOK || rec.Body.String() == old.Body.String() || rec.Body.String() != fresh {
			t.Fatalf("reader %d: status %d; want the one new repomd.xml", i, rec.Code)
		}
	}
	if n := g.rebuilds.Load(); n != 1 {
		t.Fatalf("%d rebuilds for one upload and %d concurrent readers, want 1", n, concurrentReaders)
	}
	if rec := e.getMember("/rpm/corp/repodata/repomd.xml"); rec.Code != http.StatusOK || rec.Body.String() != fresh || g.rebuilds.Load() != 1 {
		t.Fatalf("later reader: status %d, rebuilds %d; want the same snapshot and no rebuild", rec.Code, g.rebuilds.Load())
	}
}

func TestAFailedSharedRepodataRebuildFailsEveryWaiterAndTheNextRequestRetries(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	old := e.getMember("/rpm/corp/repodata/repomd.xml")
	requireStatus(t, old, http.StatusOK)
	g := newGatedStore(e.store)
	g.fail.Store(true)
	e.handler.Store = g

	responses, uploaded := staleBurst(t, e, g)
	if uploaded != http.StatusCreated {
		t.Fatalf("upload: status %d (a failed regeneration still lists the package)", uploaded)
	}
	for i, rec := range responses {
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("reader %d: status %d, want 502 from the shared rebuild's failure", i, rec.Code)
		}
	}
	if n := g.rebuilds.Load(); n != 1 {
		t.Fatalf("%d rebuilds, want the one that failed", n)
	}
	rec := e.getMember("/rpm/corp/repodata/repomd.xml")
	if rec.Code != http.StatusOK || rec.Body.String() == old.Body.String() {
		t.Fatalf("the request after the failure: status %d; want a new repomd.xml", rec.Code)
	}
	if n := g.rebuilds.Load(); n != 2 {
		t.Fatalf("%d rebuilds, want a retry after the failure", n)
	}
}
