package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// fakeEverHostedStore is an in-memory reservations.EverHostedStore.
type fakeEverHostedStore struct {
	mu   sync.Mutex
	rows map[[3]string]reservations.EverHosted
	err  error
}

func newFakeEverHostedStore() *fakeEverHostedStore {
	return &fakeEverHostedStore{rows: map[[3]string]reservations.EverHosted{}}
}

func (f *fakeEverHostedStore) RecordPublish(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (reservations.EverHosted, bool, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.EverHosted{}, false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	k := [3]string{tenantID, string(ecosystem), key}
	if rec, ok := f.rows[k]; ok {
		return rec, false, nil
	}
	rec := reservations.EverHosted{TenantID: tenantID, Ecosystem: ecosystem, Name: key, FirstRegistryID: registryID, FirstPublishedAt: time.Now()}
	f.rows[k] = rec
	return rec, true, nil
}

func (f *fakeEverHostedStore) Has(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	key, err := reservations.NameKey(ecosystem, name)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return false, f.err
	}
	if err != nil {
		return false, nil
	}
	_, ok := f.rows[[3]string{tenantID, string(ecosystem), key}]
	return ok, nil
}

func (f *fakeEverHostedStore) List(_ context.Context, tenantID string, filter reservations.EverHostedFilter) (reservations.EverHostedPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return reservations.EverHostedPage{}, f.err
	}
	if filter.Cursor == "bad" {
		return reservations.EverHostedPage{}, pagination.ErrInvalidCursor
	}
	var recs []reservations.EverHosted
	for _, r := range f.rows {
		if r.TenantID == tenantID && (filter.Ecosystem == "" || r.Ecosystem == filter.Ecosystem) {
			recs = append(recs, r)
		}
	}
	sort.Slice(recs, func(i, j int) bool {
		return string(recs[i].Ecosystem)+"\x00"+recs[i].Name < string(recs[j].Ecosystem)+"\x00"+recs[j].Name
	})
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	page := reservations.EverHostedPage{Records: recs}
	if len(recs) > limit {
		page.Records, page.HasMore, page.NextCursor = recs[:limit], true, "next"
	}
	return page, nil
}

func (f *fakeEverHostedStore) Remove(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.EverHosted, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.EverHosted{}, reservations.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	k := [3]string{tenantID, string(ecosystem), key}
	rec, ok := f.rows[k]
	if !ok {
		return reservations.EverHosted{}, reservations.ErrNotFound
	}
	delete(f.rows, k)
	return rec, nil
}

var _ reservations.EverHostedStore = (*fakeEverHostedStore)(nil)

type fakePurgeCheck struct {
	purged bool
	err    error
	calls  int
}

func (f *fakePurgeCheck) AllVersionsPurged(context.Context, string, ecosystem.Ecosystem, string) (bool, error) {
	f.calls++
	return f.purged, f.err
}

type recordingDenyInvalidator struct{ calls [][2]string }

func (r *recordingDenyInvalidator) Invalidate(tenantID string, ecosystem ecosystem.Ecosystem) {
	r.calls = append(r.calls, [2]string{tenantID, string(ecosystem)})
}

func everHostedPath(tenant string) string { return "/api/v1/tenants/" + tenant + "/ever-hosted" }

func (e *registryEnv) seedEverHosted(t *testing.T, tenant string, eco ecosystem.Ecosystem, name string) {
	t.Helper()
	if _, _, err := e.eh.RecordPublish(context.Background(), tenant, eco, name, "reg-1"); err != nil {
		t.Fatalf("seed %s: %v", name, err)
	}
}

func TestEverHosted_List(t *testing.T) {
	e := newRegistryEnv(t)
	e.seedEverHosted(t, "t1", "npm", "@acme/web")
	e.seedEverHosted(t, "t1", "pypi", "Friendly_Bard")
	e.seedEverHosted(t, "t1", "maven", "com.acme:billing")
	e.seedEverHosted(t, "t2", "npm", "t2-only")

	rec := e.do(http.MethodGet, everHostedPath("t1"), "tok-admin", nil)
	var body struct {
		Data []reservations.EverHosted `json:"data"`
		Meta paginationMeta            `json:"meta"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || len(body.Data) != 3 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	got := map[string]bool{}
	for _, r := range body.Data {
		got[string(r.Ecosystem)+"/"+r.Name] = true
		if r.TenantID != "t1" {
			t.Errorf("another tenant's row: %+v", r)
		}
	}
	for _, want := range []string{"npm/@acme/web", "pypi/friendly-bard", "maven/com.acme:billing"} {
		if !got[want] {
			t.Errorf("missing %s in %v", want, got)
		}
	}

	rec = e.do(http.MethodGet, everHostedPath("t1")+"?ecosystem=pypi", "tok-admin", nil)
	body.Data = nil
	if json.Unmarshal(rec.Body.Bytes(), &body) != nil || len(body.Data) != 1 {
		t.Fatalf("filtered list: %s", rec.Body.String())
	}
	rec = e.do(http.MethodGet, everHostedPath("t1")+"?limit=2", "tok-admin", nil)
	body.Data = nil
	if json.Unmarshal(rec.Body.Bytes(), &body) != nil || len(body.Data) != 2 || !body.Meta.HasMore || body.Meta.NextCursor == "" {
		t.Fatalf("paged list: %s", rec.Body.String())
	}

	// An empty tenant lists an empty array, not null.
	rec = e.do(http.MethodGet, everHostedPath("t1")+"?ecosystem=cargo", "tok-admin", nil)
	if !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Fatalf("empty list: %s", rec.Body.String())
	}
	if rec := e.do(http.MethodGet, everHostedPath("t1")+"?ecosystem=nope", "tok-admin", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown ecosystem: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, everHostedPath("t1")+"?cursor=bad", "tok-admin", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad cursor: %d", rec.Code)
	}
}

func TestEverHosted_Authz(t *testing.T) {
	e := newRegistryEnv(t)
	e.seedEverHosted(t, "t1", "npm", "left-pad")

	for _, tok := range []string{"tok-publisher", "tok-reader", "tok-auditor", "tok-security_manager", "tok-purge-only"} {
		if rec := e.do(http.MethodGet, everHostedPath("t1"), tok, nil); rec.Code != http.StatusForbidden {
			t.Errorf("list as %s: %d, want 403", tok, rec.Code)
		}
		if rec := e.do(http.MethodDelete, everHostedPath("t1")+"?ecosystem=npm&name=left-pad&confirm=true", tok, nil); rec.Code != http.StatusForbidden {
			t.Errorf("release as %s: %d, want 403", tok, rec.Code)
		}
	}
	if rec := e.do(http.MethodGet, everHostedPath("t1"), "tok-admin-no-purge", nil); rec.Code != http.StatusOK {
		t.Fatalf("a role with registry admin: %d", rec.Code)
	}
	if ok, _ := e.eh.Has(context.Background(), "t1", "npm", "left-pad"); !ok {
		t.Fatalf("a denied release removed the record")
	}
}

func TestEverHosted_TenantIsolation(t *testing.T) {
	e := newRegistryEnv(t)
	e.seedEverHosted(t, "t1", "npm", "left-pad")

	if rec := e.do(http.MethodGet, everHostedPath("t1"), "tok-admin-t2", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("list another tenant's: %d", rec.Code)
	}
	if rec := e.do(http.MethodDelete, everHostedPath("t1")+"?ecosystem=npm&name=left-pad&confirm=true", "tok-admin-t2", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("release in another tenant's path: %d", rec.Code)
	}
	// In its own tenant, t2 neither sees nor can release t1's name.
	rec := e.do(http.MethodGet, everHostedPath("t2"), "tok-admin-t2", nil)
	if strings.Contains(rec.Body.String(), "left-pad") {
		t.Fatalf("t1's name listed for t2: %s", rec.Body.String())
	}
	if rec := e.do(http.MethodDelete, everHostedPath("t2")+"?ecosystem=npm&name=left-pad&confirm=true", "tok-admin-t2", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("release of a name only t1 hosted: %d", rec.Code)
	}
	if ok, _ := e.eh.Has(context.Background(), "t1", "npm", "left-pad"); !ok {
		t.Fatalf("t1's record was removed")
	}
}

func TestEverHosted_ReleaseGuard(t *testing.T) {
	e := newRegistryEnv(t)
	release := func(query string) *httptest.ResponseRecorder {
		return e.do(http.MethodDelete, everHostedPath("t1")+"?"+query, "tok-admin", nil)
	}
	has := func(eco ecosystem.Ecosystem, name string) bool {
		ok, _ := e.eh.Has(context.Background(), "t1", eco, name)
		return ok
	}

	// Versions may remain and no confirmation: refused, nothing changes.
	e.seedEverHosted(t, "t1", "npm", "@acme/web")
	rec := release("ecosystem=npm&name=%40acme%2Fweb")
	if rec.Code != http.StatusConflict || !has("npm", "@acme/web") || len(e.deny.calls) != 0 {
		t.Fatalf("unconfirmed release: %d %s", rec.Code, rec.Body.String())
	}
	if rec := release("ecosystem=npm&name=%40acme%2Fweb&confirm=false"); rec.Code != http.StatusConflict {
		t.Fatalf("confirm=false: %d", rec.Code)
	}

	// Explicit confirmation releases it, audited, and drops cached decisions.
	rec = release("ecosystem=npm&name=%40ACME%2Fweb&confirm=true")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || has("npm", "@acme/web") {
		t.Fatalf("confirmed release: %d %s", rec.Code, rec.Body.String())
	}
	if len(e.deny.calls) != 1 || e.deny.calls[0] != [2]string{"t1", "npm"} {
		t.Fatalf("deny cache invalidations = %v", e.deny.calls)
	}
	last := e.audit.events[len(e.audit.events)-1]
	if last.Action != audit.ActionEverHostedRelease || last.Actor != "u-admin" || last.TenantID != "t1" ||
		!strings.Contains(last.Detail, `name="@acme/web"`) || !strings.Contains(last.Detail, "confirmed=true") ||
		!strings.Contains(last.Detail, "all_versions_purged=false") {
		t.Fatalf("audit event = %+v", last)
	}

	// With every version purged no confirmation is needed.
	e.seedEverHosted(t, "t1", "pypi", "requests")
	e.purge.purged = true
	rec = release("ecosystem=pypi&name=Requests")
	if rec.Code != http.StatusNoContent || has("pypi", "requests") {
		t.Fatalf("release of a fully purged name: %d %s", rec.Code, rec.Body.String())
	}
	last = e.audit.events[len(e.audit.events)-1]
	if !strings.Contains(last.Detail, "all_versions_purged=true") || !strings.Contains(last.Detail, "confirmed=false") {
		t.Fatalf("audit event = %+v", last)
	}

	// Releasing is allowed during a license lapse.
	e.purge.purged = false
	e.ent.licensed = false
	e.seedEverHosted(t, "t1", "cargo", "serde")
	if rec := release("ecosystem=cargo&name=serde&confirm=true"); rec.Code != http.StatusNoContent {
		t.Fatalf("release while lapsed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestEverHosted_ReleaseErrors(t *testing.T) {
	e := newRegistryEnv(t)
	e.seedEverHosted(t, "t1", "maven", "com.acme:billing")

	for _, tc := range []struct {
		name, query string
		want        int
	}{
		{"no ecosystem", "name=x&confirm=true", http.StatusUnprocessableEntity},
		{"unknown ecosystem", "ecosystem=nope&name=x&confirm=true", http.StatusUnprocessableEntity},
		{"no name", "ecosystem=npm&confirm=true", http.StatusUnprocessableEntity},
		{"maven name without artifact", "ecosystem=maven&name=com.acme&confirm=true", http.StatusUnprocessableEntity},
		{"confirm not a boolean", "ecosystem=maven&name=com.acme:billing&confirm=maybe", http.StatusUnprocessableEntity},
		{"not recorded", "ecosystem=npm&name=nothing&confirm=true", http.StatusNotFound},
		{"sibling maven artifact", "ecosystem=maven&name=com.acme:other&confirm=true", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.do(http.MethodDelete, everHostedPath("t1")+"?"+tc.query, "tok-admin", nil)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
			var env ErrorEnvelope
			if json.Unmarshal(rec.Body.Bytes(), &env) != nil || env.Error.Code == "" {
				t.Fatalf("not the shared error envelope: %s", rec.Body.String())
			}
		})
	}
	if ok, _ := e.eh.Has(context.Background(), "t1", "maven", "com.acme:billing"); !ok {
		t.Fatalf("a failed release removed the record")
	}
	if len(e.audit.events) != 0 {
		t.Fatalf("failed releases were audited: %v", e.auditActions())
	}

	// Store and purge-check failures are 500s that leak nothing.
	e.purge.err = context.DeadlineExceeded
	rec := e.do(http.MethodDelete, everHostedPath("t1")+"?ecosystem=maven&name=com.acme:billing&confirm=true", "tok-admin", nil)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "deadline") {
		t.Fatalf("purge check failure: %d %s", rec.Code, rec.Body.String())
	}
	e.purge.err = nil
	e.eh.err = context.Canceled
	if rec := e.do(http.MethodGet, everHostedPath("t1"), "tok-admin", nil); rec.Code != http.StatusInternalServerError {
		t.Fatalf("list store failure: %d", rec.Code)
	}
}

// Without a purge check wired (no version store exists yet) a release always
// needs the confirmation.
func TestEverHosted_NoPurgeCheckNeedsConfirmation(t *testing.T) {
	e := newRegistryEnv(t, func(d *Deps) { d.EverHostedPurgeCheck = nil })
	e.seedEverHosted(t, "t1", "npm", "left-pad")
	if rec := e.do(http.MethodDelete, everHostedPath("t1")+"?ecosystem=npm&name=left-pad", "tok-admin", nil); rec.Code != http.StatusConflict {
		t.Fatalf("release without confirmation or purge check: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodDelete, everHostedPath("t1")+"?ecosystem=npm&name=left-pad&confirm=true", "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("confirmed release: %d", rec.Code)
	}
}

// Adding or removing a reservation tells the deny cache, for every tenant.
func TestReservations_InvalidateDenyCache(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	r := e.mustReserve(t, "t1", "tok-admin", reg.ID, "@acme")
	e.do(http.MethodDelete, resPath("t1", reg.ID)+"/"+r.ID, "tok-admin", nil)
	want := [][2]string{{"", "npm"}, {"", "npm"}}
	if len(e.deny.calls) != 2 || e.deny.calls[0] != want[0] || e.deny.calls[1] != want[1] {
		t.Fatalf("deny cache invalidations = %v, want %v", e.deny.calls, want)
	}
	// A refused add does not.
	e.deny.calls = nil
	e.do(http.MethodPost, resPath("t1", reg.ID), "tok-admin", map[string]any{"pattern": "@@bad"})
	if len(e.deny.calls) != 0 {
		t.Fatalf("a refused reservation invalidated the cache: %v", e.deny.calls)
	}
}
