package osvingest

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/osv"
)

type lockedAudit struct {
	mu     sync.Mutex
	events []audit.Event
}

func (a *lockedAudit) Record(_ context.Context, e audit.Event) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, e)
	return nil
}

type discardEnqueuer struct{}

func (discardEnqueuer) Insert(context.Context, river.JobArgs, *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	return &rivertype.JobInsertResult{}, nil
}

// Replicas reconciling at the same moment audit each enable once, and the
// state one writes is not overwritten by another's stale read.
func TestReconcile_ConcurrentCallersAuditOneEnable(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	rec := &lockedAudit{}
	want := []string{"npm"}

	const callers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := reconcileTo(ctx, store, discardEnqueuer{}, rec, want, reasonUnsupported); err != nil {
				t.Errorf("Reconcile: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if len(rec.events) != 1 || rec.events[0].Action != audit.ActionOSVSyncEnable {
		t.Errorf("audited %d events, want exactly one enable: %+v", len(rec.events), rec.events)
	}
}

// Reconcile does not overwrite progress another writer recorded between its
// reads: enabling touches only the enabled flag.
func TestReconcile_KeepsRecordedProgress(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	synced := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	store.syncStates["npm"] = osv.SyncState{Enabled: false, KurraEcosystem: "npm", LastFullSyncAt: synced, ModifiedCursor: synced, LastCheckedAt: synced}

	if err := reconcileTo(ctx, store, &recordingEnqueuer{}, &recordingAudit{}, []string{"npm"}, reasonUnsupported); err != nil {
		t.Fatal(err)
	}
	got := store.syncStates["npm"]
	if !got.Enabled || !got.LastFullSyncAt.Equal(synced) || !got.ModifiedCursor.Equal(synced) || !got.LastCheckedAt.Equal(synced) {
		t.Errorf("state = %+v, want enabled with progress kept", got)
	}
}

// A restart cannot bypass the backoff: Reconcile asks for a bootstrap only
// once the wait since the last failed attempt has elapsed.
func TestReconcile_RespectsBootstrapBackoff(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.syncStates["npm"] = osv.SyncState{Enabled: true, KurraEcosystem: "npm", BootstrapAttemptedAt: time.Now().Add(-time.Minute), BootstrapFailures: 3}
	store.syncStates["PyPI"] = osv.SyncState{Enabled: true, KurraEcosystem: "pypi", BootstrapAttemptedAt: time.Now().Add(-9 * time.Hour), BootstrapFailures: 3}
	enq := &recordingEnqueuer{}

	if err := reconcileTo(ctx, store, enq, &recordingAudit{}, []string{"npm", "PyPI"}, reasonUnsupported); err != nil {
		t.Fatal(err)
	}
	if want := []string{"PyPI"}; !slices.Equal(enq.bootstraps, want) {
		t.Errorf("bootstraps = %v, want %v (npm is still backing off)", enq.bootstraps, want)
	}
}

// An ecosystem flagged for a new full import is bootstrapped by Reconcile too.
func TestReconcile_BootstrapsFlaggedStale(t *testing.T) {
	store := newFakeStore()
	store.syncStates["npm"] = osv.SyncState{Enabled: true, KurraEcosystem: "npm", LastFullSyncAt: longAgo, BootstrapAttemptedAt: staleMarker}
	enq := &recordingEnqueuer{}
	if err := reconcileTo(context.Background(), store, enq, &recordingAudit{}, []string{"npm"}, reasonUnsupported); err != nil {
		t.Fatal(err)
	}
	if want := []string{"npm"}; !slices.Equal(enq.bootstraps, want) {
		t.Errorf("bootstraps = %v, want %v", enq.bootstraps, want)
	}
}
