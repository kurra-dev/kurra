package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// removedAgo creates a registry with the given retention and backdates its
// removal.
func (e env) removedAgo(t *testing.T, tenantID string, retentionDays int, ago time.Duration) registries.Registry {
	t.Helper()
	ctx := context.Background()
	r := mirror(tenantID, ecosystem.NPM, uniq("rm"))
	r.RetentionDays = retentionDays
	created, err := e.store.Create(ctx, r)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := e.store.Remove(ctx, tenantID, created.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := e.db.ExecContext(ctx, "UPDATE registries SET deleted_at = ? WHERE id = ?", time.Now().Add(-ago), created.ID); err != nil {
		t.Fatalf("backdate: %v", err)
	}
	got, err := e.store.GetAny(ctx, tenantID, created.ID)
	if err != nil {
		t.Fatalf("GetAny: %v", err)
	}
	return got
}

func dueIDs(t *testing.T, e env, now time.Time) map[string]registries.Registry {
	t.Helper()
	due, err := e.store.ListPurgeDue(context.Background(), now, 10000)
	if err != nil {
		t.Fatalf("ListPurgeDue: %v", err)
	}
	out := map[string]registries.Registry{}
	for _, r := range due {
		out[r.ID] = r
	}
	return out
}

func TestListPurgeDueAndMarkContentDeleted(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a, b := e.tenant(t), e.tenant(t)
	const day = 24 * time.Hour

	pastA := e.removedAgo(t, a, 7, 8*day)
	pastB := e.removedAgo(t, b, 1, 2*day)
	within := e.removedAgo(t, a, 30, 5*day)
	active, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, uniq("act")))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	unfinished := e.removedAgo(t, a, 30, 1*day)
	if _, err := e.store.MarkPurged(ctx, a, unfinished.ID); err != nil {
		t.Fatalf("MarkPurged: %v", err)
	}
	finished := e.removedAgo(t, b, 30, 1*day)
	if _, err := e.store.MarkPurged(ctx, b, finished.ID); err != nil {
		t.Fatalf("MarkPurged: %v", err)
	}
	if _, err := e.store.MarkContentDeleted(ctx, b, finished.ID); err != nil {
		t.Fatalf("MarkContentDeleted: %v", err)
	}

	// Across tenants: removed past retention and purged-unfinished are due.
	due := dueIDs(t, e, time.Now())
	for _, want := range []registries.Registry{pastA, pastB, unfinished} {
		if _, ok := due[want.ID]; !ok {
			t.Errorf("%s (%s) should be due", want.ID, want.State)
		}
	}
	for _, not := range []registries.Registry{within, active, finished} {
		if _, ok := due[not.ID]; ok {
			t.Errorf("%s (%s) should not be due", not.ID, not.State)
		}
	}
	// The database's coarse list agrees with PastRetention for what it returns.
	if r := due[pastA.ID]; !registries.PastRetention(r, time.Now()) {
		t.Errorf("a removed registry returned as due is not past retention: %+v", r)
	}

	// A later clock makes more registries due.
	later := dueIDs(t, e, time.Now().Add(26*day))
	if _, ok := later[within.ID]; !ok {
		t.Error("the registry within retention was not due once the clock passed its end")
	}
	// An earlier one fewer.
	if _, ok := dueIDs(t, e, time.Now().Add(-10*day))[pastA.ID]; ok {
		t.Error("a registry was due before its retention ended")
	}

	// The limit bounds the list.
	if got, err := e.store.ListPurgeDue(ctx, time.Now(), 1); err != nil || len(got) != 1 {
		t.Fatalf("ListPurgeDue(limit 1) = %d, %v", len(got), err)
	}
	if got, err := e.store.ListPurgeDue(ctx, time.Now(), 0); err != nil || len(got) != 0 {
		t.Fatalf("ListPurgeDue(limit 0) = %d, %v", len(got), err)
	}

	// Finishing the content delete takes a registry off the list, and is idempotent.
	done, err := e.store.MarkContentDeleted(ctx, a, unfinished.ID)
	if err != nil || done.ContentDeletedAt == nil {
		t.Fatalf("MarkContentDeleted: %+v, %v", done, err)
	}
	again, err := e.store.MarkContentDeleted(ctx, a, unfinished.ID)
	if err != nil || !again.ContentDeletedAt.Equal(*done.ContentDeletedAt) {
		t.Fatalf("MarkContentDeleted again: %+v, %v", again, err)
	}
	if _, ok := dueIDs(t, e, time.Now())[unfinished.ID]; ok {
		t.Error("a registry with finished content delete is still due")
	}

	// Only a purged registry of the tenant can be marked.
	if _, err := e.store.MarkContentDeleted(ctx, a, within.ID); !errors.Is(err, registries.ErrState) {
		t.Fatalf("MarkContentDeleted removed: got %v, want ErrState", err)
	}
	if _, err := e.store.MarkContentDeleted(ctx, b, unfinished.ID); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("MarkContentDeleted other tenant: got %v, want ErrNotFound", err)
	}
	// The database refuses the field on a registry that is not purged.
	if _, err := e.db.ExecContext(ctx, "UPDATE registries SET content_deleted_at = now() WHERE id = ?", within.ID); err == nil {
		t.Fatal("database accepted content_deleted_at on a removed registry")
	}
}
