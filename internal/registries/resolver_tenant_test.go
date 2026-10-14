package registries

import (
	"context"
	"errors"
	"testing"
)

func TestResolver_RemovedTenantIsRemoved(t *testing.T) {
	ctx := context.Background()
	store := &memStore{}
	store.set(Registry{ID: "p", TenantID: "t1", Ecosystem: NPM, Slug: "web", Addressing: AddressingPath, State: StateActive, TenantRemoved: true})
	store.set(Registry{ID: "h", TenantID: "t1", Ecosystem: Docker, Slug: "img", Addressing: AddressingHostname, Hostname: "img.example.com", State: StateActive, TenantRemoved: true})
	r := NewResolver(store)

	if _, err := r.ResolvePath(ctx, "t1", NPM, "web"); !errors.Is(err, ErrRemoved) {
		t.Fatalf("ResolvePath: got %v, want ErrRemoved", err)
	}
	if _, err := r.ResolveHost(ctx, "img.example.com"); !errors.Is(err, ErrRemoved) {
		t.Fatalf("ResolveHost: got %v, want ErrRemoved", err)
	}
}

func TestResolver_InvalidateTenant(t *testing.T) {
	ctx := context.Background()
	store := &memStore{}
	store.set(Registry{ID: "a", TenantID: "t1", Ecosystem: NPM, Slug: "web", Addressing: AddressingPath, State: StateActive})
	store.set(Registry{ID: "b", TenantID: "t2", Ecosystem: NPM, Slug: "web", Addressing: AddressingPath, State: StateActive})
	r := NewResolver(store)
	for _, tenant := range []string{"t1", "t2"} {
		if _, err := r.ResolvePath(ctx, tenant, NPM, "web"); err != nil {
			t.Fatal(err)
		}
	}
	warm := store.calls

	// The tenant is removed while its registry is cached: the cache still
	// answers until it is invalidated.
	store.set(Registry{ID: "a", TenantID: "t1", Ecosystem: NPM, Slug: "web", Addressing: AddressingPath, State: StateActive, TenantRemoved: true})
	if _, err := r.ResolvePath(ctx, "t1", NPM, "web"); err != nil || store.calls != warm {
		t.Fatalf("expected the cached resolution, got %v after %d lookups", err, store.calls-warm)
	}

	r.InvalidateTenant("t1")
	if _, err := r.ResolvePath(ctx, "t1", NPM, "web"); !errors.Is(err, ErrRemoved) {
		t.Fatalf("after invalidation: got %v, want ErrRemoved", err)
	}
	if _, err := r.ResolvePath(ctx, "t2", NPM, "web"); err != nil {
		t.Fatalf("another tenant: %v", err)
	}
	if got := store.calls - warm; got != 1 {
		t.Fatalf("lookups after invalidation = %d, want 1 (only t1 reloaded)", got)
	}
}
