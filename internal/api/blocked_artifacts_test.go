package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type fakeBlockedStore struct {
	filter    blockindex.Filter
	page      blockindex.Page
	err       error
	active    []blockindex.RefusedFile
	tenantIDs []string
}

func (f *fakeBlockedStore) ActiveVersions(context.Context, string, string, string) ([]blockindex.RefusedFile, error) {
	return f.active, nil
}

func (f *fakeBlockedStore) ResolveAged(context.Context, time.Time) (int64, error) { return 0, nil }

func (f *fakeBlockedStore) Upsert(context.Context, blockindex.Event, int64, time.Time) error {
	return nil
}

func (f *fakeBlockedStore) MarkExcepted(context.Context, string, string, string, string, []string, bool, blockindex.Change) error {
	return nil
}

func (f *fakeBlockedStore) Resolve(context.Context, string, string, string, string, []string, blockindex.Change) error {
	return nil
}

func (f *fakeBlockedStore) ListOpen(context.Context, []string, string, int) ([]blockindex.Entry, error) {
	return nil, nil
}

func (f *fakeBlockedStore) SetStatus(_ context.Context, _, id, status string, ch blockindex.Change) (blockindex.Entry, error) {
	for i, e := range f.page.Entries {
		if e.ID == id {
			f.page.Entries[i].Status = status
			f.page.Entries[i].ResolvedBy = ch.By
			f.page.Entries[i].Resolution = ch.Cause
			return f.page.Entries[i], nil
		}
	}
	return blockindex.Entry{}, blockindex.ErrNotFound
}

func (f *fakeBlockedStore) PruneResolved(context.Context, time.Time) (int64, error) { return 0, nil }

func (f *fakeBlockedStore) List(ctx context.Context, tenantID string, filter blockindex.Filter) (blockindex.Page, error) {
	return f.ListAcross(ctx, []string{tenantID}, filter)
}

func (f *fakeBlockedStore) ListAcross(_ context.Context, tenantIDs []string, filter blockindex.Filter) (blockindex.Page, error) {
	f.filter = filter
	f.tenantIDs = tenantIDs
	return f.page, f.err
}

func (f *fakeBlockedStore) Get(_ context.Context, _, id string) (blockindex.Entry, error) {
	for _, e := range f.page.Entries {
		if e.ID == id {
			return e, nil
		}
	}
	return blockindex.Entry{}, blockindex.ErrNotFound
}

func newBlockedRouter(store blockindex.Store) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	deps := Deps{BlockedArtifacts: store}
	tenants := engine.Group("/api/v1/tenants/:tenant_id", func(c *gin.Context) {
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
	})
	tenants.GET("/security/blocked-artifacts", listBlockedArtifactsHandler(deps))
	tenants.GET("/security/blocked-artifacts/:entry_id", getBlockedArtifactHandler(deps))
	return engine
}

func TestListBlockedArtifacts(t *testing.T) {
	store := &fakeBlockedStore{page: blockindex.Page{
		Entries:    []blockindex.Entry{{ID: "e1", Ecosystem: "npm", Name: "bad", Gate: "advisory", Status: "active", BlockCount: 3}},
		NextCursor: "next",
	}}
	engine := newBlockedRouter(store)

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/blocked-artifacts?gate=advisory,license&status=active&ecosystem=npm&q=ba&limit=500", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if f := store.filter; !slices.Equal(f.Gates, []string{"advisory", "license"}) || f.Statuses[0] != "active" ||
		!slices.Equal(f.Ecosystems, []string{"npm", "npm-published"}) || f.Q != "ba" || f.Limit != pagination.MaxLimit {
		t.Errorf("filter = %+v", f)
	}
	var body blockedArtifactListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 1 || body.Data[0].BlockCount != 3 || body.Data[0].Reasons == nil || !body.Meta.HasMore || body.Meta.NextCursor != "next" {
		t.Errorf("body = %+v", body)
	}
	if body.Data[0].Ecosystem != "npm" || body.Data[0].Hosted {
		t.Errorf("mirror entry = %+v, want npm, not hosted", body.Data[0])
	}

	// A refusal of a hosted package is that ecosystem's, hosted; the catalog's
	// id never shows.
	store.page = blockindex.Page{Entries: []blockindex.Entry{{ID: "e2", Ecosystem: "npm-published", Name: "@acme/widget", Gate: "governance", Status: "active"}}}
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/blocked-artifacts", nil))
	body = blockedArtifactListResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 1 || body.Data[0].Ecosystem != "npm" || !body.Data[0].Hosted {
		t.Errorf("hosted entry = %+v, want npm, hosted", body.Data)
	}

	for query, want := range map[string]int{
		"gate=bogus":              http.StatusUnprocessableEntity,
		"limit=0":                 http.StatusUnprocessableEntity,
		"hosted=maybe":            http.StatusUnprocessableEntity,
		"ecosystem=npm-published": http.StatusUnprocessableEntity,
	} {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/blocked-artifacts?"+query, nil))
		if rec.Code != want {
			t.Errorf("%s: status %d, want %d", query, rec.Code, want)
		}
	}

	for query, want := range map[string][]string{
		"ecosystem=npm&hosted=true":  {"npm-published"},
		"ecosystem=npm&hosted=false": {"npm"},
		"hosted=false":               ecosystem.Names(),
	} {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/blocked-artifacts?"+query, nil))
		if rec.Code != http.StatusOK || !slices.Equal(store.filter.Ecosystems, want) {
			t.Errorf("%s: status %d, ecosystems %v, want %v", query, rec.Code, store.filter.Ecosystems, want)
		}
	}

	store.err = pagination.ErrInvalidCursor
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/blocked-artifacts?cursor=x", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad cursor: status %d, want 400", rec.Code)
	}
}

// Who blocked and who resolved an entry are returned when recorded and
// absent when not.
func TestBlockedArtifactResponse_Actors(t *testing.T) {
	r := toBlockedArtifactResponse(blockindex.Entry{
		ID: "e1", Gate: "governance", Status: blockindex.StatusResolved,
		BlockedBy: "u1", BlockedByName: "alice@example.com",
		ResolvedBy: "service_principal:sp1", ResolvedByName: "ci-bot", Resolution: blockindex.CauseBlockRemoved,
	})
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{
		"blocked_by_id": "u1", "blocked_by_name": "alice@example.com",
		"resolved_by_id": "service_principal:sp1", "resolved_by_name": "ci-bot", "resolution": "block_removed",
	} {
		if got[k] != want {
			t.Errorf("%s = %v, want %q", k, got[k], want)
		}
	}

	raw, err = json.Marshal(toBlockedArtifactResponse(blockindex.Entry{ID: "e2", Gate: "advisory", Status: blockindex.StatusActive}))
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"blocked_by_id", "blocked_by_name", "resolved_by_id", "resolved_by_name", "resolution"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s present on an entry with nothing recorded", k)
		}
	}
}

type stubRechecker struct {
	status string
	err    error
}

func (s stubRechecker) Recheck(context.Context, string, blockindex.Entry) (string, error) {
	return s.status, s.err
}

func (stubRechecker) Gates() []string { return []string{"advisory"} }

func TestRecheckBlockedArtifact(t *testing.T) {
	cases := []struct {
		name      string
		rechecker blockindex.Rechecker
		entry     string
		want      int
		status    string
	}{
		{"resolved", stubRechecker{status: blockindex.StatusResolved}, "e1", http.StatusOK, blockindex.StatusResolved},
		{"unchanged", stubRechecker{}, "e1", http.StatusOK, blockindex.StatusActive},
		{"advisories unreadable", stubRechecker{err: errors.New("down")}, "e1", http.StatusBadGateway, ""},
		{"gate not re-checkable", stubRechecker{}, "e2", http.StatusUnprocessableEntity, ""},
		{"unknown entry", stubRechecker{}, "nope", http.StatusNotFound, ""},
		{"no rechecker", nil, "e1", http.StatusNotImplemented, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeBlockedStore{page: blockindex.Page{Entries: []blockindex.Entry{
				{ID: "e1", Gate: "advisory", Status: blockindex.StatusActive},
				{ID: "e2", Gate: "min_age", Status: blockindex.StatusActive},
			}}}
			gin.SetMode(gin.TestMode)
			engine := gin.New()
			deps := Deps{BlockedArtifacts: store, BlockRechecker: tc.rechecker}
			engine.POST("/api/v1/tenants/:tenant_id/security/blocked-artifacts/:entry_id/recheck", func(c *gin.Context) {
				c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "o1", UserID: "u1"})
			}, recheckBlockedArtifactHandler(deps))

			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/security/blocked-artifacts/"+tc.entry+"/recheck", nil))
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.status != "" {
				var body blockedArtifactResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Status != tc.status {
					t.Errorf("body status = %q, want %q", body.Status, tc.status)
				}
				// A re-check that changed the entry names who ran it.
				changed := tc.status != blockindex.StatusActive
				if changed && (body.ResolvedByID != "u1" || body.Resolution != blockindex.CauseRecheck) {
					t.Errorf("resolved by %q (%q), want u1 (recheck)", body.ResolvedByID, body.Resolution)
				}
				if !changed && (body.ResolvedByID != "" || body.Resolution != "") {
					t.Errorf("unchanged entry resolved by %q (%q), want nobody", body.ResolvedByID, body.Resolution)
				}
			}
		})
	}
}

// The org list spans the organization's tenants only, and a tenant filter
// must name one of them.
func TestListOrgBlockedArtifacts(t *testing.T) {
	store := &fakeBlockedStore{}
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "o1"},
		"t2": {ID: "t2", OrganizationID: "o1"},
		"tx": {ID: "tx", OrganizationID: "other"},
	}}
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	deps := Deps{BlockedArtifacts: store, Tenancy: tenancyStore}
	engine.GET("/api/v1/organizations/:org_id/security/blocked-artifacts", func(c *gin.Context) {
		c.Set(principalContextKey, auth.Principal{OrganizationID: "o1", Permissions: permissionSet(rbac.PermissionOrgSecurityRead)})
	}, listOrgBlockedArtifactsHandler(deps))
	get := func(path string) int {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code
	}

	if code := get("/api/v1/organizations/o1/security/blocked-artifacts"); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	slices.Sort(store.tenantIDs)
	if !slices.Equal(store.tenantIDs, []string{"t1", "t2"}) {
		t.Errorf("tenants = %v, want the organization's", store.tenantIDs)
	}
	if code := get("/api/v1/organizations/o1/security/blocked-artifacts?tenant=t2"); code != http.StatusOK || !slices.Equal(store.tenantIDs, []string{"t2"}) {
		t.Errorf("tenant filter: status %d, tenants %v", code, store.tenantIDs)
	}
	if code := get("/api/v1/organizations/o1/security/blocked-artifacts?tenant=tx"); code != http.StatusUnprocessableEntity {
		t.Errorf("another organization's tenant: status %d, want 422", code)
	}
	if code := get("/api/v1/organizations/other/security/blocked-artifacts"); code != http.StatusForbidden {
		t.Errorf("another organization: status %d, want 403", code)
	}
}

// Without advisory data an npm id stays bare; an OSV-backed ecosystem's ids
// always link to osv.dev.
func TestReferenceDetails_Fallbacks(t *testing.T) {
	npm := referenceDetails(context.Background(), Deps{}, blockindex.Entry{Ecosystem: "npm", Name: "multer", References: []string{"1239936"}})
	if len(npm) != 1 || npm[0].ID != "1239936" || npm[0].URL != "" {
		t.Errorf("npm = %+v", npm)
	}
	py := referenceDetails(context.Background(), Deps{}, blockindex.Entry{Ecosystem: "pypi", Name: "requests", References: []string{"GHSA-9wx4-h78v-vm56"}})
	if len(py) != 1 || py[0].URL != "https://osv.dev/vulnerability/GHSA-9wx4-h78v-vm56" {
		t.Errorf("pypi = %+v", py)
	}
	if got := referenceDetails(context.Background(), Deps{}, blockindex.Entry{Ecosystem: "npm"}); got != nil {
		t.Errorf("no references = %+v, want nil", got)
	}
}

func TestBlockedArtifacts_TenantAndNotFound(t *testing.T) {
	store := &fakeBlockedStore{page: blockindex.Page{Entries: []blockindex.Entry{{ID: "e1"}}}}
	engine := newBlockedRouter(store)
	for path, want := range map[string]int{
		"/api/v1/tenants/other/security/blocked-artifacts": http.StatusForbidden,
		"/api/v1/tenants/t1/security/blocked-artifacts/e1": http.StatusOK,
		"/api/v1/tenants/t1/security/blocked-artifacts/e2": http.StatusNotFound,
	} {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("%s: status %d, want %d", path, rec.Code, want)
		}
	}
}
