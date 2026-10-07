package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/db"
)

const registryTestQueue = "jobqueue_registry_test"

type regArgsA struct{}

func (regArgsA) Kind() string                 { return "jobqueue_test.reg_a" }
func (regArgsA) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: registryTestQueue} }

type regArgsB struct {
	TenantID string `json:"tenant_id"`
}

func (regArgsB) Kind() string                 { return "jobqueue_test.reg_b" }
func (regArgsB) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: registryTestQueue} }
func (a regArgsB) JobTenantID() string        { return a.TenantID }

type signalWorker[T river.JobArgs] struct {
	river.WorkerDefaults[T]
	done chan<- string
}

func (w signalWorker[T]) Work(_ context.Context, job *river.Job[T]) error {
	w.done <- job.Kind
	return nil
}

func TestRegistry_KindsQueuesAndPeriodic(t *testing.T) {
	reg := NewRegistry()
	Register(reg, signalWorker[regArgsB]{})
	Register(reg, signalWorker[regArgsA]{})
	reg.AddQueue("extra", river.QueueConfig{MaxWorkers: 1})
	reg.AddPeriodic(time.Minute, func() river.JobArgs { return regArgsA{} })

	kinds := reg.Kinds()
	if len(kinds) != 2 || kinds[0].Kind != "jobqueue_test.reg_a" || kinds[0].TenantScoped || !kinds[1].TenantScoped {
		t.Errorf("kinds = %+v", kinds)
	}
	if kinds[0].Queue != registryTestQueue {
		t.Errorf("queue = %q", kinds[0].Queue)
	}
	if q := reg.Queues(); len(q) != 2 || q[0] != river.QueueDefault || q[1] != "extra" {
		t.Errorf("queues = %v", q)
	}
	if p, ok := reg.PeriodicByKind("jobqueue_test.reg_a"); !ok || p.Interval != time.Minute {
		t.Errorf("periodic = %+v, %v", p, ok)
	}
	if _, err := reg.Enqueuer().Insert(context.Background(), regArgsA{}, nil); !errors.Is(err, errNotBuilt) {
		t.Errorf("insert before build err = %v", err)
	}
}

func TestPeriodicInsertOpts_UniquePerInterval(t *testing.T) {
	if opts := periodicInsertOpts(time.Hour); opts == nil || opts.UniqueOpts.ByPeriod != time.Hour {
		t.Errorf("opts = %+v, want unique by a one-hour period", opts)
	}
	if opts := periodicInsertOpts(time.Millisecond); opts != nil {
		t.Errorf("sub-second interval opts = %+v, want none (River rejects it)", opts)
	}
}

// A second insert of a periodic job inside the same interval window, as a
// newly elected leader's RunOnStart would make, is skipped.
func TestPeriodicInsertOpts_DeduplicatesWithinWindow(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.ConnectPGX(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	reg := NewRegistry()
	Register(reg, signalWorker[regArgsA]{})
	client, err := reg.Build(ctx, pool, tracenoop.NewTracerProvider(), nil, Options{})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM river_job WHERE queue = $1`, registryTestQueue)
	})

	first, err := client.Insert(ctx, regArgsA{}, periodicInsertOpts(time.Hour))
	if err != nil || first.UniqueSkippedAsDuplicate {
		t.Fatalf("first insert = %+v, %v", first, err)
	}
	second, err := client.Insert(ctx, regArgsA{}, periodicInsertOpts(time.Hour))
	if err != nil {
		t.Fatalf("second insert: %v", err)
	}
	if !second.UniqueSkippedAsDuplicate || second.Job.ID != first.Job.ID {
		t.Errorf("second insert = job %d skipped=%v, want job %d skipped", second.Job.ID, second.UniqueSkippedAsDuplicate, first.Job.ID)
	}
	if second.Job.Queue != registryTestQueue {
		t.Errorf("queue = %q, want the args' own queue kept", second.Job.Queue)
	}
}

type recordingHandler struct{ kinds []string }

func (h *recordingHandler) HandleError(_ context.Context, job *rivertype.JobRow, _ error) *river.ErrorHandlerResult {
	h.kinds = append(h.kinds, job.Kind)
	return nil
}

func (h *recordingHandler) HandlePanic(_ context.Context, job *rivertype.JobRow, _ any, _ string) *river.ErrorHandlerResult {
	h.kinds = append(h.kinds, job.Kind)
	return nil
}

func TestKindErrorHandler_DispatchesByKind(t *testing.T) {
	h := &recordingHandler{}
	dispatch := kindErrorHandler{"mine": h}
	dispatch.HandleError(context.Background(), &rivertype.JobRow{Kind: "mine"}, errors.New("x"))
	dispatch.HandleError(context.Background(), &rivertype.JobRow{Kind: "other"}, errors.New("x"))
	dispatch.HandlePanic(context.Background(), &rivertype.JobRow{Kind: "mine"}, "p", "")
	if len(h.kinds) != 2 {
		t.Errorf("handled = %v, want only kind mine twice", h.kinds)
	}
}

// Workers registered by separate features share one client, so a job of
// either kind is worked instead of failing as an unknown kind.
func TestRegistry_OneClientWorksEveryKind(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.ConnectPGX(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	done := make(chan string, 2)
	reg := NewRegistry()
	Register(reg, signalWorker[regArgsA]{done: done})
	Register(reg, signalWorker[regArgsB]{done: done})
	reg.AddQueue(registryTestQueue, river.QueueConfig{MaxWorkers: 2})
	var beforeStartRan bool
	reg.BeforeStart(func(ctx context.Context) error {
		_, err := reg.Enqueuer().Insert(ctx, regArgsA{}, nil)
		beforeStartRan = err == nil
		return err
	})
	client, err := reg.Build(ctx, pool, tracenoop.NewTracerProvider(), nil, Options{CompletedJobRetention: time.Hour})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !beforeStartRan {
		t.Fatal("BeforeStart hook did not insert")
	}
	res, err := client.Insert(ctx, regArgsB{TenantID: "t-1"}, nil)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal(res.Job.Metadata, &meta); err != nil || meta[TenantMetadataKey] != "t-1" {
		t.Errorf("metadata = %s, want %s=t-1", res.Job.Metadata, TenantMetadataKey)
	}

	if err := client.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Stop(stopCtx)
		_, _ = pool.Exec(context.Background(), `DELETE FROM river_job WHERE queue = $1`, registryTestQueue)
	})

	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case kind := <-done:
			seen[kind] = true
		case <-time.After(10 * time.Second):
			t.Fatalf("worked kinds = %v, want both", seen)
		}
	}
}
