package registries

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

type fakePurgeStore struct {
	registry         Registry
	marked, finished int
}

func (f *fakePurgeStore) MarkPurged(context.Context, string, string) (Registry, error) {
	f.marked++
	r := f.registry
	r.State = StatePurged
	return r, nil
}

func (f *fakePurgeStore) MarkContentDeleted(context.Context, string, string) (Registry, error) {
	f.finished++
	r := f.registry
	r.State = StatePurged
	return r, nil
}

// Hooks run only for registries of their ecosystem, after the content
// delete and before the purge is recorded as finished; a failing hook leaves
// the purge unfinished so it is repeated.
func TestPurger_Hooks(t *testing.T) {
	content := memstore.New()
	ctx := context.Background()
	if _, err := content.Put(ctx, "r1/npm/x", strings.NewReader("d")); err != nil {
		t.Fatal(err)
	}
	var calls []string
	hook := func(eco ecosystem.Ecosystem, err error) PurgeHook {
		return NewPurgeHook(eco, func(_ context.Context, r Registry) error {
			calls = append(calls, string(eco)+":"+r.ID)
			return err
		})
	}
	r := Registry{ID: "r1", TenantID: "t1", Ecosystem: ecosystem.NPM, State: StateRemoved}
	store := &fakePurgeStore{registry: r}
	resolve := func(context.Context, string) (storage.Store, error) { return content, nil }

	purger := Purger{Store: store, Content: resolve, Hooks: []PurgeHook{hook(ecosystem.PyPI, nil), hook(ecosystem.NPM, nil)}}
	if _, deleted, err := purger.Purge(ctx, r); err != nil || deleted != 1 {
		t.Fatalf("Purge = %d, %v", deleted, err)
	}
	if len(calls) != 1 || calls[0] != "npm:r1" {
		t.Fatalf("hook calls = %v, want only the npm hook", calls)
	}
	if store.finished != 1 {
		t.Fatalf("finished = %d, want 1", store.finished)
	}

	errHook := errors.New("rows locked")
	failing := Purger{Store: store, Content: resolve, Hooks: []PurgeHook{hook(ecosystem.NPM, errHook)}}
	if _, _, err := failing.Purge(ctx, r); !errors.Is(err, errHook) {
		t.Fatalf("Purge with a failing hook: err = %v, want %v", err, errHook)
	}
	if store.finished != 1 {
		t.Fatal("a purge whose hook failed was recorded as finished")
	}
}
