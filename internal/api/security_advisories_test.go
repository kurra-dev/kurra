package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeTenantAdvisoryStore is a minimal advisory.Store for
// listSecurityAdvisoriesHandler tests — only ListForTenant is exercised,
// with a fixed page and no real join (advisory/postgres's own tests
// cover the real cross-package join query).
type fakeTenantAdvisoryStore struct {
	page      advisory.TenantAdvisoryPage
	err       error
	gotFilter advisory.TenantAdvisoryFilter
	gotTenant string
}

func (f *fakeTenantAdvisoryStore) Get(context.Context, string, string, string) (advisory.Entry, bool, error) {
	panic("not used by listSecurityAdvisoriesHandler")
}
func (f *fakeTenantAdvisoryStore) Set(context.Context, string, string, string, json.RawMessage, time.Time) error {
	panic("not used by listSecurityAdvisoriesHandler")
}
func (f *fakeTenantAdvisoryStore) ListForTenant(_ context.Context, tenantID string, filter advisory.TenantAdvisoryFilter) (advisory.TenantAdvisoryPage, error) {
	f.gotTenant = tenantID
	f.gotFilter = filter
	return f.page, f.err
}

var _ advisory.Store = (*fakeTenantAdvisoryStore)(nil)

func TestListSecurityAdvisoriesHandler(t *testing.T) {
	checkedAt := time.Now().Truncate(time.Second)
	row := advisory.TenantAdvisoryRow{
		Ecosystem: "npm", Name: "left-pad", Version: "1.3.0",
		Entry: advisory.Entry{
			Advisories: json.RawMessage(`[{"id":1,"severity":"moderate"},{"id":2,"severity":"critical"}]`),
			CheckedAt:  checkedAt,
		},
	}

	newRequest := func(deps Deps, query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/advisories?"+query, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleSecurityManager})
		listSecurityAdvisoriesHandler(deps)(c)
		return w
	}

	t.Run("degrades to an empty page when Advisory is unconfigured", func(t *testing.T) {
		w := newRequest(Deps{}, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body struct {
			Data []securityAdvisoryRow `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(body.Data) != 0 {
			t.Fatalf("expected an empty data array, got %+v", body.Data)
		}
	})

	t.Run("reports worst_severity/advisory_count off the raw cached advisories, no Decision when unlicensed", func(t *testing.T) {
		store := &fakeTenantAdvisoryStore{page: advisory.TenantAdvisoryPage{Rows: []advisory.TenantAdvisoryRow{row}}}
		deps := Deps{
			Advisory:    advisory.NewResolver(store, time.Hour, nil),
			Blocklist:   &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Quarantine}},
			Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{}}, // unlicensed
		}
		w := newRequest(deps, "")

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body struct {
			Data []securityAdvisoryRow `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(body.Data) != 1 {
			t.Fatalf("expected exactly one row, got %+v", body.Data)
		}
		got := body.Data[0]
		if got.Ecosystem != "npm" || got.Name != "left-pad" || got.Version != "1.3.0" {
			t.Fatalf("unexpected row identity: %+v", got)
		}
		if got.AdvisoryCount != 2 {
			t.Fatalf("AdvisoryCount = %d, want 2", got.AdvisoryCount)
		}
		if got.WorstSeverity != "critical" {
			t.Fatalf("WorstSeverity = %q, want critical", got.WorstSeverity)
		}
		if got.Decision != nil {
			t.Fatalf("Decision = %v, want nil when the org isn't licensed for advisory_quarantine", got.Decision)
		}
		if store.gotTenant != "t1" {
			t.Fatalf("ListForTenant called with tenant %q, want t1", store.gotTenant)
		}
	})

	t.Run("populates Decision from Blocklist.Check when the org is licensed", func(t *testing.T) {
		store := &fakeTenantAdvisoryStore{page: advisory.TenantAdvisoryPage{Rows: []advisory.TenantAdvisoryRow{row}}}
		deps := Deps{
			Advisory:    advisory.NewResolver(store, time.Hour, nil),
			Blocklist:   &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Quarantine}},
			Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureAdvisoryQuarantine: true}},
		}
		w := newRequest(deps, "")

		var body struct {
			Data []securityAdvisoryRow `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(body.Data) != 1 || body.Data[0].Decision == nil || *body.Data[0].Decision != "quarantine" {
			t.Fatalf("expected Decision=quarantine when licensed, got %+v", body.Data)
		}
	})

	t.Run("passes ecosystem/min_severity/cursor/limit through to the Store filter", func(t *testing.T) {
		store := &fakeTenantAdvisoryStore{}
		deps := Deps{Advisory: advisory.NewResolver(store, time.Hour, nil)}
		newRequest(deps, "ecosystem=npm&min_severity=high&cursor=abc&limit=10")

		if store.gotFilter.Ecosystem != "npm" || store.gotFilter.MinSeverity != "high" || store.gotFilter.Cursor != "abc" || store.gotFilter.Limit != 10 {
			t.Fatalf("unexpected filter passed to Store: %+v", store.gotFilter)
		}
	})

	t.Run("500s when the Store errors", func(t *testing.T) {
		store := &fakeTenantAdvisoryStore{err: context.DeadlineExceeded}
		deps := Deps{Advisory: advisory.NewResolver(store, time.Hour, nil)}
		w := newRequest(deps, "")
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body: %s)", w.Code, w.Body.String())
		}
	})
}
