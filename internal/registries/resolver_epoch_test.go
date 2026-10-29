package registries

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// loadHookStore runs during after each lookup, before the row is returned.
type loadHookStore struct {
	*memStore
	during func()
}

func (s *loadHookStore) FindBySlug(ctx context.Context, tenantID string, eco ecosystem.Ecosystem, slug string) (Registry, error) {
	r, err := s.memStore.FindBySlug(ctx, tenantID, eco, slug)
	if s.during != nil {
		s.during()
	}
	return r, err
}

// A row read while the registry was invalidated may be from before the change,
// so it is not cached; and every invalidation moves the epoch on.
func TestResolver_RowLoadedDuringAnInvalidationIsNotCached(t *testing.T) {
	st := &loadHookStore{memStore: &memStore{}}
	reg := pathReg("a", "t1", ecosystem.Maven, "central")
	st.set(reg)
	r := NewResolver(st)

	before := r.Epoch()
	st.during = func() { r.Invalidate(reg) }
	if _, err := r.ResolvePath(t.Context(), "t1", ecosystem.Maven, "central"); err != nil {
		t.Fatal(err)
	}
	if r.Epoch() <= before {
		t.Fatalf("epoch %d after an invalidation, was %d", r.Epoch(), before)
	}
	st.during = nil
	for range 2 {
		if _, err := r.ResolvePath(t.Context(), "t1", ecosystem.Maven, "central"); err != nil {
			t.Fatal(err)
		}
	}
	if n := st.lookups(); n != 2 {
		t.Fatalf("%d lookups, want 2: the row read during the invalidation was cached", n)
	}

	for _, invalidate := range []func(){r.InvalidateAll, func() { r.InvalidateTenant("t1") }} {
		e := r.Epoch()
		invalidate()
		if r.Epoch() != e+1 {
			t.Fatalf("epoch did not move on")
		}
	}
	var none *Resolver
	if none.Epoch() != 0 {
		t.Fatal("a nil Resolver has an epoch")
	}
}

// The epoch a request read before resolving travels with its registry.
func TestResolvedContext(t *testing.T) {
	reg := pathReg("a", "t1", ecosystem.Maven, "central")
	ctx := NewResolvedContext(context.Background(), reg, 7)
	if got, ok := FromContext(ctx); !ok || got.ID != "a" {
		t.Fatalf("FromContext = %+v, %v", got, ok)
	}
	if epoch, ok := EpochFromContext(ctx); !ok || epoch != 7 {
		t.Fatalf("EpochFromContext = %d, %v", epoch, ok)
	}
	if _, ok := EpochFromContext(NewContext(context.Background(), reg)); ok {
		t.Fatal("a registry attached without an epoch reports one")
	}
	if _, ok := FromContext(context.Background()); ok {
		t.Fatal("an empty context carries a registry")
	}
}
