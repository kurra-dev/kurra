package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/reservations"
)

type fakeOverrideStore struct {
	mu   sync.Mutex
	rows map[[3]string]reservations.Override
	err  error
}

func (f *fakeOverrideStore) Set(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, by string) (reservations.Override, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.Override{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return reservations.Override{}, f.err
	}
	if f.rows == nil {
		f.rows = map[[3]string]reservations.Override{}
	}
	k := [3]string{tenantID, string(ecosystem), key}
	if o, ok := f.rows[k]; ok {
		return o, nil
	}
	o := reservations.Override{TenantID: tenantID, Ecosystem: ecosystem, Name: key, OverrideBy: by, OverrideAt: time.Now()}
	f.rows[k] = o
	return o, nil
}

func (f *fakeOverrideStore) Get(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.Override, bool, error) {
	key, _ := reservations.NameKey(ecosystem, name)
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.rows[[3]string{tenantID, string(ecosystem), key}]
	return o, ok, nil
}

func (f *fakeOverrideStore) Remove(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.Override, error) {
	key, _ := reservations.NameKey(ecosystem, name)
	f.mu.Lock()
	defer f.mu.Unlock()
	k := [3]string{tenantID, string(ecosystem), key}
	o, ok := f.rows[k]
	if !ok {
		return reservations.Override{}, reservations.ErrNotFound
	}
	delete(f.rows, k)
	return o, nil
}

func (f *fakeOverrideStore) List(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem) ([]reservations.Override, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	var out []reservations.Override
	for _, o := range f.rows {
		if o.TenantID == tenantID && (ecosystem == "" || o.Ecosystem == ecosystem) {
			out = append(out, o)
		}
	}
	return out, nil
}

type fakeGuardrail struct {
	verdict reservations.Verdict
	err     error
	calls   []string
}

func (f *fakeGuardrail) CheckReservation(_ context.Context, org, tenant string, ecosystem ecosystem.Ecosystem, pattern string) (reservations.Verdict, error) {
	f.calls = append(f.calls, org+"|"+tenant+"|"+string(ecosystem)+"|"+pattern)
	return f.verdict, f.err
}

type fakeFinder struct {
	found reservations.HostedName
	ok    bool
	err   error
	calls []string
}

func (f *fakeFinder) FindForPattern(_ context.Context, scope reservations.NameScope, tenantID string, ecosystem ecosystem.Ecosystem, pattern, exclude string) (reservations.HostedName, bool, error) {
	f.calls = append(f.calls, strconv.Itoa(int(scope))+"|"+tenantID+"|"+string(ecosystem)+"|"+pattern+"|"+exclude)
	return f.found, f.ok, f.err
}

func overridesPath(tenant string) string { return "/api/v1/tenants/" + tenant + "/shadow-overrides" }

func TestShadowOverrides_SetListRemoveAndAudit(t *testing.T) {
	ov := &fakeOverrideStore{}
	e := newRegistryEnv(t, func(d *Deps) { d.ShadowOverrides = ov })

	rec := e.do(http.MethodPut, overridesPath("t1"), "tok-admin", map[string]string{"ecosystem": "npm", "name": "Left-Pad"})
	var o reservations.Override
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &o) != nil ||
		o.TenantID != "t1" || o.Ecosystem != "npm" || o.Name != "left-pad" || o.OverrideBy != "u-admin" || o.OverrideAt.IsZero() {
		t.Fatalf("set: %d %s", rec.Code, rec.Body.String())
	}
	// Idempotent: the first record stays.
	again := e.do(http.MethodPut, overridesPath("t1"), "tok-admin-no-purge", map[string]string{"ecosystem": "npm", "name": "left-pad"})
	var o2 reservations.Override
	if again.Code != http.StatusOK || json.Unmarshal(again.Body.Bytes(), &o2) != nil || o2.OverrideBy != "u-admin" {
		t.Fatalf("set again: %d %s", again.Code, again.Body.String())
	}

	rec = e.do(http.MethodGet, overridesPath("t1")+"?ecosystem=npm", "tok-admin", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"left-pad"`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	if rec = e.do(http.MethodGet, overridesPath("t1")+"?ecosystem=pypi", "tok-admin", nil); !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Fatalf("empty list: %s", rec.Body.String())
	}

	if rec := e.do(http.MethodDelete, overridesPath("t1")+"?ecosystem=npm&name=left-pad", "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodDelete, overridesPath("t1")+"?ecosystem=npm&name=left-pad", "tok-admin", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("remove again: %d", rec.Code)
	}

	got := e.auditActions()
	if len(got) < 3 || got[0] != audit.ActionShadowOverrideSet || got[1] != audit.ActionShadowOverrideSet || got[2] != audit.ActionShadowOverrideRemove {
		t.Fatalf("audit actions = %v", got)
	}
	ev := e.audit.events[0]
	if ev.Actor != "u-admin" || ev.TenantID != "t1" || !strings.Contains(ev.Detail, `name="left-pad"`) || !strings.Contains(ev.Detail, "ecosystem=npm") {
		t.Fatalf("set audit event = %+v", ev)
	}
}

func TestShadowOverrides_AuthzIsolationValidationAndLicense(t *testing.T) {
	ov := &fakeOverrideStore{}
	e := newRegistryEnv(t, func(d *Deps) { d.ShadowOverrides = ov })
	body := map[string]string{"ecosystem": "npm", "name": "left-pad"}

	// Only registries:admin.
	for _, tok := range []string{"tok-publisher", "tok-reader", "tok-auditor", "tok-security_manager", "tok-purge-only"} {
		if rec := e.do(http.MethodPut, overridesPath("t1"), tok, body); rec.Code != http.StatusForbidden {
			t.Errorf("set as %s: %d, want 403", tok, rec.Code)
		}
		if rec := e.do(http.MethodGet, overridesPath("t1"), tok, nil); rec.Code != http.StatusForbidden {
			t.Errorf("list as %s: %d, want 403", tok, rec.Code)
		}
		if rec := e.do(http.MethodDelete, overridesPath("t1")+"?ecosystem=npm&name=left-pad", tok, nil); rec.Code != http.StatusForbidden {
			t.Errorf("remove as %s: %d, want 403", tok, rec.Code)
		}
	}
	if len(ov.rows) != 0 {
		t.Fatal("a refused request recorded an override")
	}

	// Another tenant's administrator cannot use t1's path, and its own
	// tenant does not see t1's overrides.
	if rec := e.do(http.MethodPut, overridesPath("t1"), "tok-admin-t2", body); rec.Code != http.StatusForbidden {
		t.Fatalf("set through another tenant's path: %d", rec.Code)
	}
	if rec := e.do(http.MethodPut, overridesPath("t1"), "tok-admin", body); rec.Code != http.StatusOK {
		t.Fatalf("set: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, overridesPath("t2"), "tok-admin-t2", nil); !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Fatalf("t2 sees t1's override: %s", rec.Body.String())
	}
	if rec := e.do(http.MethodDelete, overridesPath("t2")+"?ecosystem=npm&name=left-pad", "tok-admin-t2", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("t2 removing t1's override: %d, want 404", rec.Code)
	}
	if _, ok, _ := ov.Get(t.Context(), "t1", "npm", "left-pad"); !ok {
		t.Fatal("t1's override is gone")
	}

	// Validation.
	for name, b := range map[string]any{
		"unknown ecosystem": map[string]string{"ecosystem": "nope", "name": "x"},
		"missing ecosystem": map[string]string{"name": "x"},
		"missing name":      map[string]string{"ecosystem": "npm"},
		"maven needs both":  map[string]string{"ecosystem": "maven", "name": "justgroup"},
	} {
		if rec := e.do(http.MethodPut, overridesPath("t1"), "tok-admin", b); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d, want 422", name, rec.Code)
		}
	}
	if rec := e.do(http.MethodPut, overridesPath("t1"), "tok-admin", "not json"); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed body: %d, want 400", rec.Code)
	}
	if rec := e.do(http.MethodDelete, overridesPath("t1")+"?ecosystem=npm", "tok-admin", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("remove without a name: %d, want 422", rec.Code)
	}

	// A lapsed license blocks setting but not removing.
	e.ent.licensed = false
	rec := e.do(http.MethodPut, overridesPath("t1"), "tok-admin", map[string]string{"ecosystem": "npm", "name": "other"})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "quota_exceeded") {
		t.Fatalf("set in a lapse: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodDelete, overridesPath("t1")+"?ecosystem=npm&name=left-pad", "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove in a lapse: %d", rec.Code)
	}

	// A store failure is a 500.
	e.ent.licensed = true
	ov.err = errors.New("db down")
	if rec := e.do(http.MethodPut, overridesPath("t1"), "tok-admin", body); rec.Code != http.StatusInternalServerError {
		t.Fatalf("store error: %d", rec.Code)
	}
}

func TestReservations_GuardrailAndCrossRegistryChecks(t *testing.T) {
	guard := &fakeGuardrail{}
	finder := &fakeFinder{}
	ov := &fakeOverrideStore{}
	e := newRegistryEnv(t, func(d *Deps) { d.Guardrail, d.HostedNameFinders, d.ShadowOverrides = guard, finder, ov })
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	post := func(body map[string]any) *struct {
		code int
		body string
	} {
		rec := e.do(http.MethodPost, resPath("t1", reg.ID), "tok-admin", body)
		return &struct {
			code int
			body string
		}{rec.Code, rec.Body.String()}
	}

	// A refusal names the mirror and the override, and reserves nothing.
	guard.verdict = reservations.Verdict{Refused: true, Reason: "the name is already public: the mirror npmjs serves it; " + string(rbac.PermissionRegistriesAdmin) + " override needed"}
	if r := post(map[string]any{"pattern": "left-pad"}); r.code != http.StatusConflict || !strings.Contains(r.body, "npmjs") || !strings.Contains(r.body, string(rbac.PermissionRegistriesAdmin)) {
		t.Fatalf("refused: %d %s", r.code, r.body)
	}
	if rs, _ := e.rs.List(t.Context(), "t1", reg.ID); len(rs) != 0 {
		t.Fatal("a refused reservation was stored")
	}
	if len(guard.calls) != 1 || guard.calls[0] != "o1|t1|npm|left-pad" {
		t.Fatalf("guardrail calls = %v", guard.calls)
	}

	// The override flag skips the check, is recorded, and needs an exact name.
	guard.calls = nil
	if r := post(map[string]any{"pattern": "left-pad", "shadow_public_override": true}); r.code != http.StatusCreated || len(guard.calls) != 0 {
		t.Fatalf("with the override: %d %s calls=%v", r.code, r.body, guard.calls)
	}
	if o, ok, _ := ov.Get(t.Context(), "t1", "npm", "left-pad"); !ok || o.OverrideBy != "u-admin" {
		t.Fatalf("override not recorded: %+v %v", o, ok)
	}
	if r := post(map[string]any{"pattern": "@acme", "shadow_public_override": true}); r.code != http.StatusUnprocessableEntity {
		t.Fatalf("override on a scope: %d", r.code)
	}

	// Warnings are returned and audited.
	guard.verdict = reservations.Verdict{Warnings: []reservations.Warning{{Kind: reservations.WarnPublicPrefix, Ecosystem: "npm", Name: "@acme", Message: "careful"}}}
	r := post(map[string]any{"pattern": "@acme"})
	if r.code != http.StatusCreated || !strings.Contains(r.body, `"warnings"`) || !strings.Contains(r.body, "careful") || !strings.Contains(r.body, `"pattern":"@acme"`) {
		t.Fatalf("warning: %d %s", r.code, r.body)
	}
	if got := strings.Join(e.auditActions(), ","); !strings.Contains(got, audit.ActionGuardrailPublicPrefix) {
		t.Fatalf("audit actions = %s", got)
	}

	// The guardrail failing is a 500, not a pass.
	guard.err = errors.New("db down")
	if r := post(map[string]any{"pattern": "other-*"}); r.code != http.StatusInternalServerError {
		t.Fatalf("guardrail error: %d", r.code)
	}
	guard.err = nil
	guard.verdict = reservations.Verdict{}

	// Cross-registry: a name held in another registry of the same tenant is
	// named.
	finder.ok, finder.found = true, reservations.HostedName{TenantID: "t1", RegistryID: "reg-x", Name: "@globex/app"}
	r = post(map[string]any{"pattern": "@globex"})
	if r.code != http.StatusConflict || !strings.Contains(r.body, "@globex/app") || !strings.Contains(r.body, "reg-x") {
		t.Fatalf("held in another registry: %d %s", r.code, r.body)
	}
	// A tenant admin's search stays inside its own tenant, and even a finder
	// that reports a sibling tenant's package anyway reveals nothing.
	finder.found = reservations.HostedName{TenantID: "t2", RegistryID: "reg-y", Name: "@initech/app"}
	r = post(map[string]any{"pattern": "@initech"})
	if r.code != http.StatusCreated || strings.Contains(r.body, "@initech/app") || strings.Contains(r.body, "reg-y") {
		t.Fatalf("a sibling tenant's package must not matter to a tenant admin: %d %s", r.code, r.body)
	}
	if last := finder.calls[len(finder.calls)-1]; last != "0|t1|npm|@initech|"+reg.ID {
		t.Fatalf("finder call = %q, want tenant scope, the pattern and the registry to exclude", last)
	}
	finder.err = errors.New("db down")
	if r := post(map[string]any{"pattern": "@umbrella"}); r.code != http.StatusInternalServerError {
		t.Fatalf("finder error: %d", r.code)
	}
	finder.err, finder.ok = nil, false
	if r := post(map[string]any{"pattern": "@umbrella"}); r.code != http.StatusCreated {
		t.Fatalf("nothing held elsewhere: %d %s", r.code, r.body)
	}
}

// An organization-wide reservation must not cover a name any tenant already
// holds, but the refusal says nothing about who holds it.
func TestReservations_OrganizationWideSearchCoversSiblingTenants(t *testing.T) {
	finder := &fakeFinder{}
	e := newRegistryEnv(t, withOrgOwner("u-admin", "o1"), func(d *Deps) { d.HostedNameFinders = finder })
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	post := func(pattern string) *httptest.ResponseRecorder {
		return e.do(http.MethodPost, resPath("t1", reg.ID), "tok-admin", map[string]any{"pattern": pattern})
	}

	finder.ok, finder.found = true, reservations.HostedName{TenantID: "t2", RegistryID: "reg-y", Name: "@initech/app"}
	rec := post("@initech")
	if rec.Code != http.StatusConflict {
		t.Fatalf("held by a sibling tenant: %d %s", rec.Code, rec.Body.String())
	}
	for _, leak := range []string{"@initech/app", "reg-y", "t2"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("the refusal discloses %q: %s", leak, rec.Body.String())
		}
	}
	if last := finder.calls[len(finder.calls)-1]; last != "1|t1|npm|@initech|"+reg.ID {
		t.Fatalf("finder call = %q, want organization scope", last)
	}

	// Held by its own tenant: named.
	finder.found = reservations.HostedName{TenantID: "t1", RegistryID: "reg-x", Name: "@globex/app"}
	rec = post("@globex")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "@globex/app") {
		t.Fatalf("held by its own tenant: %d %s", rec.Code, rec.Body.String())
	}

	finder.ok = false
	rec = post("@umbrella")
	var r reservations.Reservation
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &r) != nil || r.TenantOnly {
		t.Fatalf("nothing held elsewhere: %d %s", rec.Code, rec.Body.String())
	}
}

func TestGuardrailAuditAction(t *testing.T) {
	for kind, want := range map[reservations.WarningKind]string{
		reservations.WarnProbeUnavailable: audit.ActionGuardrailProbeUnavailable,
		reservations.WarnPublicName:       audit.ActionGuardrailPublicName,
		reservations.WarnPublicPrefix:     audit.ActionGuardrailPublicPrefix,
	} {
		if got := GuardrailAuditAction(kind); got != want {
			t.Errorf("GuardrailAuditAction(%q) = %q, want %q", kind, got, want)
		}
	}
}
