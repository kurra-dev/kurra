package osvingest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/osv"
)

// The first start warns once that the heavy first import is under way; a
// restart once every ecosystem is imported says nothing.
func TestReconcile_WarnsWhenTheFirstImportStarts(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	logs := captureLogs(t)
	if err := Reconcile(ctx, store, &recordingEnqueuer{}, &recordingAudit{}, true, nil); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if strings.Count(logs.String(), "first OSV advisory import started") != 1 {
		t.Fatalf("first start logged:\n%s", logs)
	}

	now := time.Now()
	for _, eco := range osv.SyncEcosystems() {
		if err := store.RecordSync(ctx, eco, osv.SyncProgress{LastFullSyncAt: &now}); err != nil {
			t.Fatal(err)
		}
	}
	logs.Reset()
	if err := Reconcile(ctx, store, &recordingEnqueuer{}, &recordingAudit{}, true, nil); err != nil {
		t.Fatalf("Reconcile again: %v", err)
	}
	if strings.Contains(logs.String(), "first OSV advisory import") {
		t.Errorf("a start with every ecosystem imported warned:\n%s", logs)
	}
}

func TestPendingBootstraps(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	for _, eco := range []string{"npm", "PyPI", "Go"} {
		if _, err := store.EnableEcosystem(ctx, eco, ""); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	if err := store.RecordSync(ctx, "npm", osv.SyncProgress{LastFullSyncAt: &now}); err != nil {
		t.Fatal(err)
	}
	if n, err := pendingBootstraps(ctx, store); err != nil || n != 2 {
		t.Fatalf("pending = %d, %v; want 2", n, err)
	}
}

func TestQueues_Workers(t *testing.T) {
	if got := Queues(1)[QueueOSVIngest].MaxWorkers; got != 1 {
		t.Errorf("Queues(1) = %d workers", got)
	}
	if got := Queues(0)[QueueOSVIngest].MaxWorkers; got != DefaultWorkers {
		t.Errorf("Queues(0) = %d workers, want the default %d", got, DefaultWorkers)
	}
}
