package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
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
func (f *fakeTenantAdvisoryStore) Delete(context.Context, string, string, []string) error {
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

	t.Run("meta.known_advisories comes from a store that can count and is omitted otherwise", func(t *testing.T) {
		store := &fakeTenantAdvisoryStore{page: advisory.TenantAdvisoryPage{Rows: []advisory.TenantAdvisoryRow{row}}}
		read := func(osvStore osv.Store) *int {
			deps := Deps{
				Advisory:    advisory.NewResolver(store, time.Hour, nil),
				Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{}},
				OSV:         osvStore,
			}
			w := newRequest(deps, "")
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d (body: %s)", w.Code, w.Body.String())
			}
			var body struct {
				Meta securityAdvisoryMeta `json:"meta"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			return body.Meta.KnownAdvisories
		}
		if got := read(&countingLiveOSV{fakeOSVStore: &fakeOSVStore{}, n: 521058}); got == nil || *got != 521058 {
			t.Errorf("known_advisories = %v, want 521058", got)
		}
		if got := read(&countingLiveOSV{fakeOSVStore: &fakeOSVStore{}, err: errors.New("boom")}); got != nil {
			t.Errorf("known_advisories = %d after a failed count, want it omitted", *got)
		}
		if got := read(&fakeOSVStore{}); got != nil {
			t.Errorf("known_advisories = %d from a store that cannot count, want it omitted", *got)
		}
	})

	t.Run("reports worst_severity/advisory_count off the raw cached advisories, no Decision when unlicensed", func(t *testing.T) {
		store := &fakeTenantAdvisoryStore{page: advisory.TenantAdvisoryPage{Rows: []advisory.TenantAdvisoryRow{row}}}
		deps := Deps{
			Advisory:    advisory.NewResolver(store, time.Hour, nil),
			Blocklist:   &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block}},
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
			t.Fatalf("Decision = %v, want nil when the org isn't licensed for advisory_block", got.Decision)
		}
		if store.gotTenant != "t1" {
			t.Fatalf("ListForTenant called with tenant %q, want t1", store.gotTenant)
		}
	})

	t.Run("populates Decision from Blocklist.Check when the org is licensed", func(t *testing.T) {
		store := &fakeTenantAdvisoryStore{page: advisory.TenantAdvisoryPage{Rows: []advisory.TenantAdvisoryRow{row}}}
		deps := Deps{
			Advisory:    advisory.NewResolver(store, time.Hour, nil),
			Blocklist:   &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block}},
			Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureAdvisoryBlock: true}},
		}
		w := newRequest(deps, "")

		var body struct {
			Data []securityAdvisoryRow `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(body.Data) != 1 || body.Data[0].Decision == nil || *body.Data[0].Decision != "block" {
			t.Fatalf("expected Decision=block when licensed, got %+v", body.Data)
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

// pagingAdvisoryStore is a keyset-paging advisory.Store over a fixed,
// ordered row list, honoring Cursor/Limit/WithTotal like the Postgres one.
type pagingAdvisoryStore struct {
	fakeTenantAdvisoryStore
	rows  []advisory.TenantAdvisoryRow
	calls int
}

func (p *pagingAdvisoryStore) ListForTenant(_ context.Context, _ string, f advisory.TenantAdvisoryFilter) (advisory.TenantAdvisoryPage, error) {
	p.calls++
	start := 0
	if f.Cursor != "" {
		fields, err := pagination.Decode(f.Cursor, 2)
		if err != nil {
			return advisory.TenantAdvisoryPage{}, err
		}
		for i, r := range p.rows {
			if r.Name == fields[0] && r.Version == fields[1] {
				start = i + 1
			}
		}
	}
	limit := pagination.BoundLimit(f.Limit, pagination.DefaultLimit, pagination.MaxLimit)
	end := min(start+limit, len(p.rows))
	page := advisory.TenantAdvisoryPage{Rows: p.rows[start:end], HasMore: end < len(p.rows)}
	if page.HasMore {
		last := p.rows[end-1]
		page.NextCursor = pagination.Encode(last.Name, last.Version)
	}
	if f.WithTotal {
		n := len(p.rows)
		page.Total = &n
	}
	return page, nil
}

// decisionByName answers Blocklist.Check per package name.
type decisionByName map[string]policy.Decision

func (d decisionByName) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	return policy.Verdict{Decision: d[art.Name]}, nil
}

func TestListSecurityAdvisoriesHandler_RowAdvisoriesTotalAndDecisionFilter(t *testing.T) {
	mk := func(name, advisories string) advisory.TenantAdvisoryRow {
		return advisory.TenantAdvisoryRow{Ecosystem: "npm", Name: name, Version: "1.0.0",
			Entry: advisory.Entry{Advisories: json.RawMessage(advisories), CheckedAt: time.Now()}}
	}
	var many []string
	for i := 0; i < 12; i++ {
		many = append(many, `{"id":`+strconv.Itoa(100+i)+`,"title":"t","url":"https://x/`+strconv.Itoa(i)+`","severity":"low"}`)
	}
	rows := []advisory.TenantAdvisoryRow{
		mk("a", `[{"id":1,"title":"Prototype pollution","url":"https://github.com/advisories/GHSA-1","severity":"moderate"},{"id":2,"title":"RCE","url":"https://github.com/advisories/GHSA-2","severity":"critical"}]`),
		mk("b", `[{"id":3,"severity":"high"}]`),
		mk("c", `[{"id":4,"severity":"low"}]`),
		mk("d", `[`+strings.Join(many, ",")+`]`),
		mk("e", `[{"id":5,"severity":"high"}]`),
	}
	decisions := decisionByName{"a": policy.Block, "b": policy.Allow, "c": policy.Block, "d": policy.Block, "e": policy.Allow}

	run := func(store advisory.Store, licensed bool, query string) (int, struct {
		Data []securityAdvisoryRow `json:"data"`
		Meta securityAdvisoryMeta  `json:"meta"`
	}) {
		deps := Deps{
			Advisory:    advisory.NewResolver(store, time.Hour, nil),
			Blocklist:   decisions,
			Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureAdvisoryBlock: licensed}},
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/advisories?"+query, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleSecurityManager})
		listSecurityAdvisoriesHandler(deps)(c)
		var body struct {
			Data []securityAdvisoryRow `json:"data"`
			Meta securityAdvisoryMeta  `json:"meta"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
	names := func(rs []securityAdvisoryRow) string {
		var out []string
		for _, r := range rs {
			out = append(out, r.Name)
		}
		return strings.Join(out, ",")
	}

	t.Run("rows carry advisories worst first, capped at 10, count intact", func(t *testing.T) {
		_, body := run(&pagingAdvisoryStore{rows: rows}, false, "")
		a := body.Data[0]
		if len(a.Advisories) != 2 || a.Advisories[0].ID != "2" || a.Advisories[0].Title != "RCE" ||
			a.Advisories[0].URL != "https://github.com/advisories/GHSA-2" || a.Advisories[0].Severity != "critical" {
			t.Fatalf("advisories = %+v", a.Advisories)
		}
		d := body.Data[3]
		if d.AdvisoryCount != 12 || len(d.Advisories) != maxRowAdvisories {
			t.Fatalf("count=%d len=%d, want 12 and 10", d.AdvisoryCount, len(d.Advisories))
		}
	})

	t.Run("total is independent of the page and of the cursor", func(t *testing.T) {
		_, p1 := run(&pagingAdvisoryStore{rows: rows}, false, "limit=2")
		if p1.Meta.Total == nil || *p1.Meta.Total != 5 || !p1.Meta.HasMore {
			t.Fatalf("meta = %+v", p1.Meta)
		}
		_, p2 := run(&pagingAdvisoryStore{rows: rows}, false, "limit=2&cursor="+p1.Meta.NextCursor)
		if p2.Meta.Total == nil || *p2.Meta.Total != 5 || names(p2.Data) != "c,d" {
			t.Fatalf("page 2 = %s meta %+v", names(p2.Data), p2.Meta)
		}
	})

	t.Run("total is omitted when the store gives none", func(t *testing.T) {
		store := &fakeTenantAdvisoryStore{page: advisory.TenantAdvisoryPage{Rows: rows[:1]}}
		_, body := run(store, false, "")
		if body.Meta.Total != nil {
			t.Fatalf("total = %v, want omitted", *body.Meta.Total)
		}
	})

	t.Run("decision filter pages correctly and counts every match", func(t *testing.T) {
		_, p1 := run(&pagingAdvisoryStore{rows: rows}, true, "decision=block&limit=2")
		if names(p1.Data) != "a,c" || !p1.Meta.HasMore || p1.Meta.NextCursor == "" || p1.Meta.Total == nil || *p1.Meta.Total != 3 {
			t.Fatalf("page 1 = %s meta %+v", names(p1.Data), p1.Meta)
		}
		_, p2 := run(&pagingAdvisoryStore{rows: rows}, true, "decision=block&limit=2&cursor="+p1.Meta.NextCursor)
		if names(p2.Data) != "d" || p2.Meta.HasMore || p2.Meta.NextCursor != "" || *p2.Meta.Total != 3 {
			t.Fatalf("page 2 = %s meta %+v", names(p2.Data), p2.Meta)
		}
	})

	t.Run("decision filter with no match returns an empty array and total 0", func(t *testing.T) {
		_, body := run(&pagingAdvisoryStore{rows: rows[:1]}, true, "decision=allow")
		if body.Data == nil || len(body.Data) != 0 || body.Meta.Total == nil || *body.Meta.Total != 0 || body.Meta.HasMore {
			t.Fatalf("body = %+v", body)
		}
	})

	t.Run("unknown decision is a 422", func(t *testing.T) {
		code, _ := run(&pagingAdvisoryStore{rows: rows}, true, "decision=none")
		if code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", code)
		}
	})

	t.Run("unlicensed: not_evaluated matches every row, other values match none", func(t *testing.T) {
		_, ne := run(&pagingAdvisoryStore{rows: rows}, false, "decision=not_evaluated&limit=3")
		if names(ne.Data) != "a,b,c" || ne.Meta.Total == nil || *ne.Meta.Total != 5 {
			t.Fatalf("not_evaluated = %s %+v", names(ne.Data), ne.Meta)
		}
		_, bl := run(&pagingAdvisoryStore{rows: rows}, false, "decision=block")
		if len(bl.Data) != 0 || bl.Meta.Total == nil || *bl.Meta.Total != 0 {
			t.Fatalf("block = %+v", bl)
		}
	})

	t.Run("an invalid cursor under a decision filter is a 400", func(t *testing.T) {
		code, _ := run(&pagingAdvisoryStore{rows: rows}, true, "decision=block&cursor=!!")
		if code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", code)
		}
	})
}

func TestListSecurityAdvisoriesHandler_MultiValueFilters(t *testing.T) {
	mk := func(name string) advisory.TenantAdvisoryRow {
		return advisory.TenantAdvisoryRow{Ecosystem: "npm", Name: name, Version: "1.0.0",
			Entry: advisory.Entry{Advisories: json.RawMessage(`[{"id":1,"severity":"high"}]`), CheckedAt: time.Now()}}
	}
	rows := []advisory.TenantAdvisoryRow{mk("a"), mk("b"), mk("c"), mk("d")}
	decisions := decisionByName{"a": policy.Block, "b": policy.Allow, "c": policy.Block, "d": policy.Block}

	run := func(store advisory.Store, licensed bool, query string) (*httptest.ResponseRecorder, struct {
		Data []securityAdvisoryRow `json:"data"`
		Meta securityAdvisoryMeta  `json:"meta"`
	}) {
		deps := Deps{
			Advisory:    advisory.NewResolver(store, time.Hour, nil),
			Blocklist:   decisions,
			Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureAdvisoryBlock: licensed}},
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/advisories?"+query, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleSecurityManager})
		listSecurityAdvisoriesHandler(deps)(c)
		var body struct {
			Data []securityAdvisoryRow `json:"data"`
			Meta securityAdvisoryMeta  `json:"meta"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w, body
	}
	names := func(rs []securityAdvisoryRow) string {
		var out []string
		for _, r := range rs {
			out = append(out, r.Name)
		}
		return strings.Join(out, ",")
	}

	t.Run("meta advertises multi_filter", func(t *testing.T) {
		w, body := run(&pagingAdvisoryStore{rows: rows}, false, "")
		if !body.Meta.MultiFilter || !strings.Contains(w.Body.String(), `"multi_filter":true`) {
			t.Fatalf("body = %s", w.Body.String())
		}
	})

	t.Run("repeated and comma-separated decisions are one IN set", func(t *testing.T) {
		for _, q := range []string{"decision=block&decision=not_evaluated", "decision=block,not_evaluated", "decision=block,%20not_evaluated&decision=block"} {
			_, body := run(&pagingAdvisoryStore{rows: rows}, true, q)
			if names(body.Data) != "a,c,d" || body.Meta.Total == nil || *body.Meta.Total != 3 {
				t.Fatalf("%s: rows = %s meta %+v", q, names(body.Data), body.Meta)
			}
		}
	})

	t.Run("a decision set pages and counts correctly", func(t *testing.T) {
		store := &pagingAdvisoryStore{rows: rows}
		_, p1 := run(store, true, "decision=block,not_evaluated&limit=2")
		if names(p1.Data) != "a,c" || !p1.Meta.HasMore || *p1.Meta.Total != 3 {
			t.Fatalf("page 1 = %s %+v", names(p1.Data), p1.Meta)
		}
		_, p2 := run(store, true, "decision=block,not_evaluated&limit=2&cursor="+p1.Meta.NextCursor)
		if names(p2.Data) != "d" || p2.Meta.HasMore {
			t.Fatalf("page 2 = %s %+v", names(p2.Data), p2.Meta)
		}
	})

	t.Run("not_evaluated joins the set; unlicensed it matches every row", func(t *testing.T) {
		_, body := run(&pagingAdvisoryStore{rows: rows}, false, "decision=block,not_evaluated")
		if len(body.Data) != 4 {
			t.Fatalf("rows = %s", names(body.Data))
		}
		_, none := run(&pagingAdvisoryStore{rows: rows}, false, "decision=block,allow")
		if len(none.Data) != 0 || *none.Meta.Total != 0 {
			t.Fatalf("rows = %s", names(none.Data))
		}
	})

	t.Run("one ecosystem stays the singular store field, several use the list", func(t *testing.T) {
		store := &fakeTenantAdvisoryStore{page: advisory.TenantAdvisoryPage{Rows: rows[:1]}}
		run(store, false, "ecosystem=npm")
		if store.gotFilter.Ecosystem != "npm" || len(store.gotFilter.Ecosystems) != 0 {
			t.Fatalf("filter = %+v", store.gotFilter)
		}
		run(store, false, "ecosystem=npm&ecosystem=pypi,npm")
		if store.gotFilter.Ecosystem != "" || strings.Join(store.gotFilter.Ecosystems, ",") != "npm,pypi" {
			t.Fatalf("filter = %+v", store.gotFilter)
		}
	})

	t.Run("a bad value is a 422 naming the field and the value", func(t *testing.T) {
		for q, want := range map[string][2]string{
			"decision=block,bogus": {"decision", `"bogus"`},
			"ecosystem=npm,NPM%21": {"ecosystem", `"NPM!"`},
		} {
			w, _ := run(&pagingAdvisoryStore{rows: rows}, true, q)
			if w.Code != http.StatusUnprocessableEntity ||
				!strings.Contains(w.Body.String(), want[0]) || !strings.Contains(w.Body.String(), strings.ReplaceAll(want[1], `"`, `\"`)) {
				t.Fatalf("%s: %d %s", q, w.Code, w.Body.String())
			}
		}
	})

	t.Run("more than the cap is a 422", func(t *testing.T) {
		var parts []string
		for i := 0; i < maxFilterValues+1; i++ {
			parts = append(parts, "e"+strconv.Itoa(i))
		}
		w, _ := run(&pagingAdvisoryStore{rows: rows}, true, "ecosystem="+strings.Join(parts, ","))
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d", w.Code)
		}
	})
}

func TestListSecurityAdvisoriesHandler_AdvisoryDetails(t *testing.T) {
	full := `[{"id":1096482,"url":"https://github.com/advisories/GHSA-wc9g-mqfw-jrwm","title":"XSS","severity":"moderate",` +
		`"vulnerable_versions":">=1.0.0 <1.11.1","cwe":["CWE-79"],` +
		`"cvss":{"score":6.1,"vectorString":"CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N"},"aliases":["CVE-2024-0001"],` +
		`"published":"2024-03-05T10:00:00Z"}]`
	old := `[{"id":2,"url":"https://example.test/a","title":"old","severity":"low"}]`
	rows := []advisory.TenantAdvisoryRow{
		{Ecosystem: "npm", Name: "express", Version: "1.0.0", Entry: advisory.Entry{Advisories: json.RawMessage(full), CheckedAt: time.Now()}},
		{Ecosystem: "npm", Name: "old", Version: "1.0.0", Entry: advisory.Entry{Advisories: json.RawMessage(old), CheckedAt: time.Now()}},
	}
	deps := Deps{Advisory: advisory.NewResolver(&pagingAdvisoryStore{rows: rows}, time.Hour, nil)}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/advisories", nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleSecurityManager})
	listSecurityAdvisoriesHandler(deps)(c)

	var body struct {
		Data []securityAdvisoryRow `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Data) != 2 {
		t.Fatalf("body = %s (%v)", w.Body.String(), err)
	}
	a := body.Data[0].Advisories[0]
	if a.VulnerableVersions != ">=1.0.0 <1.11.1" || strings.Join(a.CWEs, ",") != "CWE-79" ||
		strings.Join(a.Aliases, ",") != "GHSA-wc9g-mqfw-jrwm,CVE-2024-0001" || a.Published != "2024-03-05T10:00:00Z" ||
		a.CVSS == nil || a.CVSS.Version != "3.1" || a.CVSS.Score == nil || *a.CVSS.Score != 6.1 ||
		a.CVSS.Vector != "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N" {
		t.Fatalf("advisory = %+v", a)
	}
	// A row cached before these fields existed carries none of them, and none are invented.
	o := body.Data[1].Advisories[0]
	if o.CVSS != nil || o.VulnerableVersions != "" || len(o.CWEs) != 0 || len(o.Aliases) != 0 {
		t.Fatalf("old advisory = %+v", o)
	}
	if strings.Contains(w.Body.String(), `"cvss":null`) || strings.Contains(w.Body.String(), `"cwes":null`) {
		t.Fatalf("absent fields must be omitted: %s", w.Body.String())
	}
}

// countingLiveOSV is a fakeOSVStore that can count its live records.
type countingLiveOSV struct {
	*fakeOSVStore
	n   int
	err error
}

func (c *countingLiveOSV) CountLive(context.Context) (int, error) { return c.n, c.err }
