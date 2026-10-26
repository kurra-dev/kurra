package registries

import (
	"context"
	"errors"
	"testing"
	"time"
)

// aliasStore finds a registry by its primary hostname or by an alias.
type aliasStore struct {
	*memStore
	aliases map[string]string // alias hostname -> registry id
}

func (a *aliasStore) FindByHostname(ctx context.Context, hostname string) (Registry, error) {
	if id, ok := a.aliases[hostname]; ok {
		a.mu.Lock()
		a.calls++
		defer a.mu.Unlock()
		for _, r := range a.rows {
			if r.ID == id {
				return r, nil
			}
		}
	}
	return a.memStore.FindByHostname(ctx, hostname)
}

func TestResolveHost_RemembersUnknownHosts(t *testing.T) {
	st := &memStore{}
	now := time.Now()
	r := NewResolver(st, withResolverClock(func() time.Time { return now }))

	for range 3 {
		if _, err := r.ResolveHost(t.Context(), "nobody.example.org"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	}
	if got := st.lookups(); got != 1 {
		t.Fatalf("store lookups = %d, want 1", got)
	}

	now = now.Add(DefaultResolverMissTTL + time.Second)
	_, _ = r.ResolveHost(t.Context(), "nobody.example.org")
	if got := st.lookups(); got != 2 {
		t.Errorf("after the miss expired, store lookups = %d, want 2", got)
	}
}

// A name that was unknown a moment ago can be claimed; the claim drops the
// remembered miss on this instance.
func TestInvalidate_ClearsRememberedMiss(t *testing.T) {
	st := &memStore{}
	r := NewResolver(st)
	if _, err := r.ResolveHost(t.Context(), "images.registry.example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}

	reg := hostReg("h1", "t1", "images")
	st.set(reg)
	if _, err := r.ResolveHost(t.Context(), reg.Hostname); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before invalidate: err = %v, want the remembered miss", err)
	}
	r.Invalidate(reg)
	if got, err := r.ResolveHost(t.Context(), reg.Hostname); err != nil || got.ID != "h1" {
		t.Errorf("after invalidate: %+v, %v", got, err)
	}
}

func TestInvalidate_DropsEveryHostOfTheRegistry(t *testing.T) {
	mem := &memStore{}
	reg := hostReg("h1", "t1", "images")
	reg.Hostname = "docker.acme.test"
	mem.set(reg)
	st := &aliasStore{memStore: mem, aliases: map[string]string{"images.registry.example.com": "h1"}}
	r := NewResolver(st)

	hosts := []string{"docker.acme.test", "images.registry.example.com"}
	for _, h := range hosts {
		if got, err := r.ResolveHost(t.Context(), h); err != nil || got.ID != "h1" {
			t.Fatalf("%s: %+v, %v", h, got, err)
		}
	}
	for _, h := range hosts {
		_, _ = r.ResolveHost(t.Context(), h)
	}
	if got := mem.lookups(); got != 2 {
		t.Fatalf("lookups = %d, want 2 (second round cached)", got)
	}

	r.Invalidate(reg)
	for _, h := range hosts {
		_, _ = r.ResolveHost(t.Context(), h)
	}
	if got := mem.lookups(); got != 4 {
		t.Errorf("after invalidate, lookups = %d, want 4: every host was dropped", got)
	}
}
