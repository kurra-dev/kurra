package artifactgovernance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type fakeFloors struct {
	f   tenancy.Floors
	err error
}

func (r fakeFloors) Floors(context.Context, string) (tenancy.Floors, error) { return r.f, r.err }

// An organization that requires a minimum age, a signature and an advisory
// threshold for npm, and forbids exceptions to them.
var requiredOrg = map[string]any{
	"min_age_days":            7.0,
	"signature_policy":        "require",
	"advisory_block_severity": "high",
}

func orgWith(extra map[string]any) map[string]any {
	m := map[string]any{}
	for k, v := range requiredOrg {
		m[k] = v
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func TestOverride_BarredGatesAreNotWaived(t *testing.T) {
	barred := []string{policy.GateAdvisory, policy.GateAdvisoryUnavailable}
	advisory := policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateAdvisory}}
	unavailable := policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateAdvisoryUnavailable}}
	licence := policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateLicense}}
	unnamed := policy.Verdict{Decision: policy.Block}

	all := Override{Decision: policy.Allow, Scope: ScopeAll, Barred: barred}
	for name, tc := range map[string]struct {
		v    policy.Verdict
		want bool
	}{
		"advisory":                  {advisory, false},
		"advisory source down":      {unavailable, false},
		"a licence refusal is free": {licence, true},
		"a refusal naming no gate":  {unnamed, false},
	} {
		if got := all.Excepts(tc.v); got != tc.want {
			t.Errorf("scope all, %s: Excepts = %v, want %v", name, got, tc.want)
		}
	}
	// Nothing barred: a refusal naming no gate is waived by an unscoped allow, as before.
	if !(Override{Decision: policy.Allow}).Excepts(unnamed) {
		t.Error("an unscoped allow with nothing barred must waive a refusal naming no gate")
	}

	scoped := Override{Decision: policy.Allow, Scope: policy.GateAdvisory, Barred: barred}
	if scoped.Excepts(advisory) || scoped.Covers(policy.GateAdvisory) {
		t.Error("a scoped exception waived a barred gate")
	}

	minAge := Override{Decision: policy.Allow, Scope: ScopeAll, Barred: []string{policy.GateMinAge}}
	if minAge.Covers(policy.GateMinAge) {
		t.Error("Covers waived a barred gate")
	}
	if !minAge.Covers(policy.GateSignature) {
		t.Error("Covers refused a gate that is not barred")
	}

	gates := all.Gates()
	if slices.Contains(gates, policy.GateAdvisory) || slices.Contains(gates, policy.GateAdvisoryUnavailable) || !slices.Contains(gates, policy.GateLicense) {
		t.Errorf("Gates = %v, want every gate but the barred ones", gates)
	}
	if got := scoped.Gates(); len(got) != 0 {
		t.Errorf("Gates of a barred scoped exception = %v, want none", got)
	}
}

// stubStore answers GetOverride with a fixed row.
type stubStore struct {
	Store
	row   Override
	found bool
	err   error
}

func (s stubStore) GetOverride(context.Context, string, registry.Artifact) (Override, bool, error) {
	return s.row, s.found, s.err
}

func TestGuardedStore_MarksBarredGatesByTheArtifactsEcosystem(t *testing.T) {
	// The row's ecosystem is spelt differently from the artifact's; the artifact's decides.
	row := Override{Ecosystem: "NPM", Name: "p", Decision: policy.Allow, Scope: ScopeAll}
	g := GuardedStore{Store: stubStore{row: row, found: true}, Floors: fakeFloors{f: tenancy.FloorsOf(map[string]any{"min_age_days": 7.0})}}

	o, found, err := g.GetOverride(context.Background(), "t1", registry.Artifact{Ecosystem: "npm", Name: "p"})
	if err != nil || !found {
		t.Fatalf("GetOverride = %v, %v", found, err)
	}
	if !slices.Equal(o.Barred, []string{policy.GateMinAge}) {
		t.Fatalf("Barred = %v, want [min_age]", o.Barred)
	}

	allow := GuardedStore{Store: stubStore{row: row, found: true}, Floors: fakeFloors{f: tenancy.FloorsOf(map[string]any{"min_age_days": 7.0, "floor_exceptions": "allow"})}}
	if o, _, _ = allow.GetOverride(context.Background(), "t1", registry.Artifact{Ecosystem: "npm"}); len(o.Barred) != 0 {
		t.Fatalf("under allow Barred = %v, want none", o.Barred)
	}
}

func TestGuardedStore_FailsSecure(t *testing.T) {
	allow := Override{Decision: policy.Allow, Scope: ScopeAll}
	art := registry.Artifact{Ecosystem: "npm", Name: "p"}

	g := GuardedStore{Store: stubStore{row: allow, found: true}, Floors: fakeFloors{err: errors.New("down")}}
	if o, found, err := g.GetOverride(context.Background(), "t1", art); err == nil || found || o.Scope != "" || o.Barred != nil {
		t.Fatalf("a floors error served the exception: %+v %v %v", o, found, err)
	}

	g = GuardedStore{Store: stubStore{row: allow, found: true}}
	if _, found, err := g.GetOverride(context.Background(), "t1", art); err == nil || found {
		t.Fatalf("no resolver served the exception: %v %v", found, err)
	}

	// A block is never marked, and the floors are not consulted for it.
	block := GuardedStore{Store: stubStore{row: Override{Decision: policy.Block}, found: true}, Floors: fakeFloors{err: errors.New("down")}}
	if o, found, err := block.GetOverride(context.Background(), "t1", art); err != nil || !found || len(o.Barred) != 0 {
		t.Fatalf("block row: %+v %v %v", o, found, err)
	}

	// The inner store's error stands.
	boom := errors.New("db")
	inner := GuardedStore{Store: stubStore{err: boom}, Floors: fakeFloors{}}
	if _, _, err := inner.GetOverride(context.Background(), "t1", art); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckSet(t *testing.T) {
	future := time.Now().Add(time.Hour)
	forbid := tenancy.FloorsOf(requiredOrg)
	allowMode := tenancy.FloorsOf(orgWith(map[string]any{"floor_exceptions": "allow"}))
	none := tenancy.FloorsOf(nil)

	allow := func(scope string) setOverrideRequest {
		return setOverrideRequest{Ecosystem: "npm", Name: "p", Decision: "allow", Reason: "reviewed", Scope: scope}
	}
	cases := []struct {
		name   string
		req    setOverrideRequest
		floors tenancy.Floors
		want   []string // fault fields, in order
	}{
		{"all is refused when anything is required", allow(""), forbid, []string{"scope"}},
		{"explicit all", allow("all"), forbid, []string{"scope"}},
		{"min_age", allow("min_age"), forbid, []string{"scope"}},
		{"signature", allow("signature"), forbid, []string{"scope"}},
		{"advisory", allow("advisory"), forbid, []string{"scope"}},
		{"attestation is not required", allow("attestation"), forbid, nil},
		{"license", allow("license"), forbid, nil},
		{"reputation", allow("reputation"), forbid, nil},
		{"a block is no exception", setOverrideRequest{Ecosystem: "npm", Name: "p", Decision: "block"}, forbid, nil},
		{"another ecosystem with nothing required", func() setOverrideRequest { r := allow(""); r.Ecosystem = "pypi"; return r }(),
			tenancy.FloorsOf(map[string]any{"min_age_overrides": map[string]any{"npm": 3.0}}), nil},
		{"allow mode accepts all", allow(""), allowMode, nil},
		{"allow mode accepts min_age", allow("min_age"), allowMode, nil},
		{"no floors known", allow(""), none, nil},
		{"reason is still required", setOverrideRequest{Ecosystem: "npm", Name: "p", Decision: "allow", Scope: "license"}, forbid, []string{"reason"}},
		{"bad decision is the only fault", setOverrideRequest{Ecosystem: "npm", Name: "p", Decision: "nope", Scope: "bogus"}, forbid, []string{"decision"}},
		{"bad scope", allow("bogus"), forbid, []string{"scope"}},
		{"a block cannot be scoped", setOverrideRequest{Ecosystem: "npm", Name: "p", Decision: "block", Scope: "license"}, forbid, []string{"scope"}},
		{"expired", func() setOverrideRequest {
			r := allow("license")
			past := time.Now().Add(-time.Hour)
			r.ExpiresAt = &past
			return r
		}(), forbid, []string{"expires_at"}},
		{"unexpired", func() setOverrideRequest { r := allow("license"); r.ExpiresAt = &future; return r }(), forbid, nil},
		{"advisories on a non advisory scope", func() setOverrideRequest { r := allow("license"); r.AcceptedAdvisoryIDs = []string{"GHSA-1"}; return r }(), forbid, []string{"accepted_advisory_ids"}},
		{"docker version", setOverrideRequest{Ecosystem: "docker", Name: "p", Version: "1", Decision: "block"}, forbid, []string{"version"}},
		{"helm version", setOverrideRequest{Ecosystem: "helm", Name: "p", Version: "1", Decision: "block"}, forbid, []string{"version"}},
		{"hosted docker version", setOverrideRequest{Ecosystem: "docker-published", Name: "p", Version: "1", Decision: "block"}, forbid, []string{"version"}},
		{"hosted helm version", setOverrideRequest{Ecosystem: "helm-published", Name: "p", Version: "1", Decision: "block"}, forbid, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, faults := checkSet(tc.req, tc.floors, time.Now())
			var got []string
			for _, f := range faults {
				got = append(got, f.Field)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("faults %v, want %v (%+v)", got, tc.want, faults)
			}
		})
	}

	_, faults := checkSet(allow("all"), forbid, time.Now())
	if len(faults) != 1 || !strings.Contains(faults[0].Message, "min_age") || !strings.Contains(faults[0].Message, "floor_exceptions") {
		t.Errorf("the refusal should name the gates and the setting: %+v", faults)
	}
}

func decodeFaultFields(t *testing.T, body []byte) []string {
	t.Helper()
	var env struct {
		Error struct {
			Details []api.FieldError `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	var fields []string
	for _, d := range env.Error.Details {
		fields = append(fields, d.Field)
	}
	return fields
}

// The single and the batch endpoint answer the same entry the same way.
func TestSetAndBatch_ShareOneValidator(t *testing.T) {
	soon := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)
	forbid := fakeFloors{f: tenancy.FloorsOf(requiredOrg)}

	cases := []struct {
		name string
		e    batchEntry
	}{
		{"floor", batchEntry{Ecosystem: "npm", Name: "p", Decision: "allow", Reason: "r"}},
		{"floor by gate", batchEntry{Ecosystem: "npm", Name: "p", Decision: "allow", Reason: "r", Scope: "min_age"}},
		{"no reason", batchEntry{Ecosystem: "npm", Name: "p", Decision: "allow", Scope: "license"}},
		{"bad scope", batchEntry{Ecosystem: "npm", Name: "p", Decision: "allow", Reason: "r", Scope: "bogus"}},
		{"expired", batchEntry{Ecosystem: "npm", Name: "p", Decision: "allow", Reason: "r", Scope: "license", ExpiresAt: &past}},
		{"advisories without advisory scope", batchEntry{Ecosystem: "npm", Name: "p", Decision: "allow", Reason: "r", Scope: "license", AcceptedAdvisoryIDs: []string{"x"}}},
		{"docker version", batchEntry{Ecosystem: "docker", Name: "p", Version: "1", Decision: "block"}},
		{"ok", batchEntry{Ecosystem: "npm", Name: "p", Decision: "allow", Reason: "r", Scope: "license", ExpiresAt: &soon}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sRec := doRequest(t, newTestServerAudit(newFakeStore(), nil, nil, WithFloors(forbid)), http.MethodPost, govPath, tc.e.request())
			e := tc.e
			e.Action = "set"
			bRec := doRequest(t, newTestServerAudit(newFakeStore(), nil, nil, WithFloors(forbid)), http.MethodPost, govPath+"/batch", batchRequest{Entries: []batchEntry{e}})
			if (sRec.Code == http.StatusUnprocessableEntity) != (bRec.Code == http.StatusUnprocessableEntity) {
				t.Fatalf("single %d, batch %d (single %s / batch %s)", sRec.Code, bRec.Code, sRec.Body.String(), bRec.Body.String())
			}
			if sRec.Code == http.StatusUnprocessableEntity {
				sf := decodeFaultFields(t, sRec.Body.Bytes())
				var bf []string
				for _, f := range decodeFaultFields(t, bRec.Body.Bytes()) {
					bf = append(bf, strings.TrimPrefix(f, "entries[0]."))
				}
				if !slices.Equal(sf, bf) {
					t.Fatalf("single faults %v, batch faults %v", sf, bf)
				}
			}
		})
	}
}

func TestBatch_FaultsAreNamedByEntryAndNothingIsApplied(t *testing.T) {
	store := newFakeStore()
	rec := doRequest(t, newTestServerAudit(store, nil, nil, WithFloors(fakeFloors{f: tenancy.FloorsOf(requiredOrg)})), http.MethodPost, govPath+"/batch", batchRequest{Entries: []batchEntry{
		{Action: "set", Ecosystem: "npm", Name: "ok", Decision: "block"},
		{Action: "set", Ecosystem: "npm", Name: "bad", Decision: "allow", Reason: "r", Scope: "min_age"},
	}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if got := decodeFaultFields(t, rec.Body.Bytes()); !slices.Equal(got, []string{"entries[1].scope"}) {
		t.Fatalf("faults %v", got)
	}
	if store.batchCalls != 0 || len(store.overrides) != 0 {
		t.Fatalf("a mixed batch applied something: %+v", store.overrides)
	}
}

func TestBatch_ExceptionFieldsReachTheStore(t *testing.T) {
	store := newFakeStore()
	expires := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	rec := doRequest(t, newTestServer(store, nil), http.MethodPost, govPath+"/batch", batchRequest{Entries: []batchEntry{
		{Action: "set", Ecosystem: "npm", Name: "p", Decision: "allow", Reason: "r", Scope: "advisory", AcceptedAdvisoryIDs: []string{"GHSA-1"}, ExpiresAt: &expires},
	}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	got := store.overrides[[3]string{"npm", "p", ""}]
	if got.Scope != "advisory" || !slices.Equal(got.AcceptedAdvisoryIDs, []string{"GHSA-1"}) || got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) {
		t.Fatalf("stored %+v: scope, accepted advisories and expiry must reach the store", got)
	}
}

func TestSet_FloorsUnreadableIsA500(t *testing.T) {
	r := fakeFloors{err: errors.New("settings down")}
	rec := doRequest(t, newTestServerAudit(newFakeStore(), nil, nil, WithFloors(r)), http.MethodPost, govPath,
		setOverrideRequest{Ecosystem: "npm", Name: "p", Decision: "allow", Reason: "r", Scope: "license"})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500: nothing is written under uncertainty", rec.Code)
	}
}

func TestSet_AllowModeAcceptsAndRecordsTheFloorGates(t *testing.T) {
	st := &recordingAuditStore{}
	floors := fakeFloors{f: tenancy.FloorsOf(orgWith(map[string]any{"floor_exceptions": "allow"}))}
	rec := doRequest(t, newTestServerAudit(newFakeStore(), nil, auditLogger(st), WithFloors(floors)), http.MethodPost, govPath,
		setOverrideRequest{Ecosystem: "npm", Name: "p", Decision: "allow", Reason: "r", Scope: "min_age"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp overrideResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if !slices.Equal(resp.FloorGates, []string{policy.GateMinAge}) || resp.Status != "active" {
		t.Fatalf("response floor_gates %v status %q", resp.FloorGates, resp.Status)
	}
	if len(st.events) != 1 || !slices.Equal(st.events[0].Metadata["floor_gates"].([]any), []any{policy.GateMinAge}) {
		t.Fatalf("audit %+v", st.events)
	}
}

// A row written before the organization required a gate is listed as
// ineffective, so an admin sees why it stopped working.
func TestList_ReportsIneffectiveExceptions(t *testing.T) {
	store := newFakeStore()
	_, _ = store.SetOverride(context.Background(), "t1", Override{Ecosystem: "npm", Name: "a", Decision: policy.Allow, Scope: "min_age", Reason: "r"})
	_, _ = store.SetOverride(context.Background(), "t1", Override{Ecosystem: "npm", Name: "b", Decision: policy.Allow, Scope: "license", Reason: "r"})
	_, _ = store.SetOverride(context.Background(), "t1", Override{Ecosystem: "npm", Name: "c", Decision: policy.Block})

	rec := doRequest(t, newTestServerAudit(store, nil, nil, WithFloors(fakeFloors{f: tenancy.FloorsOf(requiredOrg)})), http.MethodGet, govPath, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data []overrideResponse `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	status := map[string]string{}
	for _, o := range resp.Data {
		status[o.Name] = o.Status
	}
	if status["a"] != "ineffective" || status["b"] != "active" || status["c"] != "active" {
		t.Fatalf("statuses %v", status)
	}
}

// With no resolver wired no floors are known, so nothing is refused at write time.
func TestSet_NoResolverKnowsNoFloors(t *testing.T) {
	rec := doRequest(t, newTestServer(newFakeStore(), nil), http.MethodPost, govPath,
		setOverrideRequest{Ecosystem: "npm", Name: "p", Decision: "allow", Reason: "r"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
}
