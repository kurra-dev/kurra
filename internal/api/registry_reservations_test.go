package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeReservationStore is an in-memory reservations.Store with the real
// store's tenant scoping and organisation-wide overlap rule.
type fakeReservationStore struct {
	mu     sync.Mutex
	regs   registries.Store
	orgOf  map[string]string
	rows   []reservations.Reservation
	nextID int
}

func newFakeReservationStore(regs registries.Store, orgOf map[string]string) *fakeReservationStore {
	return &fakeReservationStore{regs: regs, orgOf: orgOf}
}

func (f *fakeReservationStore) Add(ctx context.Context, tenantID, registryID, pattern, createdBy string) (reservations.Reservation, error) {
	return f.add(ctx, tenantID, registryID, pattern, createdBy, false)
}

func (f *fakeReservationStore) AddForTenant(ctx context.Context, tenantID, registryID, pattern, createdBy string) (reservations.Reservation, error) {
	return f.add(ctx, tenantID, registryID, pattern, createdBy, true)
}

func (f *fakeReservationStore) add(ctx context.Context, tenantID, registryID, pattern, createdBy string, tenantOnly bool) (reservations.Reservation, error) {
	reg, err := f.regs.GetAny(ctx, tenantID, registryID)
	if err != nil {
		return reservations.Reservation{}, reservations.ErrNotFound
	}
	if reg.Kind != registries.KindHosted {
		return reservations.Reservation{}, reservations.ErrNotHosted
	}
	if reg.State != registries.StateActive {
		return reservations.Reservation{}, reservations.ErrRegistryInactive
	}
	normalized, err := reservations.NormalizePattern(reg.Ecosystem, pattern)
	if err != nil {
		return reservations.Reservation{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	org := f.orgOf[tenantID]
	for _, e := range f.rows {
		if e.TenantOnly && e.TenantID != tenantID {
			continue
		}
		if e.OrganizationID == org && e.Ecosystem == reg.Ecosystem &&
			reservations.Overlaps(reg.Ecosystem, normalized, e.NormalizedPattern) {
			return reservations.Reservation{}, &reservations.ConflictError{With: e}
		}
	}
	f.nextID++
	r := reservations.Reservation{
		ID: fmt.Sprintf("res-%d", f.nextID), RegistryID: registryID, TenantID: tenantID, OrganizationID: org,
		Ecosystem: reg.Ecosystem, Pattern: pattern, NormalizedPattern: normalized, CreatedBy: createdBy,
		CreatedAt: time.Now(), TenantOnly: tenantOnly,
	}
	f.rows = append(f.rows, r)
	return r, nil
}

func (f *fakeReservationStore) List(ctx context.Context, tenantID, registryID string) ([]reservations.Reservation, error) {
	if _, err := f.regs.GetAny(ctx, tenantID, registryID); err != nil {
		return nil, reservations.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []reservations.Reservation{}
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.RegistryID == registryID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeReservationStore) Remove(_ context.Context, tenantID, registryID, id string) (reservations.Reservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.rows {
		if r.ID == id && r.TenantID == tenantID && r.RegistryID == registryID {
			f.rows = append(f.rows[:i], f.rows[i+1:]...)
			return r, nil
		}
	}
	return reservations.Reservation{}, reservations.ErrNotFound
}

func (f *fakeReservationStore) ListForOrgOf(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem) ([]reservations.Reservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []reservations.Reservation
	for _, r := range f.rows {
		if r.OrganizationID == f.orgOf[tenantID] && r.Ecosystem == ecosystem && (!r.TenantOnly || r.TenantID == tenantID) {
			out = append(out, r)
		}
	}
	return out, nil
}

var _ reservations.Store = (*fakeReservationStore)(nil)

func hostedBody(ecosystem, slug string) map[string]any {
	return map[string]any{"ecosystem": ecosystem, "kind": "hosted", "slug": slug}
}

func resPath(tenant, registryID string) string {
	return "/api/v1/tenants/" + tenant + "/registries/" + registryID + "/reservations"
}

func (e *registryEnv) mustReserve(t *testing.T, tenant, token, registryID, pattern string) reservations.Reservation {
	t.Helper()
	rec := e.do(http.MethodPost, resPath(tenant, registryID), token, map[string]any{"pattern": pattern})
	if rec.Code != http.StatusCreated {
		t.Fatalf("reserve %q: %d %s", pattern, rec.Code, rec.Body.String())
	}
	var r reservations.Reservation
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return r
}

func TestReservations_AddListRemoveAndAudit(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	if reg.StrictMode == nil || !*reg.StrictMode {
		t.Fatalf("a new hosted registry must have strict mode on, got %v", reg.StrictMode)
	}

	r := e.mustReserve(t, "t1", "tok-admin", reg.ID, "@Acme")
	if r.RegistryID != reg.ID || r.TenantID != "t1" || r.Ecosystem != "npm" || r.Pattern != "@Acme" ||
		r.NormalizedPattern != "@acme" || r.CreatedBy != "u-admin" || r.ID == "" {
		t.Fatalf("reservation = %+v", r)
	}

	rec := e.do(http.MethodGet, resPath("t1", reg.ID), "tok-admin", nil)
	var list struct {
		Data       []reservations.Reservation `json:"data"`
		StrictMode bool                       `json:"strict_mode"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Data) != 1 || !list.StrictMode {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "organization_id") {
		t.Fatalf("the organization id must not be in the response: %s", rec.Body.String())
	}

	if rec := e.do(http.MethodDelete, resPath("t1", reg.ID)+"/"+r.ID, "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodDelete, resPath("t1", reg.ID)+"/"+r.ID, "tok-admin", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("remove again: %d", rec.Code)
	}
	rec = e.do(http.MethodGet, resPath("t1", reg.ID), "tok-admin", nil)
	list.Data = nil
	if _ = json.Unmarshal(rec.Body.Bytes(), &list); len(list.Data) != 0 {
		t.Fatalf("list after remove: %s", rec.Body.String())
	}

	want := []string{audit.ActionRegistryCreate, audit.ActionReservationAdd, audit.ActionReservationRemove}
	if got := e.auditActions(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("audit actions = %v, want %v", got, want)
	}
	detail := e.audit.events[1].Detail
	if !strings.Contains(detail, "reservation_id="+r.ID) || !strings.Contains(detail, `pattern="@acme"`) ||
		e.audit.events[1].Actor != "u-admin" || e.audit.events[1].TenantID != "t1" {
		t.Fatalf("add audit event = %+v", e.audit.events[1])
	}
}

func TestReservations_Authz(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	seed := e.mustReserve(t, "t1", "tok-admin", reg.ID, "@seed")

	for _, tok := range []string{"tok-publisher", "tok-reader", "tok-auditor", "tok-security_manager", "tok-purge-only"} {
		t.Run(tok, func(t *testing.T) {
			for _, w := range []struct {
				method, path string
				body         any
			}{
				{http.MethodGet, resPath("t1", reg.ID), nil},
				{http.MethodPost, resPath("t1", reg.ID), map[string]any{"pattern": "@" + strings.TrimPrefix(tok, "tok-")}},
				{http.MethodDelete, resPath("t1", reg.ID) + "/" + seed.ID, nil},
			} {
				if rec := e.do(w.method, w.path, tok, w.body); rec.Code != http.StatusForbidden {
					t.Errorf("%s %s as %s: %d, want 403", w.method, w.path, tok, rec.Code)
				}
			}
		})
	}
	if rec := e.do(http.MethodGet, resPath("t1", reg.ID), "tok-admin-no-purge", nil); rec.Code != http.StatusOK {
		t.Fatalf("a role with registry admin: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, resPath("t1", reg.ID), "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", rec.Code)
	}
	if len(e.rs.rows) != 1 {
		t.Fatalf("a denied request changed the reservations: %+v", e.rs.rows)
	}
}

func TestReservations_TenantIsolation(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	r := e.mustReserve(t, "t1", "tok-admin", reg.ID, "@acme")

	// t2's admin may not act in t1's path at all.
	for _, w := range []struct{ method, path string }{
		{http.MethodGet, resPath("t1", reg.ID)},
		{http.MethodPost, resPath("t1", reg.ID)},
		{http.MethodDelete, resPath("t1", reg.ID) + "/" + r.ID},
	} {
		if rec := e.do(w.method, w.path, "tok-admin-t2", map[string]any{"pattern": "@x"}); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as t2: %d, want 403", w.method, w.path, rec.Code)
		}
	}
	// In its own tenant's path, t1's registry and reservation do not exist.
	for _, w := range []struct{ method, path string }{
		{http.MethodGet, resPath("t2", reg.ID)},
		{http.MethodPost, resPath("t2", reg.ID)},
		{http.MethodDelete, resPath("t2", reg.ID) + "/" + r.ID},
	} {
		if rec := e.do(w.method, w.path, "tok-admin-t2", map[string]any{"pattern": "@x"}); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s as t2: %d, want 404", w.method, w.path, rec.Code)
		}
	}
	// Under the wrong registry, t1's own reservation is not found either.
	other := e.mustCreate(t, hostedBody("npm", "other"))
	if rec := e.do(http.MethodDelete, resPath("t1", other.ID)+"/"+r.ID, "tok-admin", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("delete under another registry: %d", rec.Code)
	}
	if len(e.rs.rows) != 1 {
		t.Fatalf("reservations changed: %+v", e.rs.rows)
	}
}

// withOrgOwner makes userID an owner of org, so its reservations are
// organization-wide.
func withOrgOwner(userID, org string) func(*Deps) {
	return func(d *Deps) {
		om := newFakeOrgMemberships()
		om.m[userID+"/"+org] = tenancy.OrgRoleOwner
		d.PermissionResolver = NewPermissionResolver(rbactest.NewStore(), nil, WithOrgMemberships(om))
	}
}

func TestReservations_OverlapAndOrganisationIsolation(t *testing.T) {
	e := newRegistryEnv(t, withOrgOwner("u-admin", "o1"))
	t1a := e.mustCreate(t, hostedBody("maven", "a"))
	t1b := e.mustCreate(t, hostedBody("maven", "b"))
	first := e.mustReserve(t, "t1", "tok-admin", t1a.ID, "com.acme")
	if first.TenantOnly {
		t.Fatal("an organization owner's reservation is tenant-only")
	}

	// Same tenant, another registry: the conflict names what it overlaps.
	rec := e.do(http.MethodPost, resPath("t1", t1b.ID), "tok-admin", map[string]any{"pattern": "com.acme.billing"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("overlap: %d %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{first.ID, t1a.ID, "com.acme"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("same-tenant conflict does not name %q: %s", want, rec.Body.String())
		}
	}
	// A sibling groupId is not an overlap.
	e.mustReserve(t, "t1", "tok-admin", t1b.ID, "com.acmecorp")

	// Another tenant of the same organization conflicts too, but is told
	// nothing about whose reservation it is.
	t2reg := e.createFor(t, "t2", "tok-admin-t2", hostedBody("maven", "c"))
	rec = e.do(http.MethodPost, resPath("t2", t2reg.ID), "tok-admin-t2", map[string]any{"pattern": "com.acme"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("cross-tenant overlap: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "organization-wide reservation") {
		t.Errorf("cross-tenant conflict does not say it is organization-wide: %s", rec.Body.String())
	}
	for _, leak := range []string{first.ID, t1a.ID, "t1", "com.acme\"", "another tenant"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("cross-tenant conflict leaks %q: %s", leak, rec.Body.String())
		}
	}

	// A different organization is unaffected and sees nothing of it.
	o2reg := e.createFor(t, "t3", "tok-admin-o2", hostedBody("maven", "d"))
	e.mustReserve(t, "t3", "tok-admin-o2", o2reg.ID, "com.acme")
	rec = e.do(http.MethodGet, resPath("t3", o2reg.ID), "tok-admin-o2", nil)
	if strings.Contains(rec.Body.String(), first.ID) {
		t.Fatalf("another organization's reservation listed: %s", rec.Body.String())
	}
}

// A tenant admin without organization authority reserves for its own tenant
// only: a sibling tenant of the organization can reserve the same names, and
// its mirrors are not refused them.
func TestReservations_TenantAdminReservesForItsOwnTenantOnly(t *testing.T) {
	e := newRegistryEnv(t)
	t1reg := e.mustCreate(t, hostedBody("go", "a"))
	r := e.mustReserve(t, "t1", "tok-admin", t1reg.ID, "github.com")
	if !r.TenantOnly {
		t.Fatalf("a tenant admin's reservation binds the whole organization: %+v", r)
	}
	denied, err := e.rs.ListForOrgOf(t.Context(), "t2", "go")
	if err != nil || len(denied) != 0 {
		t.Fatalf("t2's mirrors are bound by t1's tenant-only reservation: %v %v", denied, err)
	}
	t2reg := e.createFor(t, "t2", "tok-admin-t2", hostedBody("go", "c"))
	e.mustReserve(t, "t2", "tok-admin-t2", t2reg.ID, "github.com")
}

// createFor creates a registry in an arbitrary tenant.
func (e *registryEnv) createFor(t *testing.T, tenant, token string, body map[string]any) registries.Registry {
	t.Helper()
	rec := e.do(http.MethodPost, "/api/v1/tenants/"+tenant+"/registries", token, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create in %s: %d %s", tenant, rec.Code, rec.Body.String())
	}
	var r registries.Registry
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return r
}

func TestReservations_Validation(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("maven", "internal"))
	mirror := e.mustCreate(t, mirrorBody("npmjs"))

	for _, tc := range []struct {
		name, path string
		body       any
		want       int
	}{
		{"malformed body", resPath("t1", reg.ID), "{", http.StatusBadRequest},
		{"empty pattern", resPath("t1", reg.ID), map[string]any{"pattern": ""}, http.StatusUnprocessableEntity},
		{"missing pattern", resPath("t1", reg.ID), map[string]any{}, http.StatusUnprocessableEntity},
		{"invalid for the ecosystem", resPath("t1", reg.ID), map[string]any{"pattern": "com..acme"}, http.StatusUnprocessableEntity},
		{"glob in a groupId", resPath("t1", reg.ID), map[string]any{"pattern": "com.acme.*"}, http.StatusUnprocessableEntity},
		{"too long", resPath("t1", reg.ID), map[string]any{"pattern": strings.Repeat("a", 300)}, http.StatusUnprocessableEntity},
		{"mirror registry", resPath("t1", mirror.ID), map[string]any{"pattern": "@acme"}, http.StatusUnprocessableEntity},
		{"unknown registry", resPath("t1", "nope"), map[string]any{"pattern": "com.acme"}, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.do(http.MethodPost, tc.path, "tok-admin", tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
			var env ErrorEnvelope
			if json.Unmarshal(rec.Body.Bytes(), &env) != nil || env.Error.Code == "" {
				t.Fatalf("not the shared error envelope: %s", rec.Body.String())
			}
		})
	}
	if rec := e.do(http.MethodGet, resPath("t1", mirror.ID), "tok-admin", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("list on a mirror: %d", rec.Code)
	}
	if len(e.rs.rows) != 0 {
		t.Fatalf("invalid requests created reservations: %+v", e.rs.rows)
	}
}

func TestReservations_RemovedRegistryAndLicense(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	r := e.mustReserve(t, "t1", "tok-admin", reg.ID, "@acme")

	// A lapsed license blocks adding, but not reading or releasing a name.
	e.ent.licensed = false
	rec := e.do(http.MethodPost, resPath("t1", reg.ID), "tok-admin", map[string]any{"pattern": "@other"})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), CodeQuotaExceeded) {
		t.Fatalf("add while lapsed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodGet, resPath("t1", reg.ID), "tok-admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("list while lapsed: %d", rec.Code)
	}
	e.ent.licensed = true

	// A removed registry keeps its reservations and refuses new ones; its
	// names can still be released.
	if rec := e.do(http.MethodDelete, registriesPath+"/"+reg.ID, "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove registry: %d", rec.Code)
	}
	rec = e.do(http.MethodPost, resPath("t1", reg.ID), "tok-admin", map[string]any{"pattern": "@other"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("add to a removed registry: %d %s", rec.Code, rec.Body.String())
	}
	e.ent.licensed = false
	if rec := e.do(http.MethodDelete, resPath("t1", reg.ID)+"/"+r.ID, "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("release from a removed registry while lapsed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestReservations_StoreErrorIs500(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	e.store.failWith = fmt.Errorf("db down")
	rec := e.do(http.MethodGet, resPath("t1", reg.ID), "tok-admin", nil)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "db down") {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestRegistries_StrictModeSetting(t *testing.T) {
	e := newRegistryEnv(t)
	hosted := e.mustCreate(t, hostedBody("npm", "internal"))
	mirror := e.mustCreate(t, mirrorBody("npmjs"))
	if mirror.StrictMode != nil {
		t.Fatalf("a mirror has no strict mode, got %v", *mirror.StrictMode)
	}

	patch := func(token, id string, on any) *httptest.ResponseRecorder {
		return e.do(http.MethodPatch, registriesPath+"/"+id, token, map[string]any{"strict_mode": on})
	}
	rec := patch("tok-admin", hosted.ID, false)
	var got registries.Registry
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.StrictMode == nil || *got.StrictMode {
		t.Fatalf("strict_mode=false: %d %s", rec.Code, rec.Body.String())
	}
	rec = patch("tok-admin", hosted.ID, true)
	got = registries.Registry{}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.StrictMode == nil || !*got.StrictMode {
		t.Fatalf("strict_mode=true: %d %s", rec.Code, rec.Body.String())
	}

	if rec := patch("tok-admin", mirror.ID, false); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("strict_mode on a mirror: %d %s", rec.Code, rec.Body.String())
	}
	if rec := patch("tok-admin", hosted.ID, "yes"); rec.Code != http.StatusBadRequest {
		t.Fatalf("strict_mode not a boolean: %d", rec.Code)
	}
	if rec := patch("tok-publisher", hosted.ID, false); rec.Code != http.StatusForbidden {
		t.Fatalf("publisher: %d", rec.Code)
	}
	if rec := patch("tok-admin-t2", hosted.ID, false); rec.Code != http.StatusForbidden {
		t.Fatalf("other tenant: %d", rec.Code)
	}
	e.ent.licensed = false
	if rec := patch("tok-admin", hosted.ID, false); rec.Code != http.StatusForbidden {
		t.Fatalf("strict_mode while lapsed: %d", rec.Code)
	}
	e.ent.licensed = true

	var strictAudits int
	for _, a := range e.auditActions() {
		if a == audit.ActionRegistryStrictMode {
			strictAudits++
		}
	}
	if strictAudits != 2 {
		t.Fatalf("strict mode audit events = %d, want 2 (%v)", strictAudits, e.auditActions())
	}
	last := e.audit.events[len(e.audit.events)-1]
	if last.Action != audit.ActionRegistryStrictMode || !strings.Contains(last.Detail, "strict_mode=true") {
		t.Fatalf("last audit event = %+v", last)
	}
}
