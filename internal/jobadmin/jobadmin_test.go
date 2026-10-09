package jobadmin

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/jobqueue"
)

// A queue only these tests insert into and no client works, so jobs stay
// where the test puts them.
const testQueue = "jobadmin_test"

type tenantArgs struct {
	TenantID string `json:"tenant_id"`
}

func (tenantArgs) Kind() string                 { return "jobadmin_test.tenant" }
func (a tenantArgs) JobTenantID() string        { return a.TenantID }
func (tenantArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: testQueue} }

type systemArgs struct{}

func (systemArgs) Kind() string                 { return "jobadmin_test.system" }
func (systemArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: testQueue} }

type noopWorker[T river.JobArgs] struct{ river.WorkerDefaults[T] }

func (noopWorker[T]) Work(context.Context, *river.Job[T]) error { return nil }

func newTestService(t *testing.T) (*Service, context.Context) {
	t.Helper()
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
	if err := jobqueue.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	reg := jobqueue.NewRegistry()
	jobqueue.Register(reg, noopWorker[tenantArgs]{})
	jobqueue.Register(reg, noopWorker[systemArgs]{})
	reg.AddPeriodic(time.Hour, func() river.JobArgs { return systemArgs{} })
	client, err := reg.Build(ctx, pool, tracenoop.NewTracerProvider(), nil, jobqueue.Options{})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM river_job WHERE queue = $1`, testQueue)
	})
	return New(client, reg, pool, true), ctx
}

func insert(t *testing.T, ctx context.Context, s *Service, args river.JobArgs) int64 {
	t.Helper()
	res, err := s.client.Insert(ctx, args, nil)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	return res.Job.ID
}

func TestService_OrganizationScopeSeesOnlyItsTenants(t *testing.T) {
	s, ctx := newTestService(t)
	mine := insert(t, ctx, s, tenantArgs{TenantID: "tenant-a"})
	theirs := insert(t, ctx, s, tenantArgs{TenantID: "tenant-b"})
	system := insert(t, ctx, s, systemArgs{})

	org := View{Scope: ScopeOrganization, tenantIDs: []string{"tenant-a"}}
	page, err := s.List(ctx, org, ListFilter{Queues: []string{testQueue}})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Jobs) != 1 || page.Jobs[0].ID != mine || page.Jobs[0].TenantID != "tenant-a" {
		t.Fatalf("org list = %+v, want only job %d", page.Jobs, mine)
	}
	for _, id := range []int64{theirs, system} {
		if _, err := s.Get(ctx, org, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%d) err = %v, want ErrNotFound", id, err)
		}
		if _, err := s.Cancel(ctx, org, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Cancel(%d) err = %v, want ErrNotFound", id, err)
		}
	}

	stats, err := s.QueueStats(ctx, org)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	for _, st := range stats {
		if st.Name == testQueue && st.Counts[string(rivertype.JobStateAvailable)] != 1 {
			t.Errorf("org available count = %d, want 1", st.Counts[string(rivertype.JobStateAvailable)])
		}
	}

	if kinds := s.Kinds(org); len(kinds) != 1 || kinds[0].Kind != (tenantArgs{}).Kind() {
		t.Errorf("org kinds = %+v", kinds)
	}
	if _, err := s.RunPeriodic(ctx, org, (systemArgs{}).Kind()); !errors.Is(err, ErrDeploymentOnly) {
		t.Errorf("RunPeriodic err = %v, want ErrDeploymentOnly", err)
	}
	if err := s.PauseQueue(ctx, org, testQueue); !errors.Is(err, ErrDeploymentOnly) {
		t.Errorf("PauseQueue err = %v, want ErrDeploymentOnly", err)
	}
}

func TestService_ViewDeploymentScopeBelongsToOperatorOrganization(t *testing.T) {
	s, ctx := newTestService(t)
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT to_regclass('organizations') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		t.Skip("organizations table not migrated")
	}
	var operator, other string
	if err := s.pool.QueryRow(ctx,
		`INSERT INTO organizations (name, created_at) VALUES ('jobadmin-op', '1990-01-01') RETURNING id::text`).Scan(&operator); err != nil {
		t.Fatalf("insert operator org: %v", err)
	}
	if err := s.pool.QueryRow(ctx,
		`INSERT INTO organizations (name, created_at) VALUES ('jobadmin-other', '1991-01-01') RETURNING id::text`).Scan(&other); err != nil {
		t.Fatalf("insert other org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM organizations WHERE id = ANY($1::uuid[])`, []string{operator, other})
	})

	s.orgScopeOnly = false
	if v, err := s.View(ctx, operator); err != nil || v.Scope != ScopeDeployment {
		t.Errorf("operator org view = %+v, %v; want deployment scope", v, err)
	}
	if v, err := s.View(ctx, other); err != nil || v.Scope != ScopeOrganization {
		t.Errorf("other org view = %+v, %v; want organization scope", v, err)
	}

	s.orgScopeOnly = true
	if v, err := s.View(ctx, operator); err != nil || v.Scope != ScopeOrganization {
		t.Errorf("orgScopeOnly operator view = %+v, %v; want organization scope", v, err)
	}
}

func TestService_CancelRetryAndPaging(t *testing.T) {
	s, ctx := newTestService(t)
	dep := View{Scope: ScopeDeployment}
	var ids []int64
	for range 3 {
		ids = append(ids, insert(t, ctx, s, systemArgs{}))
	}

	if _, err := s.Retry(ctx, dep, ids[0]); !errors.Is(err, ErrConflict) {
		t.Errorf("retry available job err = %v, want ErrConflict", err)
	}
	cancelled, err := s.Cancel(ctx, dep, ids[0])
	if err != nil || cancelled.State != string(rivertype.JobStateCancelled) {
		t.Fatalf("cancel = %+v, %v", cancelled, err)
	}
	if _, err := s.Cancel(ctx, dep, ids[0]); !errors.Is(err, ErrConflict) {
		t.Errorf("second cancel err = %v, want ErrConflict", err)
	}
	retried, err := s.Retry(ctx, dep, ids[0])
	if err != nil || retried.State != string(rivertype.JobStateAvailable) {
		t.Fatalf("retry = %+v, %v", retried, err)
	}

	first, err := s.List(ctx, dep, ListFilter{Queues: []string{testQueue}, Limit: 2})
	if err != nil || len(first.Jobs) != 2 || first.NextCursor == "" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	if first.Jobs[0].ID != ids[2] || first.Jobs[1].ID != ids[1] {
		t.Errorf("first page not newest first: %d, %d", first.Jobs[0].ID, first.Jobs[1].ID)
	}
	second, err := s.List(ctx, dep, ListFilter{Queues: []string{testQueue}, Limit: 2, Cursor: first.NextCursor})
	if err != nil || len(second.Jobs) != 1 || second.Jobs[0].ID != ids[0] || second.NextCursor != "" {
		t.Fatalf("second page = %+v, %v", second, err)
	}
	if _, err := s.List(ctx, dep, ListFilter{Cursor: "!!"}); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("bad cursor err = %v", err)
	}

	job, err := s.RunPeriodic(ctx, dep, (systemArgs{}).Kind())
	if err != nil || job.Queue != testQueue {
		t.Fatalf("run periodic = %+v, %v", job, err)
	}
	periodic, err := s.Periodic(ctx, dep)
	if err != nil || len(periodic) != 1 || periodic[0].LastJob == nil || periodic[0].LastJob.ID != job.ID {
		t.Fatalf("periodic = %+v, %v", periodic, err)
	}
}
