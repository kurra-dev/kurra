package cache

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/storage/localfs"
)

// fakeAdapter counts how many times it's asked to fetch, so tests can
// assert the Gateway actually skips upstream on a cache hit.
type fakeAdapter struct {
	name  string
	body  string
	calls int
}

func (f *fakeAdapter) Name() string { return f.name }

func (f *fakeAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	f.calls++
	return io.NopCloser(bytes.NewBufferString(f.body)), nil
}

func TestGatewayFetch_MissThenHit(t *testing.T) {
	store, err := localfs.New(t.TempDir())
	if err != nil {
		t.Fatalf("localfs.New: %v", err)
	}

	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)

	gw := New(reg, store)
	principal := auth.Principal{TenantID: "t1", ProjectID: "p1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	rc, hit, err := gw.Fetch(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if hit {
		t.Fatal("expected a cache miss on first fetch")
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "tarball-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected 1 adapter call, got %d", adapter.calls)
	}

	rc, hit, err = gw.Fetch(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !hit {
		t.Fatal("expected a cache hit on second fetch")
	}
	body, _ = io.ReadAll(rc)
	rc.Close()
	if string(body) != "tarball-bytes" {
		t.Fatalf("unexpected body on hit: %q", body)
	}
	if adapter.calls != 1 {
		t.Fatalf("expected adapter still called only once, got %d", adapter.calls)
	}
}

func TestGatewayFetch_UnknownEcosystem(t *testing.T) {
	store, err := localfs.New(t.TempDir())
	if err != nil {
		t.Fatalf("localfs.New: %v", err)
	}

	gw := New(registry.NewManager(), store)
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "does-not-exist", Name: "x"}

	if _, _, err := gw.Fetch(context.Background(), principal, art); err == nil {
		t.Fatal("expected an error for an unknown ecosystem")
	}
}

func TestGatewayFetch_TenantsAreIsolated(t *testing.T) {
	store, err := localfs.New(t.TempDir())
	if err != nil {
		t.Fatalf("localfs.New: %v", err)
	}

	adapter := &fakeAdapter{name: "npm", body: "tarball-bytes"}
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := New(reg, store)

	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}

	if _, hit, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t1"}, art); err != nil || hit {
		t.Fatalf("tenant t1 first fetch: hit=%v err=%v", hit, err)
	}
	// A different tenant requesting the same artifact should still be a
	// miss — cached bytes must not leak across tenants.
	if _, hit, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t2"}, art); err != nil || hit {
		t.Fatalf("tenant t2 first fetch: hit=%v err=%v", hit, err)
	}
	if adapter.calls != 2 {
		t.Fatalf("expected 2 adapter calls across tenants, got %d", adapter.calls)
	}
}
