package artifactgovernance

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeTokenStore is a minimal token store: api.Deps/NewRouter is the real
// seam, not kurra's private test fixtures.
type fakeTokenStore struct {
	validToken string
	principal  auth.Principal
}

func (f *fakeTokenStore) CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (auth.Token, error) {
	return auth.Token{}, nil
}
func (f *fakeTokenStore) VerifyToken(ctx context.Context, plaintext string) (auth.Principal, error) {
	if plaintext != f.validToken {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return f.principal, nil
}
func (f *fakeTokenStore) RevokeToken(ctx context.Context, tenantID, id string) error { return nil }
func (f *fakeTokenStore) ListTokens(ctx context.Context, tenantID string, filter auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{}, nil
}

// newTestServer wires RegisterAdminRoutes via ExtendRoutes exactly the
// way app.Run does in production —
// role resolves through rbactest's fixture, so RequireAdminPermission
// enforces for real rather than fail-closed on "no resolver wired."
func newTestServer(store Store, invalidate cache.BlocklistInvalidator) http.Handler {
	return newTestServerAudit(store, invalidate, nil)
}

// recordingAuditStore keeps every recorded event; the rest of audit.Store
// is never called by these handlers.
type recordingAuditStore struct {
	audit.Store
	events []audit.Event
}

func (r *recordingAuditStore) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}

func newTestServerAudit(store Store, invalidate cache.BlocklistInvalidator, logger *audit.Logger, opts ...RouteOption) http.Handler {
	return newTestServerBlocked(store, invalidate, logger, nil, "", opts...)
}

// newTestServerBlocked is newTestServerAudit with a block index and the
// caller signed in as userID.
func newTestServerBlocked(store Store, invalidate cache.BlocklistInvalidator, logger *audit.Logger, blocked blockindex.Store, userID string, opts ...RouteOption) http.Handler {
	rbacStore := rbactest.NewStore()
	deps := api.Deps{
		Gateway: cache.New(storagetest.Shared{Store: memstore.New()}),
		Tokens: &fakeTokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: userID, Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
		},
		PermissionResolver:   api.NewPermissionResolver(rbacStore, nil),
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(engine *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			RegisterAdminRoutes(admin, store, logger, invalidate, blocked, opts...)
		},
	}
	return api.NewRouter(deps)
}

func doRequest(t *testing.T, router http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Authorization", "Bearer kurra_test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestSetOverrideHandler_DecisionValidation(t *testing.T) {
	cases := []struct {
		decision   string
		wantStatus int
	}{
		{"block", http.StatusCreated},
		{"quarantine", http.StatusUnprocessableEntity},
		{"allow", http.StatusCreated},
		{"bogus", http.StatusUnprocessableEntity},
		{"", http.StatusUnprocessableEntity},
	}

	for _, tc := range cases {
		t.Run(tc.decision, func(t *testing.T) {
			router := newTestServer(newFakeStore(), nil)
			rec := doRequest(t, router, http.MethodPost, "/api/v1/tenants/t1/artifacts/governance", setOverrideRequest{
				Ecosystem: "npm",
				Name:      "left-pad",
				Decision:  tc.decision,
				Reason:    "reviewed",
			})
			if rec.Code != tc.wantStatus {
				t.Fatalf("decision %q: got status %d, want %d, body: %s", tc.decision, rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestSetOverrideHandler_AllowRoundTrips(t *testing.T) {
	store := newFakeStore()
	router := newTestServer(store, nil)

	rec := doRequest(t, router, http.MethodPost, "/api/v1/tenants/t1/artifacts/governance", setOverrideRequest{
		Ecosystem: "npm",
		Name:      "left-pad",
		Decision:  "allow",
		Reason:    "reviewed, safe",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d, body: %s", rec.Code, rec.Body.String())
	}

	var resp overrideResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Decision != "allow" {
		t.Fatalf("expected decision %q in response, got %q", "allow", resp.Decision)
	}

	override, found, err := store.GetOverride(context.Background(), "t1", registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0"})
	if err != nil {
		t.Fatalf("GetOverride: %v", err)
	}
	if !found {
		t.Fatalf("expected override to be found")
	}
	if override.Decision != policy.Allow {
		t.Fatalf("expected stored decision to be policy.Allow, got %v", override.Decision)
	}
}

func (f *fakeTokenStore) LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error) {
	return nil, nil
}

// fakeInvalidator records every Invalidate call — used to assert
// setOverrideHandler/clearOverrideHandler call CacheInvalidator on a
// successful write, and don't when there's nothing to report (a failed
// write never reaches this call at all — see setOverrideHandler's
// ordering).
type fakeInvalidator struct {
	calls []invalidateCall
}

type invalidateCall struct {
	tenantID, ecosystem, name string
}

func (f *fakeInvalidator) Invalidate(tenantID, ecosystem, name string) {
	f.calls = append(f.calls, invalidateCall{tenantID, ecosystem, name})
}

func TestSetOverrideHandler_InvalidatesCacheOnSuccess(t *testing.T) {
	invalidator := &fakeInvalidator{}
	router := newTestServer(newFakeStore(), invalidator)

	rec := doRequest(t, router, http.MethodPost, "/api/v1/tenants/t1/artifacts/governance", setOverrideRequest{
		Ecosystem: "npm",
		Name:      "left-pad",
		Version:   "1.0.0",
		Decision:  "block",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d, body: %s", rec.Code, rec.Body.String())
	}

	if len(invalidator.calls) != 1 {
		t.Fatalf("Invalidate called %d times, want 1", len(invalidator.calls))
	}
	want := invalidateCall{tenantID: "t1", ecosystem: "npm", name: "left-pad"}
	if invalidator.calls[0] != want {
		t.Fatalf("Invalidate called with %+v, want %+v", invalidator.calls[0], want)
	}
}

func TestSetOverrideHandler_DoesNotInvalidateOnValidationFailure(t *testing.T) {
	invalidator := &fakeInvalidator{}
	router := newTestServer(newFakeStore(), invalidator)

	rec := doRequest(t, router, http.MethodPost, "/api/v1/tenants/t1/artifacts/governance", setOverrideRequest{
		Ecosystem: "npm",
		Name:      "left-pad",
		Decision:  "bogus",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d, body: %s", rec.Code, rec.Body.String())
	}
	if len(invalidator.calls) != 0 {
		t.Fatalf("Invalidate called %d times, want 0 (request never reached the store)", len(invalidator.calls))
	}
}

func TestClearOverrideHandler_InvalidatesCacheOnSuccess(t *testing.T) {
	invalidator := &fakeInvalidator{}
	router := newTestServer(newFakeStore(), invalidator)

	rec := doRequest(t, router, http.MethodDelete, "/api/v1/tenants/t1/artifacts/governance?ecosystem=npm&name=left-pad&version=1.0.0", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d, body: %s", rec.Code, rec.Body.String())
	}

	if len(invalidator.calls) != 1 {
		t.Fatalf("Invalidate called %d times, want 1", len(invalidator.calls))
	}
	want := invalidateCall{tenantID: "t1", ecosystem: "npm", name: "left-pad"}
	if invalidator.calls[0] != want {
		t.Fatalf("Invalidate called with %+v, want %+v", invalidator.calls[0], want)
	}
}

// A Docker Hub official image typed as "alpine" is stored, invalidated and
// echoed as "library/alpine", the name the mirror gate carries; a qualified name
// is left alone.
func TestDockerOverridesAreCanonicalised(t *testing.T) {
	store := newFakeStore()
	invalidator := &fakeInvalidator{}
	router := newTestServer(store, invalidator)

	rec := doRequest(t, router, http.MethodPost, govPath, setOverrideRequest{Ecosystem: "docker", Name: "alpine", Decision: "block"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("set: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := store.overrides[[3]string{"docker", "library/alpine", ""}]; !ok || len(store.overrides) != 1 {
		t.Fatalf("stored %+v, want library/alpine", store.overrides)
	}
	var resp overrideResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Name != "library/alpine" {
		t.Fatalf("response %+v", resp)
	}
	if want := (invalidateCall{tenantID: "t1", ecosystem: "docker", name: "library/alpine"}); len(invalidator.calls) != 1 || invalidator.calls[0] != want {
		t.Fatalf("Invalidate calls %+v, want %+v", invalidator.calls, want)
	}

	rec = doRequest(t, router, http.MethodPost, govPath, setOverrideRequest{Ecosystem: "docker", Name: "team/app", Decision: "block"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("set: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := store.overrides[[3]string{"docker", "team/app", ""}]; !ok {
		t.Fatalf("a qualified name was rewritten: %+v", store.overrides)
	}
}

// A Go module's override is stored, invalidated and echoed under the module's
// own spelling, whichever spelling the admin sent.
func TestGoOverridesAreCanonicalised(t *testing.T) {
	store := newFakeStore()
	invalidator := &fakeInvalidator{}
	router := newTestServer(store, invalidator)
	want := invalidateCall{tenantID: "t1", ecosystem: "go", name: "github.com/Azure/x"}

	rec := doRequest(t, router, http.MethodPost, govPath, setOverrideRequest{
		Ecosystem: "go", Name: "github.com/!azure/x", Version: "v1.0.0-!r!c1", Decision: "block",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("set: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := store.overrides[[3]string{"go", "github.com/Azure/x", "v1.0.0-RC1"}]; !ok || len(store.overrides) != 1 {
		t.Fatalf("stored %+v, want the module's own spelling", store.overrides)
	}
	var resp overrideResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Name != "github.com/Azure/x" || resp.Version != "v1.0.0-RC1" {
		t.Fatalf("response %+v", resp)
	}

	rec = doRequest(t, router, http.MethodPost, govPath+"/batch", batchRequest{Entries: []batchEntry{
		{Action: "set", Ecosystem: "go", Name: "github.com/!azure/x", Decision: "block"},
		{Action: "clear", Ecosystem: "go", Name: "github.com/!azure/x", Version: "v1.0.0-!r!c1"},
	}})
	if rec.Code != http.StatusOK {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	var batch struct {
		Data []batchResult `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)
	if len(batch.Data) != 2 || batch.Data[0].Name != "github.com/Azure/x" || batch.Data[1].Version != "v1.0.0-RC1" {
		t.Fatalf("batch results %+v", batch.Data)
	}
	if _, ok := store.overrides[[3]string{"go", "github.com/Azure/x", ""}]; !ok {
		t.Fatalf("batch stored %+v", store.overrides)
	}
	if _, ok := store.overrides[[3]string{"go", "github.com/Azure/x", "v1.0.0-RC1"}]; ok {
		t.Fatal("batch clear did not use the canonical spelling")
	}

	rec = doRequest(t, router, http.MethodDelete, govPath+"?ecosystem=go&name=github.com/!azure/x", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("clear: %d %s", rec.Code, rec.Body.String())
	}
	if len(store.overrides) != 0 {
		t.Fatalf("clear left %+v", store.overrides)
	}
	if len(invalidator.calls) != 4 {
		t.Fatalf("Invalidate called %d times, want 4", len(invalidator.calls))
	}
	for _, call := range invalidator.calls {
		if call != want {
			t.Errorf("Invalidate called with %+v, want %+v", call, want)
		}
	}
}

func TestSetOverrideHandler_NilInvalidatorIsSafe(t *testing.T) {
	router := newTestServer(newFakeStore(), nil)

	rec := doRequest(t, router, http.MethodPost, "/api/v1/tenants/t1/artifacts/governance", setOverrideRequest{
		Ecosystem: "npm",
		Name:      "left-pad",
		Decision:  "block",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 with a nil invalidator, got %d, body: %s", rec.Code, rec.Body.String())
	}
}

const govPath = "/api/v1/tenants/t1/artifacts/governance"

type listResp struct {
	Data []overrideResponse `json:"data"`
	Meta listMeta           `json:"meta"`
}

func seed(t *testing.T, store *fakeStore, names ...string) {
	t.Helper()
	for _, n := range names {
		_, _ = store.SetOverride(context.Background(), "t1", Override{Ecosystem: "npm", Name: n, Decision: policy.Block, SetBy: "u1", SetByName: "ada@example.com"})
	}
}

func TestList_NoParamsKeepsFullListAndAddsMeta(t *testing.T) {
	store := newFakeStore()
	seed(t, store, "a", "b", "c")
	rec := doRequest(t, newTestServer(store, nil), http.MethodGet, govPath, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp listResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Data) != 3 || resp.Meta.Total != 3 || resp.Meta.HasMore || !resp.Meta.Batch {
		t.Fatalf("unexpected: %+v", resp)
	}
	if store.lastFilter.Limit != 0 || store.lastFilter.Sort != SortSetAt || !store.lastFilter.Desc {
		t.Fatalf("no params must be unpaged set_at desc, got %+v", store.lastFilter)
	}
	d := resp.Data[0]
	if d.SetBy != "u1" || d.SetByID != "u1" || d.SetByName != "ada@example.com" {
		t.Fatalf("set_by fields: %+v", d)
	}
}

func TestList_ParsesFilters(t *testing.T) {
	store := newFakeStore()
	u := "0b6a3c3e-6f5a-4d2a-9d4c-1e2f3a4b5c6d"
	rec := doRequest(t, newTestServer(store, nil), http.MethodGet,
		govPath+"?decision=allow,block&ecosystem=npm&ecosystem=pypi,cargo&q=%20evil%20&set_by="+u+",automated&sort=name&dir=asc&limit=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	f := store.lastFilter
	if len(f.Decisions) != 2 || f.Decisions[0] != policy.Allow || f.Decisions[1] != policy.Block {
		t.Fatalf("decisions %+v", f.Decisions)
	}
	if strings.Join(f.Ecosystems, "|") != "npm|npm-published|pypi|pypi-published|cargo|cargo-published" {
		t.Fatalf("ecosystems %v", f.Ecosystems)
	}
	if f.Query != "evil" || strings.Join(f.SetBy, "|") != u+"|automated" || f.Sort != SortName || f.Desc || f.Limit != 1 {
		t.Fatalf("filter %+v", f)
	}
}

func TestList_OrderAliasAndCursorImpliesPaging(t *testing.T) {
	store := newFakeStore()
	rec := doRequest(t, newTestServer(store, nil), http.MethodGet, govPath+"?order=asc&cursor=abc", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if store.lastFilter.Desc || store.lastFilter.Limit != 50 || store.lastFilter.Cursor != "abc" {
		t.Fatalf("filter %+v", store.lastFilter)
	}
}

func TestList_LimitPagesAndTotalIsUnpaged(t *testing.T) {
	store := newFakeStore()
	seed(t, store, "a", "b", "c")
	rec := doRequest(t, newTestServer(store, nil), http.MethodGet, govPath+"?limit=1&decision=block", nil)
	var resp listResp
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Data) != 1 || resp.Meta.Total != 3 || !resp.Meta.HasMore || resp.Meta.NextCursor == "" {
		t.Fatalf("unexpected: %+v", resp)
	}
}

func TestList_Validation(t *testing.T) {
	for _, q := range []string{"decision=nope", "set_by=not-a-uuid", "sort=bogus", "dir=sideways", "hosted=maybe", "ecosystem=npm-published"} {
		rec := doRequest(t, newTestServer(newFakeStore(), nil), http.MethodGet, govPath+"?"+q, nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status %d, want 422", q, rec.Code)
		}
	}
	rec := doRequest(t, newTestServer(newFakeStore(), nil), http.MethodGet, govPath+"?cursor=bad", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad cursor: status %d, want 400", rec.Code)
	}
}

// A package published to a hosted registry is named by its ecosystem and
// hosted on every governance route, stored under the catalog's id for it, and
// never confused with the mirrors' package of the same name.
func TestHostedPackagesAreNamedByTheFlag(t *testing.T) {
	store := newFakeStore()
	st := &recordingAuditStore{}
	router := newTestServerAudit(store, nil, auditLogger(st))

	rec := doRequest(t, router, http.MethodPost, govPath, setOverrideRequest{Ecosystem: "npm", Hosted: true, Name: "widget", Decision: "block"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("set: status %d: %s", rec.Code, rec.Body.String())
	}
	var set overrideResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &set); err != nil || set.Ecosystem != "npm" || !set.Hosted {
		t.Fatalf("set response %+v (%v), want npm, hosted", set, err)
	}
	if _, ok := store.overrides[[3]string{"npm-published", "widget", ""}]; !ok {
		t.Fatalf("stored overrides %v, want npm-published/widget", store.overrides)
	}
	if md := st.events[0].Metadata; md["ecosystem"] != "npm" || md["hosted"] != true {
		t.Fatalf("audit metadata %v, want npm, hosted", md)
	}
	rec = doRequest(t, router, http.MethodPost, govPath, setOverrideRequest{Ecosystem: "npm", Name: "widget", Decision: "block"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("set mirror: status %d", rec.Code)
	}

	rec = doRequest(t, router, http.MethodGet, govPath, nil)
	var listed listResp
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed.Data) != 2 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	for _, o := range listed.Data {
		if o.Ecosystem != "npm" {
			t.Fatalf("listed %+v, want every row named npm", o)
		}
	}
	for query, want := range map[string]string{
		"?ecosystem=npm":              "npm|npm-published",
		"?ecosystem=npm&hosted=true":  "npm-published",
		"?ecosystem=npm&hosted=false": "npm",
	} {
		rec := doRequest(t, router, http.MethodGet, govPath+query, nil)
		if got := strings.Join(store.lastFilter.Ecosystems, "|"); rec.Code != http.StatusOK || got != want {
			t.Fatalf("%s: %d, filter ecosystems %q, want %q", query, rec.Code, got, want)
		}
	}

	rec = doRequest(t, router, http.MethodPost, govPath, setOverrideRequest{Ecosystem: "npm-published", Name: "widget", Decision: "block"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("set with the catalog id: status %d, want 422", rec.Code)
	}
	rec = doRequest(t, router, http.MethodDelete, govPath+"?ecosystem=npm-published&name=widget", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("clear with the catalog id: status %d, want 400", rec.Code)
	}

	rec = doRequest(t, router, http.MethodDelete, govPath+"?ecosystem=npm&hosted=true&name=widget", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("clear: status %d", rec.Code)
	}
	if _, ok := store.overrides[[3]string{"npm-published", "widget", ""}]; ok {
		t.Fatal("the hosted override should be cleared")
	}
	if _, ok := store.overrides[[3]string{"npm", "widget", ""}]; !ok {
		t.Fatal("the mirror's override should be kept")
	}

	rec = doRequest(t, router, http.MethodPost, govPath+"/batch", batchRequest{Entries: []batchEntry{
		{Action: "set", Ecosystem: "npm", Hosted: true, Name: "gadget", Decision: "block"},
		{Action: "clear", Ecosystem: "npm", Name: "widget"},
	}})
	var batch struct {
		Data []batchResult `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &batch); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	if r := batch.Data[0]; r.Ecosystem != "npm" || !r.Hosted || r.Override == nil || !r.Override.Hosted {
		t.Fatalf("batch set result %+v, want npm, hosted", r)
	}
	if r := batch.Data[1]; r.Ecosystem != "npm" || r.Hosted {
		t.Fatalf("batch clear result %+v, want npm, not hosted", r)
	}
	if _, ok := store.overrides[[3]string{"npm-published", "gadget", ""}]; !ok {
		t.Fatalf("stored overrides %v, want npm-published/gadget", store.overrides)
	}

	rec = doRequest(t, router, http.MethodPost, govPath+"/batch", batchRequest{Entries: []batchEntry{
		{Action: "set", Ecosystem: "npm-published", Name: "gadget", Decision: "block"},
	}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "entries[0].ecosystem") {
		t.Fatalf("batch with the catalog id: %d %s, want 422 on entries[0].ecosystem", rec.Code, rec.Body.String())
	}
}

func auditLogger(st *recordingAuditStore) *audit.Logger {
	return audit.NewLogger(slog.New(slog.DiscardHandler), st)
}

func TestClear_ReasonQueryAndBodyAreAudited(t *testing.T) {
	st := &recordingAuditStore{}
	router := newTestServerAudit(newFakeStore(), nil, auditLogger(st))

	rec := doRequest(t, router, http.MethodDelete, govPath+"?ecosystem=npm&name=a&reason=false+positive", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	rec = doRequest(t, router, http.MethodDelete, govPath+"?ecosystem=npm&name=b", map[string]string{"reason": "from body"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	rec = doRequest(t, router, http.MethodDelete, govPath+"?ecosystem=npm&name=c", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	if len(st.events) != 3 || st.events[0].Metadata["reason"] != "false positive" || st.events[1].Metadata["reason"] != "from body" || st.events[2].Metadata["reason"] != nil {
		t.Fatalf("events %+v", st.events)
	}
	if st.events[0].Action != "artifact.governance_clear" {
		t.Fatalf("action %q", st.events[0].Action)
	}
}

func TestSet_ReplacingAnOverrideRecordsChanges(t *testing.T) {
	st := &recordingAuditStore{}
	router := newTestServerAudit(newFakeStore(), nil, auditLogger(st))
	for _, reason := range []string{"first", "second"} {
		rec := doRequest(t, router, http.MethodPost, govPath, setOverrideRequest{Ecosystem: "npm", Name: "a", Decision: "block", Reason: reason})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
	}
	if len(st.events) != 2 {
		t.Fatalf("events %+v", st.events)
	}
	if _, ok := st.events[0].Metadata[audit.MetaChanges]; ok {
		t.Errorf("first set has changes: %v", st.events[0].Metadata)
	}
	b, _ := json.Marshal(st.events[1].Metadata[audit.MetaChanges])
	if want := `{"reason":{"new":"second","old":"first"}}`; string(b) != want {
		t.Errorf("changes = %s, want %s", b, want)
	}
}

func TestClear_ReasonTooLong(t *testing.T) {
	rec := doRequest(t, newTestServer(newFakeStore(), nil), http.MethodDelete,
		govPath+"?ecosystem=npm&name=a&reason="+strings.Repeat("x", 1001), nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestBatch_AppliesAllAndAuditsEach(t *testing.T) {
	store := newFakeStore()
	seed(t, store, "a", "b")
	inv := &fakeInvalidator{}
	st := &recordingAuditStore{}
	router := newTestServerAudit(store, inv, auditLogger(st))
	rec := doRequest(t, router, http.MethodPost, govPath+"/batch", batchRequest{Entries: []batchEntry{
		{Action: "clear", Ecosystem: "npm", Name: "a", Reason: "ok"},
		{Action: "set", Ecosystem: "npm", Name: "b", Decision: "block", Reason: "worse"},
	}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data []batchResult `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Data) != 2 || resp.Data[0].Status != "applied" || resp.Data[1].Override == nil || resp.Data[1].Override.Decision != "block" {
		t.Fatalf("results %+v", resp.Data)
	}
	if _, ok := store.overrides[[3]string{"npm", "a", ""}]; ok {
		t.Fatal("a should be cleared")
	}
	if len(inv.calls) != 2 || len(st.events) != 2 {
		t.Fatalf("invalidations %d, audit %d, want 2 each", len(inv.calls), len(st.events))
	}
	if st.events[0].Action != "artifact.governance_clear" || st.events[0].Metadata["reason"] != "ok" || st.events[1].Action != "artifact.block" || st.events[1].Metadata["reason"] != "worse" {
		t.Fatalf("events %+v", st.events)
	}
}

func TestBatch_InvalidEntryAppliesNothingAndListsFaults(t *testing.T) {
	store := newFakeStore()
	st := &recordingAuditStore{}
	router := newTestServerAudit(store, nil, auditLogger(st))
	rec := doRequest(t, router, http.MethodPost, govPath+"/batch", batchRequest{Entries: []batchEntry{
		{Action: "set", Ecosystem: "npm", Name: "ok", Decision: "block"},
		{Action: "set", Ecosystem: "npm", Name: "bad", Decision: "nope"},
		{Action: "wat", Ecosystem: "", Name: "x"},
	}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Error struct {
			Details []struct{ Field string } `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	var fields []string
	for _, d := range env.Error.Details {
		fields = append(fields, d.Field)
	}
	if strings.Join(fields, ",") != "entries[1].decision,entries[2].ecosystem,entries[2].action" {
		t.Fatalf("fields %v", fields)
	}
	if store.batchCalls != 0 || len(st.events) != 0 {
		t.Fatalf("nothing may be applied: calls %d, events %d", store.batchCalls, len(st.events))
	}
}

func TestBatch_StoreFailureIsAllOrNothing500(t *testing.T) {
	store := newFakeStore()
	store.failBatch = true
	inv := &fakeInvalidator{}
	st := &recordingAuditStore{}
	rec := doRequest(t, newTestServerAudit(store, inv, auditLogger(st)), http.MethodPost, govPath+"/batch",
		batchRequest{Entries: []batchEntry{{Action: "clear", Ecosystem: "npm", Name: "a"}}})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	if len(inv.calls) != 0 || len(st.events) != 0 {
		t.Fatal("no invalidation or audit on failure")
	}
}

func TestBatch_Limits(t *testing.T) {
	router := newTestServer(newFakeStore(), nil)
	if rec := doRequest(t, router, http.MethodPost, govPath+"/batch", batchRequest{}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty: %d", rec.Code)
	}
	many := make([]batchEntry, maxBatchEntries+1)
	if rec := doRequest(t, router, http.MethodPost, govPath+"/batch", batchRequest{Entries: many}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("too many: %d", rec.Code)
	}
}

func TestBatch_RequiresWritePermission(t *testing.T) {
	rbacStore := rbactest.NewStore()
	deps := api.Deps{
		Gateway: cache.New(storagetest.Shared{Store: memstore.New()}),
		Tokens: &fakeTokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
		},
		PermissionResolver:   api.NewPermissionResolver(rbacStore, nil),
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(engine *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			RegisterAdminRoutes(admin, newFakeStore(), nil, nil, nil)
		},
	}
	router := api.NewRouter(deps)
	rec := doRequest(t, router, http.MethodPost, govPath+"/batch", batchRequest{Entries: []batchEntry{{Action: "clear", Ecosystem: "npm", Name: "a"}}})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("reader batch: %d, want 403", rec.Code)
	}
}
