package cache

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// flushAdapter answers metadata with body, counting the requests; while gate
// is set, each request waits for it to close first.
type flushAdapter struct {
	fakeAdapter
	mu    sync.Mutex
	body  string
	gate  chan struct{}
	calls atomic.Int32
}

func (f *flushAdapter) FetchMetadata(ctx context.Context, _ registry.Artifact, _ *registry.Credential, _ string) (registry.MetadataResult, error) {
	f.calls.Add(1)
	f.mu.Lock()
	body, gate := f.body, f.gate
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return registry.MetadataResult{}, ctx.Err()
		}
	}
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte(body)}, nil
}

func flushGateway(t *testing.T) *Gateway {
	t.Helper()
	return New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0), WithMetadataFreshness(time.Hour, time.Hour))
}

func flushArt(registryID string) registry.Artifact {
	return registry.Artifact{Ecosystem: "maven", Path: "org/acme/lib/maven-metadata.xml", RegistryID: registryID}
}

// resolvedAt is a request context whose registry was resolved at epoch.
func resolvedAt(epoch uint64) context.Context {
	return registries.NewResolvedContext(context.Background(), registries.Registry{}, epoch)
}

func fetchMeta(ctx context.Context, gw *Gateway, p auth.Principal, art registry.Artifact, adapter registry.Adapter) (string, error) {
	res, err := gw.FetchMetadataLiveThrottled(ctx, p, art, adapter)
	if err == nil && res.StatusCode != http.StatusOK {
		err = fmt.Errorf("status %d", res.StatusCode)
	}
	return string(res.Body), err
}

func readMeta(t *testing.T, ctx context.Context, gw *Gateway, p auth.Principal, art registry.Artifact, adapter registry.Adapter) string {
	t.Helper()
	body, err := fetchMeta(ctx, gw, p, art, adapter)
	if err != nil {
		t.Fatalf("metadata: %v", err)
	}
	return body
}

// Dropping one registry's documents leaves other registries' and other
// tenants' in place.
func TestInvalidateRegistryMetadata_DropsOnlyThatRegistry(t *testing.T) {
	gw := flushGateway(t)
	ctx := resolvedAt(0)
	t1, t2 := auth.Principal{TenantID: "t1"}, auth.Principal{TenantID: "t2"}
	reads := []struct {
		p   auth.Principal
		art registry.Artifact
		a   *flushAdapter
	}{
		{t1, flushArt("r1"), &flushAdapter{body: "r1"}},
		{t1, flushArt("r2"), &flushAdapter{body: "r2"}},
		{t2, flushArt("r1"), &flushAdapter{body: "t2-r1"}},
	}
	for _, r := range reads {
		readMeta(t, ctx, gw, r.p, r.art, r.a)
		readMeta(t, ctx, gw, r.p, r.art, r.a)
	}
	gw.InvalidateRegistryMetadata("t1", "r1", 1)
	ctx = resolvedAt(1)
	for i, want := range []int32{2, 1, 1} {
		readMeta(t, ctx, gw, reads[i].p, reads[i].art, reads[i].a)
		if got := reads[i].a.calls.Load(); got != want {
			t.Errorf("read %d: %d upstream requests, want %d", i, got, want)
		}
	}
}

// A fetch that was asking the old upstream when the registry was dropped is
// not kept, and a request resolved after the drop does not wait on it.
func TestInvalidateRegistryMetadata_FetchInFlightIsNotKept(t *testing.T) {
	gw := flushGateway(t)
	p := auth.Principal{TenantID: "t1"}
	art := flushArt("r1")
	gate := make(chan struct{})
	before := &flushAdapter{body: "old", gate: gate}
	after := &flushAdapter{body: "new"}

	first := make(chan error, 1)
	go func() {
		_, err := fetchMeta(resolvedAt(0), gw, p, art, before)
		first <- err
	}()
	for before.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	gw.InvalidateRegistryMetadata("t1", "r1", 1)
	if got := readMeta(t, resolvedAt(1), gw, p, art, after); got != "new" {
		t.Fatalf("a read after the drop got %q, want the new upstream's", got)
	}
	close(gate)
	if err := <-first; err != nil {
		t.Fatalf("the fetch in flight: %v", err)
	}
	if got := readMeta(t, resolvedAt(1), gw, p, art, after); got != "new" || after.calls.Load() != 1 {
		t.Fatalf("after the old fetch finished, a read got %q (%d upstream requests): the old answer was kept", got, after.calls.Load())
	}
}

// A request resolved before the drop that only starts fetching after it is
// answered by the upstream it holds, and that answer is neither kept nor
// shared.
func TestInvalidateRegistryMetadata_LateRequestIsNotKept(t *testing.T) {
	gw := flushGateway(t)
	p := auth.Principal{TenantID: "t1"}
	art := flushArt("r1")
	gw.InvalidateRegistryMetadata("t1", "r1", 1)
	old := &flushAdapter{body: "old"}
	if got := readMeta(t, resolvedAt(0), gw, p, art, old); got != "old" {
		t.Fatalf("late request got %q", got)
	}
	current := &flushAdapter{body: "new"}
	if got := readMeta(t, resolvedAt(1), gw, p, art, current); got != "new" || current.calls.Load() != 1 {
		t.Fatalf("a read after the late one got %q (%d upstream requests), want the new upstream asked", got, current.calls.Load())
	}
}

// Reads and drops running together. Run with -race.
func TestInvalidateRegistryMetadata_Concurrent(t *testing.T) {
	gw := flushGateway(t)
	p := auth.Principal{TenantID: "t1"}
	adapter := &flushAdapter{body: "doc"}
	var epoch atomic.Uint64
	var wg sync.WaitGroup
	var failed atomic.Int32
	for i := range 8 {
		wg.Go(func() {
			art := flushArt([]string{"r1", "r2"}[i%2])
			for range 200 {
				if _, err := fetchMeta(resolvedAt(epoch.Load()), gw, p, art, adapter); err != nil {
					failed.Add(1)
				}
			}
		})
	}
	for range 50 {
		gw.InvalidateRegistryMetadata("t1", "r1", epoch.Add(1))
	}
	wg.Wait()
	if n := failed.Load(); n != 0 {
		t.Fatalf("%d reads failed", n)
	}
	gw.InvalidateRegistryMetadata("", "", epoch.Add(1))
	calls := adapter.calls.Load()
	readMeta(t, resolvedAt(epoch.Load()), gw, p, flushArt("r2"), adapter)
	if adapter.calls.Load() != calls+1 {
		t.Fatal("dropping every registry left a document in place")
	}
}
