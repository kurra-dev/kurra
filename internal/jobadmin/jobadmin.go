// Package jobadmin inspects and controls kurra's background jobs for the
// organization admin API.
//
// Most jobs are deployment-wide system jobs with no tenant. The operator's
// organization (the first one created) sees every job; any other
// organization, and every organization on the SaaS edition, sees only the
// jobs stamped with one of its own tenants (jobqueue.TenantMetadataKey).
package jobadmin

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/kurra-dev/kurra/internal/jobqueue"
)

// Scope is how much of the job system an organization can see.
type Scope string

const (
	// ScopeDeployment shows every job and allows queue-wide actions.
	ScopeDeployment Scope = "deployment"
	// ScopeOrganization shows only jobs belonging to the org's tenants.
	ScopeOrganization Scope = "organization"
)

// States lists every River job state, in lifecycle order.
var States = []string{
	string(rivertype.JobStatePending),
	string(rivertype.JobStateScheduled),
	string(rivertype.JobStateAvailable),
	string(rivertype.JobStateRunning),
	string(rivertype.JobStateRetryable),
	string(rivertype.JobStateCompleted),
	string(rivertype.JobStateCancelled),
	string(rivertype.JobStateDiscarded),
}

var (
	ErrNotFound       = errors.New("jobadmin: not found")
	ErrDeploymentOnly = errors.New("jobadmin: action affects every organization sharing the deployment")
	ErrConflict       = errors.New("jobadmin: job state does not allow this action")
	ErrInvalidCursor  = errors.New("jobadmin: invalid cursor")
)

const (
	DefaultLimit = 50
	MaxLimit     = 200
	// maxErrorText bounds each attempt's error and trace in responses.
	maxErrorText = 8 << 10
)

// View is the resolved visibility for one organization.
type View struct {
	Scope     Scope
	tenantIDs []string
}

type QueueStat struct {
	Name     string
	PausedAt *time.Time
	Counts   map[string]int
}

type Job struct {
	ID          int64
	Kind        string
	Queue       string
	State       string
	Attempt     int
	MaxAttempts int
	Priority    int
	TenantID    string
	Args        json.RawMessage
	Errors      []AttemptError
	AttemptedBy []string
	Tags        []string
	CreatedAt   time.Time
	ScheduledAt time.Time
	AttemptedAt *time.Time
	FinalizedAt *time.Time
}

type AttemptError struct {
	Attempt int
	At      time.Time
	Error   string
	Trace   string
}

type ListFilter struct {
	Queues []string
	States []string
	Kinds  []string
	Cursor string
	Limit  int
}

type Page struct {
	Jobs       []Job
	NextCursor string
}

type PeriodicStatus struct {
	Kind      string
	Queue     string
	Interval  time.Duration
	LastJob   *Job
	NextRunAt *time.Time
}

// Service is safe for concurrent use.
type Service struct {
	client   *river.Client[pgx.Tx]
	registry *jobqueue.Registry
	pool     *pgxpool.Pool
	// orgScopeOnly gives every organization organization scope, the
	// operator's included (SaaS).
	orgScopeOnly bool
}

func New(client *river.Client[pgx.Tx], registry *jobqueue.Registry, pool *pgxpool.Pool, orgScopeOnly bool) *Service {
	return &Service{client: client, registry: registry, pool: pool, orgScopeOnly: orgScopeOnly}
}

// View resolves what orgID may see. Deployment scope belongs to the
// operator's organization, the first one created (bootstrap makes it); any
// other organization, however it came to exist, sees only its own tenants.
func (s *Service) View(ctx context.Context, orgID string) (View, error) {
	if !s.orgScopeOnly {
		operatorOrg, err := s.operatorOrganization(ctx)
		if err != nil {
			return View{}, err
		}
		if orgID == operatorOrg {
			return View{Scope: ScopeDeployment}, nil
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text FROM tenants WHERE organization_id = $1`, orgID)
	if err != nil {
		return View{}, fmt.Errorf("jobadmin: list org tenants: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return View{}, fmt.Errorf("jobadmin: list org tenants: %w", err)
	}
	return View{Scope: ScopeOrganization, tenantIDs: ids}, nil
}

func (s *Service) operatorOrganization(ctx context.Context) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `SELECT id::text FROM organizations ORDER BY created_at, id LIMIT 1`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("jobadmin: operator organization: %w", err)
	}
	return id, nil
}

// Kinds lists the job kinds v can see.
func (s *Service) Kinds(v View) []jobqueue.KindInfo {
	kinds := s.registry.Kinds()
	if v.Scope == ScopeDeployment {
		return kinds
	}
	return slices.DeleteFunc(kinds, func(k jobqueue.KindInfo) bool { return !k.TenantScoped })
}

// Queues lists every configured queue.
func (s *Service) Queues() []string { return s.registry.Queues() }

// QueueStats counts jobs per state for each queue.
func (s *Service) QueueStats(ctx context.Context, v View) ([]QueueStat, error) {
	stats := map[string]*QueueStat{}
	get := func(name string) *QueueStat {
		st, ok := stats[name]
		if !ok {
			st = &QueueStat{Name: name, Counts: map[string]int{}}
			for _, state := range States {
				st.Counts[state] = 0
			}
			stats[name] = st
		}
		return st
	}
	for _, name := range s.registry.Queues() {
		get(name)
	}

	query := `SELECT queue, state::text, count(*) FROM river_job GROUP BY 1, 2`
	args := []any{}
	if v.Scope == ScopeOrganization {
		query = `SELECT queue, state::text, count(*) FROM river_job WHERE metadata->>'` + jobqueue.TenantMetadataKey + `' = ANY($1) GROUP BY 1, 2`
		args = append(args, v.tenantIDs)
	}
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("jobadmin: count jobs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var queue, state string
		var n int
		if err := rows.Scan(&queue, &state, &n); err != nil {
			return nil, fmt.Errorf("jobadmin: count jobs: %w", err)
		}
		get(queue).Counts[state] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("jobadmin: count jobs: %w", err)
	}

	queues, err := s.client.QueueList(ctx, river.NewQueueListParams().First(1000))
	if err != nil {
		return nil, fmt.Errorf("jobadmin: list queues: %w", err)
	}
	for _, q := range queues.Queues {
		if _, ok := stats[q.Name]; ok {
			stats[q.Name].PausedAt = q.PausedAt
		}
	}

	out := make([]QueueStat, 0, len(stats))
	for _, st := range stats {
		out = append(out, *st)
	}
	slices.SortFunc(out, func(a, b QueueStat) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

// List returns jobs newest first.
func (s *Service) List(ctx context.Context, v View, f ListFilter) (Page, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)

	params := s.scoped(v, river.NewJobListParams()).
		OrderBy(river.JobListOrderByID, river.SortOrderDesc).
		First(limit + 1)
	if len(f.Queues) > 0 {
		params = params.Queues(f.Queues...)
	}
	if len(f.Kinds) > 0 {
		params = params.Kinds(f.Kinds...)
	}
	if len(f.States) > 0 {
		states := make([]rivertype.JobState, len(f.States))
		for i, st := range f.States {
			states[i] = rivertype.JobState(st)
		}
		params = params.States(states...)
	}
	if f.Cursor != "" {
		before, err := decodeCursor(f.Cursor)
		if err != nil {
			return Page{}, err
		}
		params = params.Where("id < @before_id", river.NamedArgs{"before_id": before})
	}

	res, err := s.client.JobList(ctx, params)
	if err != nil {
		return Page{}, fmt.Errorf("jobadmin: list jobs: %w", err)
	}
	var page Page
	rows := res.Jobs
	if len(rows) > limit {
		rows = rows[:limit]
		page.NextCursor = encodeCursor(rows[len(rows)-1].ID)
	}
	page.Jobs = make([]Job, len(rows))
	for i, row := range rows {
		page.Jobs[i] = toJob(row, false)
	}
	return page, nil
}

// Get returns one job with its args and attempt errors.
func (s *Service) Get(ctx context.Context, v View, id int64) (Job, error) {
	row, err := s.visible(ctx, v, id)
	if err != nil {
		return Job{}, err
	}
	return toJob(row, true), nil
}

// Retry makes a finished or waiting job available to run now.
func (s *Service) Retry(ctx context.Context, v View, id int64) (Job, error) {
	row, err := s.visible(ctx, v, id)
	if err != nil {
		return Job{}, err
	}
	if row.State == rivertype.JobStateRunning || row.State == rivertype.JobStateAvailable {
		return Job{}, ErrConflict
	}
	row, err = s.client.JobRetry(ctx, id)
	if err != nil {
		return Job{}, mapRiverErr(err)
	}
	return toJob(row, true), nil
}

// Cancel cancels a job that has not finished.
func (s *Service) Cancel(ctx context.Context, v View, id int64) (Job, error) {
	row, err := s.visible(ctx, v, id)
	if err != nil {
		return Job{}, err
	}
	if row.FinalizedAt != nil {
		return Job{}, ErrConflict
	}
	row, err = s.client.JobCancel(ctx, id)
	if err != nil {
		return Job{}, mapRiverErr(err)
	}
	return toJob(row, true), nil
}

// Periodic reports each periodic job's latest run. Deployment scope only.
func (s *Service) Periodic(ctx context.Context, v View) ([]PeriodicStatus, error) {
	if v.Scope != ScopeDeployment {
		return []PeriodicStatus{}, nil
	}
	periodic := s.registry.Periodic()
	out := make([]PeriodicStatus, 0, len(periodic))
	for _, p := range periodic {
		st := PeriodicStatus{Kind: p.Kind, Queue: p.Queue, Interval: p.Interval}
		res, err := s.client.JobList(ctx, river.NewJobListParams().
			Kinds(p.Kind).
			OrderBy(river.JobListOrderByID, river.SortOrderDesc).
			First(1))
		if err != nil {
			return nil, fmt.Errorf("jobadmin: last %s run: %w", p.Kind, err)
		}
		if len(res.Jobs) > 0 {
			last := toJob(res.Jobs[0], false)
			next := last.CreatedAt.Add(p.Interval)
			st.LastJob = &last
			st.NextRunAt = &next
		}
		out = append(out, st)
	}
	return out, nil
}

// RunPeriodic inserts a periodic job immediately. Deployment scope only.
func (s *Service) RunPeriodic(ctx context.Context, v View, kind string) (Job, error) {
	if v.Scope != ScopeDeployment {
		return Job{}, ErrDeploymentOnly
	}
	p, ok := s.registry.PeriodicByKind(kind)
	if !ok {
		return Job{}, ErrNotFound
	}
	res, err := s.client.Insert(ctx, p.Args(), nil)
	if err != nil {
		return Job{}, fmt.Errorf("jobadmin: run %s: %w", kind, err)
	}
	return toJob(res.Job, true), nil
}

// PauseQueue stops every client fetching from queue. Deployment scope only.
func (s *Service) PauseQueue(ctx context.Context, v View, queue string) error {
	if err := s.queueAction(v, queue); err != nil {
		return err
	}
	return mapRiverErr(s.client.QueuePause(ctx, queue, nil))
}

// ResumeQueue undoes PauseQueue. Deployment scope only.
func (s *Service) ResumeQueue(ctx context.Context, v View, queue string) error {
	if err := s.queueAction(v, queue); err != nil {
		return err
	}
	return mapRiverErr(s.client.QueueResume(ctx, queue, nil))
}

func (s *Service) queueAction(v View, queue string) error {
	if v.Scope != ScopeDeployment {
		return ErrDeploymentOnly
	}
	if !slices.Contains(s.registry.Queues(), queue) {
		return ErrNotFound
	}
	return nil
}

func (s *Service) scoped(v View, params *river.JobListParams) *river.JobListParams {
	if v.Scope == ScopeDeployment {
		return params
	}
	return params.Where("metadata->>'"+jobqueue.TenantMetadataKey+"' = ANY(@tenant_ids)", river.NamedArgs{"tenant_ids": v.tenantIDs})
}

func (s *Service) visible(ctx context.Context, v View, id int64) (*rivertype.JobRow, error) {
	row, err := s.client.JobGet(ctx, id)
	if err != nil {
		return nil, mapRiverErr(err)
	}
	if v.Scope == ScopeDeployment {
		return row, nil
	}
	if !slices.Contains(v.tenantIDs, tenantOf(row.Metadata)) {
		return nil, ErrNotFound
	}
	return row, nil
}

func mapRiverErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, river.ErrNotFound), errors.Is(err, rivertype.ErrNotFound):
		return ErrNotFound
	}
	return fmt.Errorf("jobadmin: %w", err)
}

func tenantOf(metadata []byte) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(metadata, &m) != nil {
		return ""
	}
	var id string
	_ = json.Unmarshal(m[jobqueue.TenantMetadataKey], &id)
	return id
}

func toJob(row *rivertype.JobRow, detail bool) Job {
	j := Job{
		ID:          row.ID,
		Kind:        row.Kind,
		Queue:       row.Queue,
		State:       string(row.State),
		Attempt:     row.Attempt,
		MaxAttempts: row.MaxAttempts,
		Priority:    row.Priority,
		TenantID:    tenantOf(row.Metadata),
		Tags:        row.Tags,
		CreatedAt:   row.CreatedAt,
		ScheduledAt: row.ScheduledAt,
		AttemptedAt: row.AttemptedAt,
		FinalizedAt: row.FinalizedAt,
	}
	if !detail {
		return j
	}
	j.Args = json.RawMessage(row.EncodedArgs)
	j.AttemptedBy = row.AttemptedBy
	j.Errors = make([]AttemptError, len(row.Errors))
	for i, e := range row.Errors {
		j.Errors[i] = AttemptError{
			Attempt: e.Attempt,
			At:      e.At,
			Error:   truncate(e.Error),
			Trace:   truncate(e.Trace),
		}
	}
	return j
}

func truncate(s string) string {
	if len(s) <= maxErrorText {
		return s
	}
	return s[:maxErrorText] + "…"
}

func encodeCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10)))
}

func decodeCursor(c string) (int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return 0, ErrInvalidCursor
	}
	id, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || id <= 0 {
		return 0, ErrInvalidCursor
	}
	return id, nil
}
