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
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/pagination"
)

type fakeBlockedStore struct {
	filter blockindex.Filter
	page   blockindex.Page
	err    error
}

func (f *fakeBlockedStore) Upsert(context.Context, blockindex.Event, int64, time.Time) error {
	return nil
}

func (f *fakeBlockedStore) MarkExcepted(context.Context, string, string, string, string, []string, bool) error {
	return nil
}

func (f *fakeBlockedStore) List(_ context.Context, _ string, filter blockindex.Filter) (blockindex.Page, error) {
	f.filter = filter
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
		Entries:    []blockindex.Entry{{ID: "e1", Ecosystem: "npm", Name: "bad", Gate: "advisory", Decision: "block", Status: "active", BlockCount: 3}},
		NextCursor: "next",
	}}
	engine := newBlockedRouter(store)

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/blocked-artifacts?gate=advisory,license&status=active&ecosystem=npm&q=ba&limit=500", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if f := store.filter; !slices.Equal(f.Gates, []string{"advisory", "license"}) || f.Statuses[0] != "active" ||
		f.Ecosystems[0] != "npm" || f.Q != "ba" || f.Limit != pagination.MaxLimit {
		t.Errorf("filter = %+v", f)
	}
	var body blockedArtifactListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 1 || body.Data[0].BlockCount != 3 || body.Data[0].Reasons == nil || !body.Meta.HasMore || body.Meta.NextCursor != "next" {
		t.Errorf("body = %+v", body)
	}

	for query, want := range map[string]int{
		"gate=bogus":     http.StatusUnprocessableEntity,
		"decision=allow": http.StatusUnprocessableEntity,
		"limit=0":        http.StatusUnprocessableEntity,
	} {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/blocked-artifacts?"+query, nil))
		if rec.Code != want {
			t.Errorf("%s: status %d, want %d", query, rec.Code, want)
		}
	}

	store.err = pagination.ErrInvalidCursor
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/blocked-artifacts?cursor=x", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad cursor: status %d, want 400", rec.Code)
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
