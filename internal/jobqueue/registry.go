package jobqueue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"go.opentelemetry.io/otel/trace"
)

// Registry collects every job kind, queue and periodic job a process runs so
// they all share one River client. River elects one leader per schema to
// enqueue periodic jobs, and a client that fetches a kind it has no worker
// for fails the attempt, so separate per-feature clients on one queue lose
// jobs.
type Registry struct {
	workers       *river.Workers
	kinds         map[string]KindInfo
	queues        map[string]river.QueueConfig
	periodic      []PeriodicJob
	errorHandlers map[string]river.ErrorHandler
	beforeStart   []func(context.Context) error
	enqueuer      lateEnqueuer
}

// KindInfo describes one registered job kind.
type KindInfo struct {
	Kind  string
	Queue string
	// TenantScoped is true when the kind's args implement TenantScoped.
	TenantScoped bool
	// Timeout is the worker's own timeout; zero means River's default of
	// one minute, negative means none.
	Timeout time.Duration
}

// PeriodicJob is one job kind inserted on a fixed interval.
type PeriodicJob struct {
	Kind     string
	Queue    string
	Interval time.Duration
	Args     func() river.JobArgs
}

// Options tune the shared client Build constructs.
type Options struct {
	// CompletedJobRetention is how long completed jobs stay listable. Zero
	// keeps River's default.
	CompletedJobRetention time.Duration
	// RescueStuckJobsAfter is how long a job may run before River treats it
	// as stuck and re-runs it. Zero keeps River's default of one hour. Build
	// refuses a registry with a worker timeout at or above it.
	RescueStuckJobsAfter time.Duration
	// SoftStopTimeout is how long running jobs may keep going once the
	// context given to Start ends or Stop is called, before their contexts
	// are cancelled. Zero keeps River's default, where ending the Start
	// context cancels running jobs at once.
	SoftStopTimeout time.Duration
}

// riverDefaultRescueStuckJobsAfter and riverDefaultJobTimeout are River's own
// defaults, needed to compare a worker's timeout with the rescue window.
const (
	riverDefaultRescueStuckJobsAfter = time.Hour
	riverDefaultJobTimeout           = time.Minute
)

// validateTimeouts rejects a worker whose timeout reaches the rescue window:
// River would re-run the job while the first worker is still going.
func (r *Registry) validateTimeouts(rescueAfter time.Duration) error {
	if rescueAfter <= 0 {
		rescueAfter = riverDefaultRescueStuckJobsAfter
	}
	for _, k := range r.Kinds() {
		timeout := k.Timeout
		if timeout == 0 {
			timeout = riverDefaultJobTimeout
		}
		if timeout > 0 && timeout >= rescueAfter {
			return fmt.Errorf("jobqueue: worker %s has a timeout of %s, not below the %s rescue window", k.Kind, timeout, rescueAfter)
		}
	}
	return nil
}

func NewRegistry() *Registry {
	return &Registry{
		workers:       river.NewWorkers(),
		kinds:         map[string]KindInfo{},
		queues:        map[string]river.QueueConfig{},
		errorHandlers: map[string]river.ErrorHandler{},
	}
}

// Register adds w as the worker for its args kind.
func Register[T river.JobArgs](r *Registry, w river.Worker[T]) {
	river.AddWorker(r.workers, w)
	var args T
	_, scoped := any(args).(TenantScoped)
	r.kinds[args.Kind()] = KindInfo{Kind: args.Kind(), Queue: queueOf(args), TenantScoped: scoped, Timeout: w.Timeout(&river.Job[T]{})}
}

// AddQueue configures an extra named queue next to river.QueueDefault.
func (r *Registry) AddQueue(name string, cfg river.QueueConfig) {
	r.queues[name] = cfg
}

// AddQueues configures several extra queues at once.
func (r *Registry) AddQueues(queues map[string]river.QueueConfig) {
	maps.Copy(r.queues, queues)
}

// AddPeriodic schedules args() every interval. The kind must be registered.
func (r *Registry) AddPeriodic(interval time.Duration, args func() river.JobArgs) {
	sample := args()
	r.periodic = append(r.periodic, PeriodicJob{
		Kind:     sample.Kind(),
		Queue:    queueOf(sample),
		Interval: interval,
		Args:     args,
	})
}

// HandleErrors routes errors and panics from jobs of kind to h.
func (r *Registry) HandleErrors(kind string, h river.ErrorHandler) {
	r.errorHandlers[kind] = h
}

// BeforeStart runs fn after the client is built and before it starts, e.g.
// to enqueue startup work through Enqueuer.
func (r *Registry) BeforeStart(fn func(context.Context) error) {
	r.beforeStart = append(r.beforeStart, fn)
}

// Enqueuer inserts through the shared client once Build has run; inserting
// earlier returns an error.
func (r *Registry) Enqueuer() Enqueuer { return &r.enqueuer }

// Kinds lists the registered job kinds, sorted by kind.
func (r *Registry) Kinds() []KindInfo {
	out := slices.Collect(maps.Values(r.kinds))
	slices.SortFunc(out, func(a, b KindInfo) int { return cmp.Compare(a.Kind, b.Kind) })
	return out
}

// Queues lists every configured queue name, sorted, river.QueueDefault
// included.
func (r *Registry) Queues() []string {
	names := []string{river.QueueDefault}
	for name := range r.queues {
		if name != river.QueueDefault {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// Periodic lists the scheduled periodic jobs, sorted by kind.
func (r *Registry) Periodic() []PeriodicJob {
	out := slices.Clone(r.periodic)
	slices.SortFunc(out, func(a, b PeriodicJob) int { return cmp.Compare(a.Kind, b.Kind) })
	return out
}

// PeriodicByKind finds the periodic job for kind.
func (r *Registry) PeriodicByKind(kind string) (PeriodicJob, bool) {
	for _, p := range r.periodic {
		if p.Kind == kind {
			return p, true
		}
	}
	return PeriodicJob{}, false
}

// Build constructs the shared client, wires the periodic jobs and runs the
// BeforeStart hooks. The caller starts and stops the client.
func (r *Registry) Build(ctx context.Context, pool *pgxpool.Pool, tp trace.TracerProvider, logger *slog.Logger, opts Options) (*river.Client[pgx.Tx], error) {
	if err := r.validateTimeouts(opts.RescueStuckJobsAfter); err != nil {
		return nil, err
	}
	var handler river.ErrorHandler
	if len(r.errorHandlers) > 0 {
		handler = kindErrorHandler(r.errorHandlers)
	}
	client, err := newClient(pool, r.workers, r.queues, tp, logger, handler, opts)
	if err != nil {
		return nil, err
	}
	for _, p := range r.periodic {
		client.PeriodicJobs().Add(river.NewPeriodicJob(
			river.PeriodicInterval(p.Interval),
			func() (river.JobArgs, *river.InsertOpts) { return p.Args(), periodicInsertOpts(p.Interval) },
			&river.PeriodicJobOpts{RunOnStart: p.Interval >= RunOnStartInterval},
		))
	}
	r.enqueuer.set(client)
	for _, fn := range r.beforeStart {
		if err := fn(ctx); err != nil {
			return nil, err
		}
	}
	return client, nil
}

// RunOnStartInterval is the shortest periodic interval that also runs when a
// leader is elected. River's schedule lives only in the leader's memory, so
// without this a job on a long interval never runs on a deployment that
// restarts more often than the interval.
const RunOnStartInterval = time.Hour

// periodicInsertOpts makes a periodic job unique per interval window, so
// leader changes across replicas (each running RunOnStart) insert it at most
// once per window. A manual run inserts without these and is unaffected.
func periodicInsertOpts(interval time.Duration) *river.InsertOpts {
	if interval < time.Second {
		return nil
	}
	return &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByPeriod: interval}}
}

func queueOf(args river.JobArgs) string {
	if withOpts, ok := args.(river.JobArgsWithInsertOpts); ok {
		if q := withOpts.InsertOpts().Queue; q != "" {
			return q
		}
	}
	return river.QueueDefault
}

var errNotBuilt = errors.New("jobqueue: client not built yet")

type lateEnqueuer struct {
	mu     sync.RWMutex
	client Enqueuer
}

func (e *lateEnqueuer) set(c Enqueuer) {
	e.mu.Lock()
	e.client = c
	e.mu.Unlock()
}

func (e *lateEnqueuer) Insert(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	e.mu.RLock()
	c := e.client
	e.mu.RUnlock()
	if c == nil {
		return nil, fmt.Errorf("insert %s: %w", args.Kind(), errNotBuilt)
	}
	return c.Insert(ctx, args, opts)
}

// kindErrorHandler dispatches to the handler registered for a job's kind.
// Kinds with none get River's default behaviour.
type kindErrorHandler map[string]river.ErrorHandler

func (h kindErrorHandler) HandleError(ctx context.Context, job *rivertype.JobRow, err error) *river.ErrorHandlerResult {
	if inner, ok := h[job.Kind]; ok {
		return inner.HandleError(ctx, job, err)
	}
	return nil
}

func (h kindErrorHandler) HandlePanic(ctx context.Context, job *rivertype.JobRow, panicVal any, trace string) *river.ErrorHandlerResult {
	if inner, ok := h[job.Kind]; ok {
		return inner.HandlePanic(ctx, job, panicVal, trace)
	}
	return nil
}
