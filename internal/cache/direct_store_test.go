package cache

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// finalizingStore reads the whole object, then takes a moment to finish the
// write, as an object store does when it completes an upload. Cancelling the
// context during that moment aborts the write.
type finalizingStore struct {
	storage.Store
	finalize time.Duration
}

func (s finalizingStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	select {
	case <-time.After(s.finalize):
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	return s.Store.Put(context.WithoutCancel(ctx), key, bytes.NewReader(data))
}

// In direct mode the artifact is stored by a background write while it
// streams to the client. The request ends as soon as the client has the last
// byte, which must not cancel that write: otherwise a download that went
// perfectly leaves nothing cached and the next client goes upstream again.
func TestFetchDirect_StoreSurvivesTheRequestEnding(t *testing.T) {
	mem := memstore.New()
	adapter := &fakeAdapter{name: "npm", body: "tarball bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := New(reg, storagetest.Shared{Store: finalizingStore{Store: mem, finalize: 100 * time.Millisecond}}, WithUpstreamRateLimit(0, 0))
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	ctx, endRequest := context.WithCancel(context.Background())
	rc, hit, err := gw.fetchMode(ctx, principal, art, adapter, FetchModeDirect)
	if err != nil || hit {
		t.Fatalf("fetch: hit = %v, err = %v", hit, err)
	}
	if body, err := io.ReadAll(rc); err != nil || string(body) != "tarball bytes" {
		t.Fatalf("read = %q, %v", body, err)
	}
	_ = rc.Close()
	endRequest() // the handler returned: the request context is cancelled

	waitStoreHas(t, mem, storageKey(principal, art))
	again, hit, err := gw.fetchMode(context.Background(), principal, art, adapter, FetchModeDirect)
	if err != nil || !hit {
		t.Fatalf("the next fetch: hit = %v, err = %v; want a cache hit", hit, err)
	}
	_ = again.Close()
}

func waitStoreHas(t *testing.T, store storage.Store, key string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		if ok, _ := store.Exists(context.Background(), key); ok {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("%s never reached storage", key)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// A client that goes away partway through must still not leave a partial
// object behind.
func TestFetchDirect_AbandonedStreamStoresNothing(t *testing.T) {
	mem := memstore.New()
	adapter := &fakeAdapter{name: "npm", body: "tarball bytes that never finish downloading"}
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := New(reg, storagetest.Shared{Store: finalizingStore{Store: mem, finalize: 20 * time.Millisecond}}, WithUpstreamRateLimit(0, 0))
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "2.0.0", Path: "left-pad-2.0.0.tgz"}

	rc, _, err := gw.fetchMode(context.Background(), principal, art, adapter, FetchModeDirect)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rc.Read(make([]byte, 4)); err != nil {
		t.Fatal(err)
	}
	_ = rc.Close() // the client hung up before the end

	time.Sleep(200 * time.Millisecond)
	if mem.Len() != 0 {
		t.Fatalf("an abandoned download left %d object(s) in the cache", mem.Len())
	}
}
