package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/jobadmin"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// JobAdmin is the background job service behind the organization job routes,
// satisfied by *jobadmin.Service.
type JobAdmin interface {
	View(ctx context.Context, orgID string) (jobadmin.View, error)
	Kinds(v jobadmin.View) []jobqueue.KindInfo
	Queues() []string
	QueueStats(ctx context.Context, v jobadmin.View) ([]jobadmin.QueueStat, error)
	List(ctx context.Context, v jobadmin.View, f jobadmin.ListFilter) (jobadmin.Page, error)
	Get(ctx context.Context, v jobadmin.View, id int64) (jobadmin.Job, error)
	Retry(ctx context.Context, v jobadmin.View, id int64) (jobadmin.Job, error)
	Cancel(ctx context.Context, v jobadmin.View, id int64) (jobadmin.Job, error)
	Periodic(ctx context.Context, v jobadmin.View) ([]jobadmin.PeriodicStatus, error)
	RunPeriodic(ctx context.Context, v jobadmin.View, kind string) (jobadmin.Job, error)
	PauseQueue(ctx context.Context, v jobadmin.View, queue string) error
	ResumeQueue(ctx context.Context, v jobadmin.View, queue string) error
}

var _ JobAdmin = (*jobadmin.Service)(nil)

type jobScopeMeta struct {
	// Scope is "deployment" (every job, queue-wide actions allowed) or
	// "organization" (only the organization's own tenant jobs).
	Scope string `json:"scope" enums:"deployment,organization"`
}

type jobQueueResponse struct {
	Name     string         `json:"name"`
	PausedAt *time.Time     `json:"paused_at,omitempty"`
	Counts   map[string]int `json:"counts"`
}

type jobQueueListResponse struct {
	Data []jobQueueResponse `json:"data"`
	Meta jobScopeMeta       `json:"meta"`
}

type jobAttemptErrorResponse struct {
	Attempt int       `json:"attempt"`
	At      time.Time `json:"at"`
	Error   string    `json:"error"`
	Trace   string    `json:"trace,omitempty"`
}

type jobResponse struct {
	ID          string                    `json:"id"`
	Kind        string                    `json:"kind"`
	Queue       string                    `json:"queue"`
	State       string                    `json:"state" enums:"pending,scheduled,available,running,retryable,completed,cancelled,discarded"`
	Attempt     int                       `json:"attempt"`
	MaxAttempts int                       `json:"max_attempts"`
	Priority    int                       `json:"priority"`
	TenantID    string                    `json:"tenant_id,omitempty"`
	Tags        []string                  `json:"tags,omitempty"`
	CreatedAt   time.Time                 `json:"created_at"`
	ScheduledAt time.Time                 `json:"scheduled_at"`
	AttemptedAt *time.Time                `json:"attempted_at,omitempty"`
	FinalizedAt *time.Time                `json:"finalized_at,omitempty"`
	Args        json.RawMessage           `json:"args,omitempty" swaggertype:"object"`
	AttemptedBy []string                  `json:"attempted_by,omitempty"`
	Errors      []jobAttemptErrorResponse `json:"errors,omitempty"`
}

type jobListMeta struct {
	Scope      string `json:"scope" enums:"deployment,organization"`
	Limit      int    `json:"limit"`
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor,omitempty"`
}

type jobListResponse struct {
	Data []jobResponse `json:"data"`
	Meta jobListMeta   `json:"meta"`
}

type jobKindResponse struct {
	Kind  string `json:"kind"`
	Queue string `json:"queue"`
}

type jobKindListResponse struct {
	Data []jobKindResponse `json:"data"`
	Meta jobScopeMeta      `json:"meta"`
}

type periodicJobResponse struct {
	Kind            string       `json:"kind"`
	Queue           string       `json:"queue"`
	IntervalSeconds int64        `json:"interval_seconds"`
	LastJob         *jobResponse `json:"last_job,omitempty"`
	NextRunAt       *time.Time   `json:"next_run_at,omitempty"`
}

type periodicJobListResponse struct {
	Data []periodicJobResponse `json:"data"`
	Meta jobScopeMeta          `json:"meta"`
}

func toJobResponse(j jobadmin.Job) jobResponse {
	r := jobResponse{
		ID:          strconv.FormatInt(j.ID, 10),
		Kind:        j.Kind,
		Queue:       j.Queue,
		State:       j.State,
		Attempt:     j.Attempt,
		MaxAttempts: j.MaxAttempts,
		Priority:    j.Priority,
		TenantID:    j.TenantID,
		Tags:        j.Tags,
		CreatedAt:   j.CreatedAt.UTC(),
		ScheduledAt: j.ScheduledAt.UTC(),
		AttemptedAt: utcPtr(j.AttemptedAt),
		FinalizedAt: utcPtr(j.FinalizedAt),
		Args:        j.Args,
		AttemptedBy: j.AttemptedBy,
	}
	for _, e := range j.Errors {
		r.Errors = append(r.Errors, jobAttemptErrorResponse{Attempt: e.Attempt, At: e.At.UTC(), Error: e.Error, Trace: e.Trace})
	}
	return r
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// jobView checks perm on org_id and resolves what the organization may see.
// It writes the error response and returns ok=false on failure.
func jobView(c *gin.Context, deps Deps, perm rbac.Permission) (orgID string, v jobadmin.View, ok bool) {
	orgID = c.Param("org_id")
	if !RequireOrgPermission(c, orgID, perm) {
		return "", jobadmin.View{}, false
	}
	if deps.Jobs == nil {
		WriteError(c, http.StatusNotImplemented, CodeNotImplemented, "background jobs are not available")
		return "", jobadmin.View{}, false
	}
	v, err := deps.Jobs.View(c.Request.Context(), orgID)
	if err != nil {
		WriteInternalError(c, err, "resolve job view")
		return "", jobadmin.View{}, false
	}
	return orgID, v, true
}

func parseJobID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("job_id"), 10, 64)
	if err != nil || id <= 0 {
		WriteError(c, http.StatusNotFound, CodeNotFound, "job not found")
		return 0, false
	}
	return id, true
}

// writeJobAdminError maps jobadmin errors to API errors.
func writeJobAdminError(c *gin.Context, err error, context string) {
	switch {
	case errors.Is(err, jobadmin.ErrNotFound):
		WriteError(c, http.StatusNotFound, CodeNotFound, "not found")
	case errors.Is(err, jobadmin.ErrDeploymentOnly):
		WriteError(c, http.StatusForbidden, CodeForbidden, "this action affects every organization sharing the deployment and is not available to one organization")
	case errors.Is(err, jobadmin.ErrConflict):
		WriteError(c, http.StatusConflict, CodeConflict, "the job's current state does not allow this action")
	case errors.Is(err, jobadmin.ErrInvalidCursor):
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "invalid cursor", FieldError{Field: "cursor", Message: "invalid cursor"})
	default:
		WriteInternalError(c, err, context)
	}
}

// parseListFilterValues reads a repeatable, comma-separated query param and
// rejects values outside allowed with a 422. A nil allowed accepts any.
func parseListFilterValues(c *gin.Context, name string, allowed []string) ([]string, bool) {
	var out []string
	for _, raw := range c.QueryArray(name) {
		for v := range strings.SplitSeq(raw, ",") {
			v = strings.TrimSpace(v)
			if v == "" || slices.Contains(out, v) {
				continue
			}
			if allowed != nil && !slices.Contains(allowed, v) {
				WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "unknown "+name,
					FieldError{Field: name, Message: "unknown value " + strconv.Quote(v)})
				return nil, false
			}
			out = append(out, v)
		}
	}
	return out, true
}

func recordJobAudit(c *gin.Context, deps Deps, orgID, action, detail string, metadata map[string]any) {
	if deps.Audit == nil {
		return
	}
	ctx := c.Request.Context()
	event := newAuditEvent(c, action)
	event.Detail = detail
	event.TenantID = ""
	event.OrganizationID = orgID
	event.Metadata = metadata
	if err := deps.Audit.Record(ctx, event); err != nil {
		slog.WarnContext(ctx, "audit record failed", "err", err)
	}
}

func jobAuditMetadata(j jobadmin.Job) map[string]any {
	return map[string]any{"job_id": strconv.FormatInt(j.ID, 10), "kind": j.Kind, "queue": j.Queue}
}

// listJobQueuesHandler lists queues with job counts per state.
//
// @Summary		List background job queues
// @Description	Requires `org_jobs:read`. Counts cover every job when meta.scope is "deployment" (the operator's
// @Description	organization on a self-hosted deployment), otherwise only jobs belonging to the organization's tenants.
// @Tags			jobs
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path		string	true	"Organization ID"
// @Success		200		{object}	jobQueueListResponse
// @Failure		403		{object}	ErrorEnvelope	"forbidden"
// @Failure		500		{object}	ErrorEnvelope	"internal_error"
// @Failure		501		{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/organizations/{org_id}/job-queues [get]
func listJobQueuesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		_, v, ok := jobView(c, deps, rbac.PermissionOrgJobsRead)
		if !ok {
			return
		}
		stats, err := deps.Jobs.QueueStats(c.Request.Context(), v)
		if err != nil {
			WriteInternalError(c, err, "job queue stats")
			return
		}
		data := make([]jobQueueResponse, len(stats))
		for i, s := range stats {
			data[i] = jobQueueResponse{Name: s.Name, PausedAt: utcPtr(s.PausedAt), Counts: s.Counts}
		}
		c.JSON(http.StatusOK, jobQueueListResponse{Data: data, Meta: jobScopeMeta{Scope: string(v.Scope)}})
	}
}

// pauseJobQueueHandler pauses a queue.
//
// @Summary		Pause a background job queue
// @Description	Requires `org_jobs:write`. Jobs already running finish; no new jobs start until the queue is resumed.
// @Description	Only the operator's organization may do this (403 otherwise); never available in the SaaS edition.
// @Tags			jobs
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Param			queue	path	string	true	"Queue name"
// @Success		204		"no body"
// @Failure		403		{object}	ErrorEnvelope	"forbidden"
// @Failure		404		{object}	ErrorEnvelope	"not_found"
// @Failure		500		{object}	ErrorEnvelope	"internal_error"
// @Failure		501		{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/organizations/{org_id}/job-queues/{queue}/pause [post]
func pauseJobQueueHandler(deps Deps) gin.HandlerFunc {
	return queueActionHandler(deps, true)
}

// resumeJobQueueHandler resumes a paused queue.
//
// @Summary		Resume a background job queue
// @Description	Requires `org_jobs:write`. Only the operator's organization may do this (403 otherwise); never
// @Description	available in the SaaS edition.
// @Tags			jobs
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Param			queue	path	string	true	"Queue name"
// @Success		204		"no body"
// @Failure		403		{object}	ErrorEnvelope	"forbidden"
// @Failure		404		{object}	ErrorEnvelope	"not_found"
// @Failure		500		{object}	ErrorEnvelope	"internal_error"
// @Failure		501		{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/organizations/{org_id}/job-queues/{queue}/resume [post]
func resumeJobQueueHandler(deps Deps) gin.HandlerFunc {
	return queueActionHandler(deps, false)
}

func queueActionHandler(deps Deps, pause bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID, v, ok := jobView(c, deps, rbac.PermissionOrgJobsWrite)
		if !ok {
			return
		}
		queue := c.Param("queue")
		action, fn := audit.ActionJobQueueResume, deps.Jobs.ResumeQueue
		if pause {
			action, fn = audit.ActionJobQueuePause, deps.Jobs.PauseQueue
		}
		if err := fn(c.Request.Context(), v, queue); err != nil {
			writeJobAdminError(c, err, "job queue action")
			return
		}
		recordJobAudit(c, deps, orgID, action, queue, map[string]any{"queue": queue})
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// listJobsHandler lists jobs newest first.
//
// @Summary		List background jobs
// @Description	Requires `org_jobs:read`. Newest first, cursor-paginated. queue, state and kind each accept a
// @Description	comma-separated or repeated list; an unknown value is a 422. Args and attempt errors are only
// @Description	returned by the single-job route.
// @Tags			jobs
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path		string	true	"Organization ID"
// @Param			queue	query		string	false	"Queue names"
// @Param			state	query		string	false	"Job states"	Enums(pending,scheduled,available,running,retryable,completed,cancelled,discarded)
// @Param			kind	query		string	false	"Job kinds"
// @Param			cursor	query		string	false	"Opaque cursor from meta.next_cursor"
// @Param			limit	query		int		false	"Page size (default 50, max 200)"
// @Success		200		{object}	jobListResponse
// @Failure		403		{object}	ErrorEnvelope	"forbidden"
// @Failure		422		{object}	ErrorEnvelope	"validation_error"
// @Failure		500		{object}	ErrorEnvelope	"internal_error"
// @Failure		501		{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/organizations/{org_id}/jobs [get]
func listJobsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		_, v, ok := jobView(c, deps, rbac.PermissionOrgJobsRead)
		if !ok {
			return
		}
		kindNames := make([]string, 0)
		for _, k := range deps.Jobs.Kinds(v) {
			kindNames = append(kindNames, k.Kind)
		}
		filter := jobadmin.ListFilter{Cursor: c.Query("cursor")}
		if filter.Queues, ok = parseListFilterValues(c, "queue", deps.Jobs.Queues()); !ok {
			return
		}
		if filter.States, ok = parseListFilterValues(c, "state", jobadmin.States); !ok {
			return
		}
		if filter.Kinds, ok = parseListFilterValues(c, "kind", kindNames); !ok {
			return
		}
		if raw := c.Query("limit"); raw != "" {
			limit, err := strconv.Atoi(raw)
			if err != nil || limit < 1 {
				WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "invalid limit",
					FieldError{Field: "limit", Message: "must be a positive integer"})
				return
			}
			filter.Limit = min(limit, jobadmin.MaxLimit)
		}
		if filter.Limit == 0 {
			filter.Limit = jobadmin.DefaultLimit
		}

		page, err := deps.Jobs.List(c.Request.Context(), v, filter)
		if err != nil {
			writeJobAdminError(c, err, "list jobs")
			return
		}
		data := make([]jobResponse, len(page.Jobs))
		for i, j := range page.Jobs {
			data[i] = toJobResponse(j)
		}
		c.JSON(http.StatusOK, jobListResponse{Data: data, Meta: jobListMeta{
			Scope:      string(v.Scope),
			Limit:      filter.Limit,
			HasMore:    page.NextCursor != "",
			NextCursor: page.NextCursor,
		}})
	}
}

// getJobHandler returns one job with its args and attempt errors.
//
// @Summary		Get a background job
// @Description	Requires `org_jobs:read`. A job outside the organization's view is a 404.
// @Tags			jobs
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path		string	true	"Organization ID"
// @Param			job_id	path		string	true	"Job ID"
// @Success		200		{object}	jobResponse
// @Failure		403		{object}	ErrorEnvelope	"forbidden"
// @Failure		404		{object}	ErrorEnvelope	"not_found"
// @Failure		500		{object}	ErrorEnvelope	"internal_error"
// @Failure		501		{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/organizations/{org_id}/jobs/{job_id} [get]
func getJobHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		_, v, ok := jobView(c, deps, rbac.PermissionOrgJobsRead)
		if !ok {
			return
		}
		id, ok := parseJobID(c)
		if !ok {
			return
		}
		job, err := deps.Jobs.Get(c.Request.Context(), v, id)
		if err != nil {
			writeJobAdminError(c, err, "get job")
			return
		}
		c.JSON(http.StatusOK, toJobResponse(job))
	}
}

// retryJobHandler makes a job available to run now.
//
// @Summary		Retry a background job
// @Description	Requires `org_jobs:write`. Works on any job not already running or waiting to run; a job that used
// @Description	all its attempts gets one more.
// @Tags			jobs
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path		string	true	"Organization ID"
// @Param			job_id	path		string	true	"Job ID"
// @Success		200		{object}	jobResponse
// @Failure		403		{object}	ErrorEnvelope	"forbidden"
// @Failure		404		{object}	ErrorEnvelope	"not_found"
// @Failure		409		{object}	ErrorEnvelope	"conflict: running or already waiting to run"
// @Failure		500		{object}	ErrorEnvelope	"internal_error"
// @Failure		501		{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/organizations/{org_id}/jobs/{job_id}/retry [post]
func retryJobHandler(deps Deps) gin.HandlerFunc {
	return jobActionHandler(deps, audit.ActionJobRetry, func(ctx context.Context, v jobadmin.View, id int64) (jobadmin.Job, error) {
		return deps.Jobs.Retry(ctx, v, id)
	})
}

// cancelJobHandler cancels a job that has not finished.
//
// @Summary		Cancel a background job
// @Description	Requires `org_jobs:write`. A running job is asked to stop and is cancelled when it returns.
// @Tags			jobs
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path		string	true	"Organization ID"
// @Param			job_id	path		string	true	"Job ID"
// @Success		200		{object}	jobResponse
// @Failure		403		{object}	ErrorEnvelope	"forbidden"
// @Failure		404		{object}	ErrorEnvelope	"not_found"
// @Failure		409		{object}	ErrorEnvelope	"conflict: already finished"
// @Failure		500		{object}	ErrorEnvelope	"internal_error"
// @Failure		501		{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/organizations/{org_id}/jobs/{job_id}/cancel [post]
func cancelJobHandler(deps Deps) gin.HandlerFunc {
	return jobActionHandler(deps, audit.ActionJobCancel, func(ctx context.Context, v jobadmin.View, id int64) (jobadmin.Job, error) {
		return deps.Jobs.Cancel(ctx, v, id)
	})
}

func jobActionHandler(deps Deps, action string, fn func(context.Context, jobadmin.View, int64) (jobadmin.Job, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID, v, ok := jobView(c, deps, rbac.PermissionOrgJobsWrite)
		if !ok {
			return
		}
		id, ok := parseJobID(c)
		if !ok {
			return
		}
		job, err := fn(c.Request.Context(), v, id)
		if err != nil {
			writeJobAdminError(c, err, action)
			return
		}
		recordJobAudit(c, deps, orgID, action, job.Kind+" "+strconv.FormatInt(job.ID, 10), jobAuditMetadata(job))
		c.JSON(http.StatusOK, toJobResponse(job))
	}
}

// listJobKindsHandler lists the job kinds visible to the organization.
//
// @Summary		List background job kinds
// @Description	Requires `org_jobs:read`. The values the jobs list's kind filter accepts.
// @Tags			jobs
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path		string	true	"Organization ID"
// @Success		200		{object}	jobKindListResponse
// @Failure		403		{object}	ErrorEnvelope	"forbidden"
// @Failure		500		{object}	ErrorEnvelope	"internal_error"
// @Failure		501		{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/organizations/{org_id}/job-kinds [get]
func listJobKindsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		_, v, ok := jobView(c, deps, rbac.PermissionOrgJobsRead)
		if !ok {
			return
		}
		kinds := deps.Jobs.Kinds(v)
		data := make([]jobKindResponse, len(kinds))
		for i, k := range kinds {
			data[i] = jobKindResponse{Kind: k.Kind, Queue: k.Queue}
		}
		c.JSON(http.StatusOK, jobKindListResponse{Data: data, Meta: jobScopeMeta{Scope: string(v.Scope)}})
	}
}

// listPeriodicJobsHandler lists scheduled system jobs and their latest run.
//
// @Summary		List periodic background jobs
// @Description	Requires `org_jobs:read`. Periodic jobs are deployment-wide, so the list is empty unless meta.scope is
// @Description	"deployment". next_run_at is estimated from the latest run and the interval.
// @Tags			jobs
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path		string	true	"Organization ID"
// @Success		200		{object}	periodicJobListResponse
// @Failure		403		{object}	ErrorEnvelope	"forbidden"
// @Failure		500		{object}	ErrorEnvelope	"internal_error"
// @Failure		501		{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/organizations/{org_id}/periodic-jobs [get]
func listPeriodicJobsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		_, v, ok := jobView(c, deps, rbac.PermissionOrgJobsRead)
		if !ok {
			return
		}
		periodic, err := deps.Jobs.Periodic(c.Request.Context(), v)
		if err != nil {
			WriteInternalError(c, err, "list periodic jobs")
			return
		}
		data := make([]periodicJobResponse, len(periodic))
		for i, p := range periodic {
			data[i] = periodicJobResponse{
				Kind:            p.Kind,
				Queue:           p.Queue,
				IntervalSeconds: int64(p.Interval / time.Second),
				NextRunAt:       utcPtr(p.NextRunAt),
			}
			if p.LastJob != nil {
				last := toJobResponse(*p.LastJob)
				data[i].LastJob = &last
			}
		}
		c.JSON(http.StatusOK, periodicJobListResponse{Data: data, Meta: jobScopeMeta{Scope: string(v.Scope)}})
	}
}

// runPeriodicJobHandler runs a periodic job now.
//
// @Summary		Run a periodic background job now
// @Description	Requires `org_jobs:write`. Inserts the job immediately; the regular schedule is unchanged. Not
// @Description	available in the SaaS edition, or to any organization other than the operator's.
// @Tags			jobs
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path		string	true	"Organization ID"
// @Param			kind	path		string	true	"Periodic job kind"
// @Success		201		{object}	jobResponse
// @Failure		403		{object}	ErrorEnvelope	"forbidden"
// @Failure		404		{object}	ErrorEnvelope	"not_found"
// @Failure		500		{object}	ErrorEnvelope	"internal_error"
// @Failure		501		{object}	ErrorEnvelope	"not_implemented"
// @Router			/api/v1/organizations/{org_id}/periodic-jobs/{kind}/runs [post]
func runPeriodicJobHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID, v, ok := jobView(c, deps, rbac.PermissionOrgJobsWrite)
		if !ok {
			return
		}
		job, err := deps.Jobs.RunPeriodic(c.Request.Context(), v, c.Param("kind"))
		if err != nil {
			writeJobAdminError(c, err, "run periodic job")
			return
		}
		recordJobAudit(c, deps, orgID, audit.ActionPeriodicJobRun, job.Kind, jobAuditMetadata(job))
		c.JSON(http.StatusCreated, toJobResponse(job))
	}
}
