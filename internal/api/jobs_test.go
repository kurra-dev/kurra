package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/jobadmin"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/rbac"
)

const jobsTestOrg = "org-jobs"

type fakeJobAdmin struct {
	scope      jobadmin.Scope
	job        jobadmin.Job
	err        error
	lastFilter jobadmin.ListFilter
	page       jobadmin.Page
	calls      []string
}

func (f *fakeJobAdmin) View(context.Context, string) (jobadmin.View, error) {
	return jobadmin.View{Scope: f.scope}, nil
}

func (f *fakeJobAdmin) Kinds(jobadmin.View) []jobqueue.KindInfo {
	return []jobqueue.KindInfo{{Kind: "sbom.generate", Queue: "default", TenantScoped: true}}
}

func (f *fakeJobAdmin) Queues() []string { return []string{"default", "osv_ingest"} }

func (f *fakeJobAdmin) QueueStats(context.Context, jobadmin.View) ([]jobadmin.QueueStat, error) {
	return []jobadmin.QueueStat{{Name: "default", Counts: map[string]int{"running": 2}}}, nil
}

func (f *fakeJobAdmin) List(_ context.Context, _ jobadmin.View, filter jobadmin.ListFilter) (jobadmin.Page, error) {
	f.lastFilter = filter
	return f.page, f.err
}

func (f *fakeJobAdmin) Get(context.Context, jobadmin.View, int64) (jobadmin.Job, error) {
	f.calls = append(f.calls, "get")
	return f.job, f.err
}

func (f *fakeJobAdmin) Retry(context.Context, jobadmin.View, int64) (jobadmin.Job, error) {
	f.calls = append(f.calls, "retry")
	return f.job, f.err
}

func (f *fakeJobAdmin) Cancel(context.Context, jobadmin.View, int64) (jobadmin.Job, error) {
	f.calls = append(f.calls, "cancel")
	return f.job, f.err
}

func (f *fakeJobAdmin) Periodic(context.Context, jobadmin.View) ([]jobadmin.PeriodicStatus, error) {
	return []jobadmin.PeriodicStatus{{Kind: "npm.pending_reaper", Queue: "default", Interval: 5 * time.Minute}}, nil
}

func (f *fakeJobAdmin) RunPeriodic(context.Context, jobadmin.View, string) (jobadmin.Job, error) {
	f.calls = append(f.calls, "run")
	return f.job, f.err
}

func (f *fakeJobAdmin) PauseQueue(context.Context, jobadmin.View, string) error {
	f.calls = append(f.calls, "pause")
	return f.err
}

func (f *fakeJobAdmin) ResumeQueue(context.Context, jobadmin.View, string) error {
	f.calls = append(f.calls, "resume")
	return f.err
}

func newJobsTestRouter(jobs JobAdmin, orgID string, perms ...rbac.Permission) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	deps := Deps{}
	if jobs != nil {
		deps.Jobs = jobs
	}
	orgs := engine.Group("/api/v1/organizations/:org_id", func(c *gin.Context) {
		c.Set(principalContextKey, auth.Principal{OrganizationID: orgID, Permissions: permissionSet(perms...)})
	})
	orgs.GET("/job-queues", listJobQueuesHandler(deps))
	orgs.POST("/job-queues/:queue/pause", pauseJobQueueHandler(deps))
	orgs.GET("/job-kinds", listJobKindsHandler(deps))
	orgs.GET("/jobs", listJobsHandler(deps))
	orgs.GET("/jobs/:job_id", getJobHandler(deps))
	orgs.POST("/jobs/:job_id/retry", retryJobHandler(deps))
	orgs.POST("/jobs/:job_id/cancel", cancelJobHandler(deps))
	orgs.GET("/periodic-jobs", listPeriodicJobsHandler(deps))
	orgs.POST("/periodic-jobs/:kind/runs", runPeriodicJobHandler(deps))
	return engine
}

func doJobsRequest(t *testing.T, engine *gin.Engine, method, path string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(method, "/api/v1/organizations/"+jobsTestOrg+path, nil))
	var body map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s %s: %v (%s)", method, path, err, rec.Body.String())
		}
	}
	return rec, body
}

func errorCode(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func TestJobsRoutes_RequireOrgAndPermission(t *testing.T) {
	jobs := &fakeJobAdmin{scope: jobadmin.ScopeDeployment}

	other := newJobsTestRouter(jobs, "another-org", rbac.PermissionOrgJobsRead, rbac.PermissionOrgJobsWrite)
	if rec, _ := doJobsRequest(t, other, http.MethodGet, "/job-queues"); rec.Code != http.StatusForbidden {
		t.Errorf("other org: status %d, want 403", rec.Code)
	}

	readOnly := newJobsTestRouter(jobs, jobsTestOrg, rbac.PermissionOrgJobsRead)
	for _, path := range []string{"/jobs/1/retry", "/jobs/1/cancel", "/job-queues/default/pause", "/periodic-jobs/npm.pending_reaper/runs"} {
		if rec, _ := doJobsRequest(t, readOnly, http.MethodPost, path); rec.Code != http.StatusForbidden {
			t.Errorf("read-only POST %s: status %d, want 403", path, rec.Code)
		}
	}
	if len(jobs.calls) != 0 {
		t.Errorf("service called without write permission: %v", jobs.calls)
	}
}

func TestJobsRoutes_NotConfigured(t *testing.T) {
	engine := newJobsTestRouter(nil, jobsTestOrg, rbac.PermissionOrgJobsRead)
	rec, body := doJobsRequest(t, engine, http.MethodGet, "/job-queues")
	if rec.Code != http.StatusNotImplemented || errorCode(body) != CodeNotImplemented {
		t.Fatalf("status %d code %q, want 501 not_implemented", rec.Code, errorCode(body))
	}
}

func TestListJobQueues_ReportsScope(t *testing.T) {
	engine := newJobsTestRouter(&fakeJobAdmin{scope: jobadmin.ScopeOrganization}, jobsTestOrg, rbac.PermissionOrgJobsRead)
	rec, body := doJobsRequest(t, engine, http.MethodGet, "/job-queues")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if meta := body["meta"].(map[string]any); meta["scope"] != "organization" {
		t.Errorf("scope = %v", meta["scope"])
	}
	data := body["data"].([]any)
	if len(data) != 1 || data[0].(map[string]any)["name"] != "default" {
		t.Errorf("data = %v", data)
	}
}

func TestListJobs_FiltersAndPaging(t *testing.T) {
	jobs := &fakeJobAdmin{
		scope: jobadmin.ScopeDeployment,
		page:  jobadmin.Page{Jobs: []jobadmin.Job{{ID: 42, Kind: "sbom.generate", State: "discarded"}}, NextCursor: "next"},
	}
	engine := newJobsTestRouter(jobs, jobsTestOrg, rbac.PermissionOrgJobsRead)

	rec, body := doJobsRequest(t, engine, http.MethodGet, "/jobs?state=discarded,retryable&queue=default&kind=sbom.generate&limit=500&cursor=abc")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	f := jobs.lastFilter
	if !slices.Equal(f.States, []string{"discarded", "retryable"}) || !slices.Equal(f.Queues, []string{"default"}) ||
		!slices.Equal(f.Kinds, []string{"sbom.generate"}) || f.Limit != jobadmin.MaxLimit || f.Cursor != "abc" {
		t.Errorf("filter = %+v", f)
	}
	meta := body["meta"].(map[string]any)
	if meta["has_more"] != true || meta["next_cursor"] != "next" {
		t.Errorf("meta = %v", meta)
	}
	if id := body["data"].([]any)[0].(map[string]any)["id"]; id != "42" {
		t.Errorf("id = %v, want string 42", id)
	}

	for _, q := range []string{"state=exploded", "queue=nope", "kind=oci.garbage_collection", "limit=0"} {
		rec, body := doJobsRequest(t, engine, http.MethodGet, "/jobs?"+q)
		if rec.Code != http.StatusUnprocessableEntity || errorCode(body) != CodeValidationError {
			t.Errorf("%s: status %d code %q, want 422", q, rec.Code, errorCode(body))
		}
	}
}

func TestJobActions_MapServiceErrors(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		method string
		path   string
		status int
	}{
		{"not found", jobadmin.ErrNotFound, http.MethodGet, "/jobs/7", http.StatusNotFound},
		{"bad id", nil, http.MethodGet, "/jobs/abc", http.StatusNotFound},
		{"retry running", jobadmin.ErrConflict, http.MethodPost, "/jobs/7/retry", http.StatusConflict},
		{"cancel finished", jobadmin.ErrConflict, http.MethodPost, "/jobs/7/cancel", http.StatusConflict},
		{"pause multi-org", jobadmin.ErrDeploymentOnly, http.MethodPost, "/job-queues/default/pause", http.StatusForbidden},
		{"run multi-org", jobadmin.ErrDeploymentOnly, http.MethodPost, "/periodic-jobs/npm.pending_reaper/runs", http.StatusForbidden},
		{"run ok", nil, http.MethodPost, "/periodic-jobs/npm.pending_reaper/runs", http.StatusCreated},
		{"retry ok", nil, http.MethodPost, "/jobs/7/retry", http.StatusOK},
		{"pause ok", nil, http.MethodPost, "/job-queues/default/pause", http.StatusNoContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jobs := &fakeJobAdmin{scope: jobadmin.ScopeDeployment, err: tc.err, job: jobadmin.Job{ID: 7, Kind: "npm.pending_reaper"}}
			engine := newJobsTestRouter(jobs, jobsTestOrg, rbac.PermissionOrgJobsRead, rbac.PermissionOrgJobsWrite)
			if rec, _ := doJobsRequest(t, engine, tc.method, tc.path); rec.Code != tc.status {
				t.Errorf("status %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
		})
	}
}
