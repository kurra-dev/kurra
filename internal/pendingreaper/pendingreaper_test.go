package pendingreaper_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/pendingreaper/pendingreapertest"
	"github.com/kurra-dev/kurra/internal/storage"
)

var (
	now   = time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	spec  = pendingreaper.Spec{Ecosystem: "demo", Meter: "kurra/demo/reaper", MetricName: "demo.pending.reaped", MetricDescription: "Demo claims", IDLogKey: "file_id"}
	since = time.Date(2026, 10, 2, 23, 0, 0, 0, time.FixedZone("NZDT", 13*3600))
)

// blobs records the keys deleted per tenant.
type blobs struct {
	storage.Store
	deleted *[]string
}

func (b blobs) Delete(_ context.Context, key string) error {
	*b.deleted = append(*b.deleted, key)
	return nil
}

type outcome int

const (
	reaped outcome = iota
	skipped
	failed
)

// source lists claims whose reap outcome is given; a reaped claim deletes
// its keys through deleteKeys.
type source struct {
	kind    string
	ids     []string
	outcome map[string]outcome
	listErr error
	cutoff  time.Time
	limit   int
	onList  func()
}

func (s *source) src() pendingreaper.Source {
	return pendingreaper.Source{Kind: s.kind, List: func(_ context.Context, cutoff time.Time, limit int) ([]pendingreaper.Claim, error) {
		s.cutoff, s.limit = cutoff, limit
		if s.listErr != nil {
			return nil, s.listErr
		}
		if s.onList != nil {
			s.onList()
		}
		var claims []pendingreaper.Claim
		for _, id := range s.ids {
			claims = append(claims, pendingreaper.Claim{
				ID: id, TenantID: "t1", RegistryID: "r1", Since: since, Metadata: map[string]any{"name": id},
				Reap: func(ctx context.Context, _ time.Time, del func(context.Context, []string) error) (bool, error) {
					switch s.outcome[id] {
					case failed:
						return false, errors.New("db down")
					case skipped:
						return false, nil
					}
					return true, del(ctx, []string{"r1/" + id})
				},
			})
		}
		return claims, nil
	}}
}

func newJob(o *pendingreapertest.Observer, deleted *[]string, srcs ...*source) *pendingreaper.Job {
	var sources []pendingreaper.Source
	for _, s := range srcs {
		sources = append(sources, s.src())
	}
	return (&pendingreaper.Job{
		Spec: spec, Sources: sources, Auditor: o, Now: func() time.Time { return now },
		Content: func(context.Context, string) (storage.Store, error) { return blobs{deleted: deleted}, nil },
	}).WithMetrics(o.Provider)
}

// The job asks for claims older than the grace period, lets the store delete
// the keys of the claims it reaps, audits each, and counts the skipped and
// failed ones without stopping.
func TestJob_Run(t *testing.T) {
	o := pendingreapertest.New(t)
	var deleted []string
	s := &source{ids: []string{"a", "b", "c", "d"}, outcome: map[string]outcome{"c": skipped, "d": failed}}
	job := newJob(o, &deleted, s)
	job.Grace, job.BatchSize = 20*time.Minute, 7

	res, err := job.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := (pendingreaper.Result{Stale: 4, Reaped: 2, Skipped: 1, Failed: 1}); res != want {
		t.Fatalf("result = %+v, want %+v", res, want)
	}
	if want := now.Add(-20 * time.Minute); !s.cutoff.Equal(want) || s.limit != 7 {
		t.Fatalf("listed with cutoff %v limit %d, want %v and 7", s.cutoff, s.limit, want)
	}
	if want := []string{"r1/a", "r1/b"}; !reflect.DeepEqual(deleted, want) {
		t.Fatalf("deleted = %v, want %v", deleted, want)
	}
	wantEvents := []pendingreapertest.Event{
		{Actor: "system:demo-pending-reaper", Action: audit.ActionHostedPendingReaped, TenantID: "t1",
			Metadata: map[string]any{"registry_id": "r1", "ecosystem": "demo", "name": "a", "pending_since": "2026-10-02T10:00:00Z"}},
		{Actor: "system:demo-pending-reaper", Action: audit.ActionHostedPendingReaped, TenantID: "t1",
			Metadata: map[string]any{"registry_id": "r1", "ecosystem": "demo", "name": "b", "pending_since": "2026-10-02T10:00:00Z"}},
	}
	if got := o.Events(); !reflect.DeepEqual(got, wantEvents) {
		t.Fatalf("events = %+v", got)
	}
	wantLogs := []pendingreapertest.Log{
		{Level: "WARN", Msg: "demo pending reaper: reap failed, will retry", Attrs: []string{"file_id=d", "tenant_id=t1", "registry_id=r1", "err=db down"}},
		{Level: "INFO", Msg: "demo pending reaper: run finished", Attrs: []string{"stale=4", "reaped=2", "skipped=1", "failed=1"}},
	}
	if got := o.Logs(); !reflect.DeepEqual(got, wantLogs) {
		t.Fatalf("logs = %+v", got)
	}
	c, ok := o.Counter(t)
	want := pendingreapertest.Counter{Meter: "kurra/demo/reaper", Name: "demo.pending.reaped", Description: "Demo claims",
		ByResult: map[string]int64{"ok": 2, "skipped": 1, "error": 1}}
	if !ok || !reflect.DeepEqual(c, want) {
		t.Fatalf("counter = %+v, want %+v", c, want)
	}
}

func TestJob_DefaultsGraceAndBatchSize(t *testing.T) {
	o := pendingreapertest.New(t)
	var deleted []string
	s := &source{}
	if _, err := newJob(o, &deleted, s).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := now.Add(-pendingreaper.DefaultGrace); !s.cutoff.Equal(want) || pendingreaper.DefaultGrace != 15*time.Minute {
		t.Fatalf("cutoff = %v, want %v", s.cutoff, want)
	}
	if s.limit != 100 || pendingreaper.DefaultBatchSize != 100 {
		t.Fatalf("limit = %d, want 100", s.limit)
	}
	if got := o.Logs(); len(got) != 0 {
		t.Fatalf("a run that found nothing logged %+v", got)
	}
}

// A list error ends a single-source run with a zero Result and that error.
func TestJob_ListError(t *testing.T) {
	o := pendingreapertest.New(t)
	var deleted []string
	boom := errors.New("list down")
	res, err := newJob(o, &deleted, &source{listErr: boom}).Run(context.Background())
	if !errors.Is(err, boom) || res != (pendingreaper.Result{}) {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	want := []pendingreapertest.Log{{Level: "ERROR", Msg: "demo pending reaper: list stale claims failed", Attrs: []string{"err=list down"}}}
	if got := o.Logs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("logs = %+v", got)
	}
}

// With several sources a failed listing is logged with its kind and skipped:
// the others still run, and the error comes back after them. Only the
// list-failed and reap-failed lines carry the kind.
func TestJob_SourcesAreIndependent(t *testing.T) {
	o := pendingreapertest.New(t)
	var deleted []string
	boom := errors.New("provider list down")
	modules := &source{kind: "module", ids: []string{"a", "b"}, outcome: map[string]outcome{"b": failed}}
	providers := &source{kind: "provider", listErr: boom}
	third := &source{kind: "third", ids: []string{"z"}}
	res, err := newJob(o, &deleted, modules, providers, third).Run(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the list error", err)
	}
	if want := (pendingreaper.Result{Stale: 3, Reaped: 2, Failed: 1}); res != want {
		t.Fatalf("result = %+v, want %+v", res, want)
	}
	if !modules.cutoff.Equal(third.cutoff) {
		t.Fatal("sources were listed with different cutoffs")
	}
	want := []pendingreapertest.Log{
		{Level: "WARN", Msg: "demo pending reaper: reap failed, will retry", Attrs: []string{"kind=module", "file_id=b", "tenant_id=t1", "registry_id=r1", "err=db down"}},
		{Level: "ERROR", Msg: "demo pending reaper: list stale claims failed", Attrs: []string{"kind=provider", "err=provider list down"}},
		{Level: "INFO", Msg: "demo pending reaper: run finished", Attrs: []string{"stale=3", "reaped=2", "skipped=0", "failed=1"}},
	}
	if got := o.Logs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("logs = %+v", got)
	}
}

// A cancelled context stops the run before the next claim and reports the
// claims found so far.
func TestJob_CancelledContext(t *testing.T) {
	o := pendingreapertest.New(t)
	var deleted []string
	ctx, cancel := context.WithCancel(context.Background())
	s := &source{ids: []string{"a", "b"}, onList: cancel}
	res, err := newJob(o, &deleted, s).Run(ctx)
	if !errors.Is(err, context.Canceled) || res != (pendingreaper.Result{Stale: 2}) || len(deleted) != 0 {
		t.Fatalf("Run = %+v, %v, deleted %v", res, err, deleted)
	}
}

// A job without an auditor reaps and records nothing; a failing auditor does
// not undo the reap and is logged with the claim id.
func TestJob_Audit(t *testing.T) {
	var deleted []string
	t.Run("nil auditor", func(t *testing.T) {
		o := pendingreapertest.New(t)
		job := newJob(o, &deleted, &source{ids: []string{"a"}})
		job.Auditor = nil
		if res, err := job.Run(context.Background()); err != nil || res.Reaped != 1 || len(o.Events()) != 0 {
			t.Fatalf("Run = %+v, %v, events %v", res, err, o.Events())
		}
	})
	t.Run("audit error", func(t *testing.T) {
		o := pendingreapertest.New(t)
		o.AuditErr = errors.New("audit down")
		res, err := newJob(o, &deleted, &source{ids: []string{"a"}}).Run(context.Background())
		if err != nil || res.Reaped != 1 {
			t.Fatalf("Run = %+v, %v", res, err)
		}
		wantFirst := pendingreapertest.Log{Level: "WARN", Msg: "demo pending reaper: audit record failed", Attrs: []string{"file_id=a", "err=audit down"}}
		if got := o.Logs(); len(got) != 2 || !reflect.DeepEqual(got[0], wantFirst) {
			t.Fatalf("logs = %+v", got)
		}
	})
}

// A job whose metrics were never created counts into a no-op instrument, and
// an empty IDLogKey logs version_id.
func TestJob_ZeroValueSpecDefaults(t *testing.T) {
	o := pendingreapertest.New(t)
	var deleted []string
	job := &pendingreaper.Job{
		Spec:    pendingreaper.Spec{Ecosystem: "demo"},
		Sources: []pendingreaper.Source{(&source{ids: []string{"a"}, outcome: map[string]outcome{"a": failed}}).src()},
		Content: func(context.Context, string) (storage.Store, error) { return blobs{deleted: &deleted}, nil },
	}
	if res, err := job.Run(context.Background()); err != nil || res.Failed != 1 {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if got := o.Logs(); len(got) == 0 || got[0].Attrs[0] != "version_id=a" {
		t.Fatalf("logs = %+v", got)
	}
}

type demoArgs struct{}

func (demoArgs) Kind() string                 { return "demo.pending_reaper" }
func (demoArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 3} }

// jobqueue.Register accepts the generic worker and reads the kind from the
// args type.
func TestWorker_Registers(t *testing.T) {
	reg := jobqueue.NewRegistry()
	job := &pendingreaper.Job{Spec: spec}
	jobqueue.Register(reg, &pendingreaper.Worker[demoArgs]{Job: job})
	reg.AddPeriodic(5*time.Minute, func() river.JobArgs { return demoArgs{} })
	kinds := reg.Kinds()
	if len(kinds) != 1 || kinds[0].Kind != "demo.pending_reaper" || kinds[0].Queue != river.QueueDefault || kinds[0].TenantScoped {
		t.Fatalf("kinds = %+v", kinds)
	}
	if p := reg.Periodic(); len(p) != 1 || p[0].Kind != "demo.pending_reaper" || p[0].Interval != 5*time.Minute {
		t.Fatalf("periodic = %+v", p)
	}
}

// Work runs the job and returns its error.
func TestWorker_Work(t *testing.T) {
	boom := errors.New("list down")
	job := &pendingreaper.Job{Spec: spec, Sources: []pendingreaper.Source{(&source{listErr: boom}).src()}}
	w := &pendingreaper.Worker[demoArgs]{Job: job}
	if err := w.Work(context.Background(), &river.Job[demoArgs]{}); !errors.Is(err, boom) {
		t.Fatalf("Work = %v, want %v", err, boom)
	}
}
