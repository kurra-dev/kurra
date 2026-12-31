package api

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/epss"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeEPSS is an epss.Store over a fixed score map that records its lookups.
type fakeEPSS struct {
	mu        sync.Mutex
	scores    map[string]epss.Score
	state     epss.State
	lookupErr error
	stateErr  error
	lookups   [][]string
}

func (f *fakeEPSS) Apply(context.Context, epss.Header, bool, iter.Seq2[epss.Row, error]) (epss.ApplyResult, error) {
	panic("not used by the API")
}

func (f *fakeEPSS) Lookup(_ context.Context, ids []string) (map[string]epss.Score, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups = append(f.lookups, slices.Clone(ids))
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	out := map[string]epss.Score{}
	for _, id := range ids {
		if s, ok := f.scores[id]; ok {
			out[id] = s
		}
	}
	return out, nil
}

func (f *fakeEPSS) GetState(context.Context) (epss.State, error) { return f.state, f.stateErr }
func (f *fakeEPSS) ScoredCount(context.Context) (int, error)     { return len(f.scores), nil }
func (f *fakeEPSS) RecordAttempt(context.Context, time.Time) error {
	return nil
}
func (f *fakeEPSS) RecordNoop(context.Context, time.Time) error { return nil }
func (f *fakeEPSS) RecordFailure(context.Context, time.Time, string) error {
	return nil
}

var scoreDate = time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)

func newFakeEPSS(scores map[string]float64) *fakeEPSS {
	f := &fakeEPSS{
		scores: map[string]epss.Score{},
		state:  epss.State{ScoreDate: scoreDate, LastSuccessAt: time.Date(2026, 10, 22, 18, 0, 0, 0, time.UTC)},
	}
	for cve, p := range scores {
		f.scores[cve] = epss.Score{CVE: cve, Probability: p, Percentile: p / 2, ScoreDate: scoreDate}
	}
	return f
}

// countingOSV counts alias lookups on top of fakeOSVStore.
type countingOSV struct {
	*fakeOSVStore
	aliasCalls int
	aliasIDs   [][]string
}

func (c *countingOSV) AliasesByID(ctx context.Context, ids []string) (map[string][]string, error) {
	c.aliasCalls++
	c.aliasIDs = append(c.aliasIDs, slices.Clone(ids))
	return c.fakeOSVStore.AliasesByID(ctx, ids)
}

func syncedAt(full, delta, checked time.Time) osv.SyncState {
	return osv.SyncState{Enabled: true, LastFullSyncAt: full, LastDeltaSyncAt: delta, LastCheckedAt: checked}
}

func TestOSVDetail_CarriesEPSS(t *testing.T) {
	ctx := context.Background()
	full := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	checked := time.Date(2026, 10, 22, 17, 0, 0, 0, time.UTC)
	store := &fakeOSVStore{
		syncStates: map[string]osv.SyncState{"PyPI": syncedAt(full, full.Add(24*time.Hour), checked)},
		affecting: map[string][]osv.AffectedRecord{
			"pypi/django": {
				osvRecord("PYSEC-1", "CVE-2026-0001", "CVE-2026-0002"),
				osvRecord("PYSEC-2", "CVE-2026-0003"),
				osvRecord("PYSEC-3"),
			},
		},
	}
	deps := Deps{OSV: store, EPSS: newFakeEPSS(map[string]float64{"CVE-2026-0001": 0.2, "CVE-2026-0002": 0.7, "CVE-2026-0003": 0.001})}

	got := osvVulnerabilitiesForDetail(ctx, deps, "pypi", "django", "1.0.0")
	if got.Status != "checked" || len(got.Advisories) != 3 {
		t.Fatalf("status = %+v", got)
	}
	a := got.Advisories[0]
	if a.EPSS == nil || a.EPSS.CVE != "CVE-2026-0002" || a.EPSS.Probability != 0.7 || a.EPSS.Tier != "high" || a.EPSS.ScoreDate != "2026-10-22" {
		t.Errorf("multi-CVE advisory = %+v, want the highest-probability CVE named", a.EPSS)
	}
	if b := got.Advisories[1]; b.EPSS == nil || b.EPSS.CVE != "CVE-2026-0003" || b.EPSS.Tier != "very_low" {
		t.Errorf("single CVE = %+v", b.EPSS)
	}
	if c := got.Advisories[2]; c.EPSS != nil {
		t.Errorf("an advisory with no CVE must omit epss, got %+v", c.EPSS)
	}
	if got.EPSSAsOf == nil || *got.EPSSAsOf != "2026-10-22" || got.EPSSSyncedAt == nil {
		t.Errorf("epss freshness = %v %v", got.EPSSAsOf, got.EPSSSyncedAt)
	}
	if got.OSVCheckedAt == nil || !got.OSVCheckedAt.Equal(checked) {
		t.Errorf("osv_checked_at = %v, want the newest of the three (the quiet check %s)", got.OSVCheckedAt, checked)
	}

	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), `"ids"`) {
		t.Errorf("the internal id list leaked into the response: %s", raw)
	}
}

func osvRecord(id string, aliases ...string) osv.AffectedRecord {
	return osv.AffectedRecord{
		VulnerabilityID: id, Aliases: aliases,
		Affected: osv.Affected{Ranges: []osv.Range{{Type: "ECOSYSTEM", Events: []osv.Event{{Introduced: "0"}, {Fixed: "99.0"}}}}},
	}
}

func TestOSVDetail_NoEPSSDegradesQuietly(t *testing.T) {
	ctx := context.Background()
	mk := func() *fakeOSVStore {
		return &fakeOSVStore{
			syncStates: map[string]osv.SyncState{"PyPI": syncedState()},
			affecting:  map[string][]osv.AffectedRecord{"pypi/django": {osvRecord("PYSEC-1", "CVE-2026-0001")}},
		}
	}

	t.Run("nil store omits every field", func(t *testing.T) {
		got := osvVulnerabilitiesForDetail(ctx, Deps{OSV: mk()}, "pypi", "django", "1.0.0")
		if got.Status != "checked" || got.Advisories[0].EPSS != nil || got.EPSSAsOf != nil || got.EPSSSyncedAt != nil {
			t.Errorf("got %+v", got)
		}
		if got.OSVCheckedAt == nil {
			t.Error("osv_checked_at does not depend on EPSS")
		}
	})

	t.Run("lookup error omits epss and keeps the verdict", func(t *testing.T) {
		f := newFakeEPSS(map[string]float64{"CVE-2026-0001": 0.9})
		f.lookupErr = errors.New("db down")
		got := osvVulnerabilitiesForDetail(ctx, Deps{OSV: mk(), EPSS: f}, "pypi", "django", "1.0.0")
		if got.Status != "checked" || len(got.Advisories) != 1 || got.Advisories[0].EPSS != nil {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("state error omits only the freshness", func(t *testing.T) {
		f := newFakeEPSS(map[string]float64{"CVE-2026-0001": 0.9})
		f.stateErr = errors.New("db down")
		got := osvVulnerabilitiesForDetail(ctx, Deps{OSV: mk(), EPSS: f}, "pypi", "django", "1.0.0")
		if got.EPSSAsOf != nil || got.Advisories[0].EPSS == nil {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("an unscored CVE omits epss, never zero", func(t *testing.T) {
		got := osvVulnerabilitiesForDetail(ctx, Deps{OSV: mk(), EPSS: newFakeEPSS(nil)}, "pypi", "django", "1.0.0")
		if got.Advisories[0].EPSS != nil {
			t.Errorf("epss = %+v", got.Advisories[0].EPSS)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), `"epss":`) {
			t.Errorf("response mentions epss: %s", raw)
		}
	})

	t.Run("not_checked carries no EPSS fields", func(t *testing.T) {
		got := osvVulnerabilitiesForDetail(ctx, Deps{OSV: &fakeOSVStore{}, EPSS: newFakeEPSS(nil)}, "pypi", "django", "1.0.0")
		if got.Status != "not_checked" || got.EPSSAsOf != nil || got.OSVCheckedAt != nil {
			t.Errorf("got %+v", got)
		}
	})
}

func TestDistroDetail_UsesTheReleaseFamilyForFreshness(t *testing.T) {
	ctx := context.Background()
	rockyChecked := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	store := &fakeOSVStore{
		syncStates: map[string]osv.SyncState{
			"Rocky Linux": syncedAt(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), time.Time{}, rockyChecked),
			"AlmaLinux":   syncedAt(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), time.Time{}, time.Date(2026, 10, 23, 0, 0, 0, 0, time.UTC)),
		},
		affecting: map[string][]osv.AffectedRecord{},
	}
	st := vulnerabilityStatus{Status: "checked", Advisories: []advisoryDetail{{ID: "RLSA-1", ids: []string{"RLSA-1", "CVE-2026-0001"}}}}
	deps := Deps{OSV: store, EPSS: newFakeEPSS(map[string]float64{"CVE-2026-0001": 0.3})}
	annotateVulnerabilities(ctx, deps, "rpm", "Rocky Linux:9", &st)
	if st.OSVCheckedAt == nil || !st.OSVCheckedAt.Equal(rockyChecked) {
		t.Errorf("osv_checked_at = %v, want only the release's own family (%s)", st.OSVCheckedAt, rockyChecked)
	}
	if st.Advisories[0].EPSS == nil || st.Advisories[0].EPSS.Tier != "moderate" {
		t.Errorf("epss = %+v", st.Advisories[0].EPSS)
	}
}

// getStore is an advisory.Store whose Get returns a fixed entry.
type getStore struct {
	fakeTenantAdvisoryStore
	entry advisory.Entry
}

func (g *getStore) Get(context.Context, string, string, string) (advisory.Entry, bool, error) {
	return g.entry, true, nil
}

const npmAdvisories = `[
 {"id":1100001,"title":"a","url":"https://github.com/advisories/GHSA-aaaa-bbbb-cccc","severity":"high"},
 {"id":1100002,"title":"b","url":"https://github.com/advisories/GHSA-dddd-eeee-ffff","severity":"low"},
 {"id":1100003,"title":"c","url":"https://github.com/advisories/GHSA-gggg-hhhh-iiii","severity":"low"}
]`

func TestNPMDetail_ResolvesGHSAThroughTheOSVStore(t *testing.T) {
	ctx := context.Background()
	npmSynced := map[string]osv.SyncState{"npm": syncedState()}
	resolver := advisory.NewResolver(&getStore{entry: advisory.Entry{Advisories: json.RawMessage(npmAdvisories), CheckedAt: time.Now()}}, time.Hour, nil)
	aliases := map[string][]string{
		"GHSA-aaaa-bbbb-cccc": {"CVE-2026-1111"},
		// GHSA-dddd-eeee-ffff is withdrawn or unknown: absent from the store.
		"GHSA-gggg-hhhh-iiii": {"CVE-2026-3333", "CVE-2026-4444"},
	}
	scores := map[string]float64{"CVE-2026-1111": 0.6, "CVE-2026-3333": 0.05, "CVE-2026-4444": 0.4}

	t.Run("resolved, unresolved and multi-CVE", func(t *testing.T) {
		osvStore := &countingOSV{fakeOSVStore: &fakeOSVStore{syncStates: npmSynced, aliases: aliases}}
		fe := newFakeEPSS(scores)
		got := vulnerabilitiesForDetail(ctx, Deps{Advisory: resolver, OSV: osvStore, EPSS: fe}, "npm", "left-pad", "1.0.0", "")
		if got.Status != "checked" || len(got.Advisories) != 3 {
			t.Fatalf("got %+v", got)
		}
		if e := got.Advisories[0].EPSS; e == nil || e.CVE != "CVE-2026-1111" || e.Tier != "high" {
			t.Errorf("resolved advisory = %+v", e)
		}
		if e := got.Advisories[1].EPSS; e != nil {
			t.Errorf("withdrawn/unknown GHSA must read as no score, got %+v", e)
		}
		if e := got.Advisories[2].EPSS; e == nil || e.CVE != "CVE-2026-4444" {
			t.Errorf("multi-CVE advisory = %+v, want the highest", e)
		}
		if osvStore.aliasCalls != 1 || len(fe.lookups) != 1 {
			t.Errorf("alias lookups = %d, score lookups = %d, want one each", osvStore.aliasCalls, len(fe.lookups))
		}
	})

	t.Run("nil OSV store", func(t *testing.T) {
		got := vulnerabilitiesForDetail(ctx, Deps{Advisory: resolver, EPSS: newFakeEPSS(scores)}, "npm", "left-pad", "1.0.0", "")
		if got.Status != "checked" || got.Advisories[0].EPSS != nil || got.OSVCheckedAt != nil {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("sync not completed reads as no score, not zero", func(t *testing.T) {
		osvStore := &countingOSV{fakeOSVStore: &fakeOSVStore{
			syncStates: map[string]osv.SyncState{"npm": {Enabled: true}}, aliases: aliases,
		}}
		got := vulnerabilitiesForDetail(ctx, Deps{Advisory: resolver, OSV: osvStore, EPSS: newFakeEPSS(scores)}, "npm", "left-pad", "1.0.0", "")
		for _, a := range got.Advisories {
			if a.EPSS != nil {
				t.Errorf("advisory %s has %+v before the OSV sync completed", a.ID, a.EPSS)
			}
		}
		if osvStore.aliasCalls != 0 {
			t.Errorf("alias lookups = %d, want none while the sync is incomplete", osvStore.aliasCalls)
		}
	})

	t.Run("a sync turned off after its import still resolves", func(t *testing.T) {
		off := syncedState()
		off.Enabled = false
		osvStore := &countingOSV{fakeOSVStore: &fakeOSVStore{
			syncStates: map[string]osv.SyncState{"npm": off}, aliases: aliases,
		}}
		got := vulnerabilitiesForDetail(ctx, Deps{Advisory: resolver, OSV: osvStore, EPSS: newFakeEPSS(scores)}, "npm", "left-pad", "1.0.0", "")
		if e := got.Advisories[0].EPSS; e == nil || e.CVE != "CVE-2026-1111" {
			t.Errorf("epss = %+v, want the score of the imported alias", e)
		}
	})

	t.Run("a CVE found locally skips the alias lookup", func(t *testing.T) {
		withCVE := advisory.NewResolver(&getStore{entry: advisory.Entry{
			Advisories: json.RawMessage(`[{"id":9,"title":"x","url":"https://github.com/advisories/GHSA-aaaa-bbbb-cccc","severity":"high","aliases":["CVE-2026-1111"]}]`),
			CheckedAt:  time.Now(),
		}}, time.Hour, nil)
		osvStore := &countingOSV{fakeOSVStore: &fakeOSVStore{syncStates: npmSynced, aliases: aliases}}
		got := vulnerabilitiesForDetail(ctx, Deps{Advisory: withCVE, OSV: osvStore, EPSS: newFakeEPSS(scores)}, "npm", "left-pad", "1.0.0", "")
		if e := got.Advisories[0].EPSS; e == nil || e.CVE != "CVE-2026-1111" {
			t.Errorf("epss = %+v", e)
		}
		if osvStore.aliasCalls != 0 {
			t.Errorf("alias lookups = %d, want none", osvStore.aliasCalls)
		}
	})

	t.Run("alias lookup error omits the readings", func(t *testing.T) {
		osvStore := &failingAliasOSV{fakeOSVStore: &fakeOSVStore{syncStates: npmSynced}}
		got := vulnerabilitiesForDetail(ctx, Deps{Advisory: resolver, OSV: osvStore, EPSS: newFakeEPSS(scores)}, "npm", "left-pad", "1.0.0", "")
		if got.Status != "checked" || got.Advisories[0].EPSS != nil {
			t.Errorf("got %+v", got)
		}
	})
}

type failingAliasOSV struct{ *fakeOSVStore }

func (failingAliasOSV) AliasesByID(context.Context, []string) (map[string][]string, error) {
	return nil, errors.New("db down")
}

// ---- list ----

func listRow(ecosystem, name, advisories string) advisory.TenantAdvisoryRow {
	return advisory.TenantAdvisoryRow{Ecosystem: ecosystem, Name: name, Version: "1.0.0",
		Entry: advisory.Entry{Advisories: json.RawMessage(advisories), CheckedAt: time.Now()}}
}

type listBody struct {
	Data []securityAdvisoryRow `json:"data"`
	Meta securityAdvisoryMeta  `json:"meta"`
}

func runList(t *testing.T, deps Deps, store advisory.Store, query string) (int, listBody) {
	t.Helper()
	deps.Advisory = advisory.NewResolver(store, time.Hour, nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/advisories?"+query, nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleSecurityManager})
	listSecurityAdvisoriesHandler(deps)(c)
	var body listBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v\n%s", err, w.Body.String())
	}
	return w.Code, body
}

func TestList_EPSS(t *testing.T) {
	// 12 advisories: the 11th, the least severe, is cut from the listed ten but
	// carries the highest probability.
	var many []string
	for i := 0; i < 12; i++ {
		cve := "CVE-2026-" + strconv.Itoa(2000+i)
		many = append(many, `{"id":`+strconv.Itoa(500+i)+`,"title":"t","severity":"`+map[bool]string{true: "info", false: "high"}[i == 10]+`","aliases":["`+cve+`"]}`)
	}
	scores := map[string]float64{"CVE-2026-2000": 0.02, "CVE-2026-2010": 0.95, "CVE-2026-0001": 0.3}
	pypiRaw := `[{"id":"PYSEC-1","severity":"high","aliases":["CVE-2026-0001"]}]`
	rows := []advisory.TenantAdvisoryRow{
		listRow("npm", "a", `[{"id":1,"severity":"high","url":"https://github.com/advisories/GHSA-aaaa-bbbb-cccc"},{"id":2,"severity":"low","aliases":["CVE-2026-9"]}]`),
		listRow("npm", "b", `[{"id":3,"severity":"low"}]`),
		listRow("npm", "c", `[`+strings.Join(many, ",")+`]`),
		listRow("pypi", "d", pypiRaw),
	}
	osvStore := func() *countingOSV {
		return &countingOSV{fakeOSVStore: &fakeOSVStore{
			syncStates: map[string]osv.SyncState{
				"npm":  syncedAt(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)),
				"PyPI": syncedAt(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), time.Time{}, time.Time{}),
			},
			aliases: map[string][]string{"GHSA-aaaa-bbbb-cccc": {"CVE-2026-2010"}},
		}}
	}

	t.Run("readings, worst over the full set, one lookup", func(t *testing.T) {
		fe, o := newFakeEPSS(scores), osvStore()
		code, body := runList(t, Deps{EPSS: fe, OSV: o}, &pagingAdvisoryStore{rows: rows}, "")
		if code != http.StatusOK || len(body.Data) != 4 {
			t.Fatalf("status %d, rows %d", code, len(body.Data))
		}
		a := body.Data[0]
		if a.WorstEPSS == nil || a.WorstEPSS.CVE != "CVE-2026-2010" || a.WorstEPSS.Tier != "very_high" {
			t.Errorf("row a worst = %+v", a.WorstEPSS)
		}
		var ghsa *exploitPrediction
		for _, ad := range a.Advisories {
			if ad.ID == "1" {
				ghsa = ad.EPSS
			}
			if ad.ID == "2" && ad.EPSS != nil {
				t.Errorf("an unscored CVE must omit epss, got %+v", ad.EPSS)
			}
		}
		if ghsa == nil || ghsa.CVE != "CVE-2026-2010" {
			t.Errorf("GHSA advisory epss = %+v, want it resolved through OSV", ghsa)
		}
		if b := body.Data[1]; b.WorstEPSS != nil || b.Advisories[0].EPSS != nil {
			t.Errorf("row b has no CVE: %+v", b)
		}
		c := body.Data[2]
		if len(c.Advisories) != maxRowAdvisories || c.AdvisoryCount != 12 {
			t.Fatalf("row c lists %d of %d", len(c.Advisories), c.AdvisoryCount)
		}
		if c.WorstEPSS == nil || c.WorstEPSS.CVE != "CVE-2026-2010" || c.WorstEPSS.Probability != 0.95 {
			t.Errorf("worst_epss = %+v, want the truncated advisory's 0.95", c.WorstEPSS)
		}
		for _, ad := range c.Advisories {
			if ad.ID == "510" {
				t.Error("the truncated advisory is unexpectedly listed")
			}
		}
		if d := body.Data[3]; d.WorstEPSS == nil || d.WorstEPSS.CVE != "CVE-2026-0001" {
			t.Errorf("OSV-indexed row = %+v", d.WorstEPSS)
		}
		if len(fe.lookups) != 1 || o.aliasCalls != 1 {
			t.Errorf("score lookups = %d, alias lookups = %d, want one of each per response", len(fe.lookups), o.aliasCalls)
		}

		if body.Meta.EPSSAsOf == nil || *body.Meta.EPSSAsOf != "2026-10-22" || body.Meta.EPSSSyncedAt == nil {
			t.Errorf("meta epss freshness = %v %v", body.Meta.EPSSAsOf, body.Meta.EPSSSyncedAt)
		}
		// npm's quiet check on 10-22 is newer than its delta and full syncs.
		if want := time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC); body.Meta.OSVCheckedAt == nil || !body.Meta.OSVCheckedAt.Equal(want) {
			t.Errorf("osv_checked_at = %v, want %s", body.Meta.OSVCheckedAt, want)
		}
	})

	t.Run("nil store", func(t *testing.T) {
		_, body := runList(t, Deps{OSV: osvStore()}, &pagingAdvisoryStore{rows: rows}, "")
		for _, r := range body.Data {
			if r.WorstEPSS != nil || r.Advisories[0].EPSS != nil {
				t.Errorf("row %s carries epss without a store", r.Name)
			}
		}
		if body.Meta.EPSSAsOf != nil || body.Meta.OSVCheckedAt == nil {
			t.Errorf("meta = %+v", body.Meta)
		}
	})

	t.Run("store error is not a 5xx", func(t *testing.T) {
		fe := newFakeEPSS(scores)
		fe.lookupErr, fe.stateErr = errors.New("db down"), errors.New("db down")
		code, body := runList(t, Deps{EPSS: fe, OSV: osvStore()}, &pagingAdvisoryStore{rows: rows}, "")
		if code != http.StatusOK || len(body.Data) != 4 || body.Data[0].WorstEPSS != nil || body.Meta.EPSSAsOf != nil {
			t.Errorf("status %d, body %+v", code, body)
		}
	})

	t.Run("an ecosystem whose OSV sync has not completed reads as no score", func(t *testing.T) {
		o := osvStore()
		o.syncStates["npm"] = osv.SyncState{Enabled: true}
		_, body := runList(t, Deps{EPSS: newFakeEPSS(scores), OSV: o}, &pagingAdvisoryStore{rows: rows[:1]}, "")
		if a := body.Data[0]; a.WorstEPSS != nil {
			t.Errorf("worst = %+v, want none: the GHSA cannot be resolved yet", a.WorstEPSS)
		}
		if o.aliasCalls != 0 {
			t.Errorf("alias lookups = %d", o.aliasCalls)
		}
	})

	t.Run("empty page", func(t *testing.T) {
		fe := newFakeEPSS(scores)
		_, body := runList(t, Deps{EPSS: fe, OSV: osvStore()}, &pagingAdvisoryStore{}, "")
		if len(body.Data) != 0 || len(fe.lookups) != 0 {
			t.Errorf("rows %d, lookups %d", len(body.Data), len(fe.lookups))
		}
	})
}

// A decision-filtered request scans many rows to pick a page; only the rows it
// returns are scored.
func TestList_DecisionFilteredPathEnrichesOnlyEmittedRows(t *testing.T) {
	mk := func(name, cve string) advisory.TenantAdvisoryRow {
		return listRow("pypi", name, `[{"id":"PYSEC-`+name+`","severity":"high","aliases":["`+cve+`"]}]`)
	}
	rows := []advisory.TenantAdvisoryRow{
		mk("a", "CVE-2026-0001"), mk("b", "CVE-2026-0002"), mk("c", "CVE-2026-0003"), mk("d", "CVE-2026-0004"),
	}
	decisions := decisionByName{"a": policy.Allow, "b": policy.Block, "c": policy.Allow, "d": policy.Block}
	fe := newFakeEPSS(map[string]float64{"CVE-2026-0001": 0.9, "CVE-2026-0002": 0.8, "CVE-2026-0003": 0.7, "CVE-2026-0004": 0.6})
	deps := Deps{
		EPSS:        fe,
		OSV:         &fakeOSVStore{syncStates: map[string]osv.SyncState{"PyPI": syncedState()}},
		Blocklist:   decisions,
		Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureAdvisoryBlock: true}},
	}
	_, body := runList(t, deps, &pagingAdvisoryStore{rows: rows}, "decision=block&limit=1")
	if len(body.Data) != 1 || body.Data[0].Name != "b" {
		t.Fatalf("rows = %+v", body.Data)
	}
	if body.Data[0].WorstEPSS == nil || body.Data[0].WorstEPSS.CVE != "CVE-2026-0002" {
		t.Errorf("worst = %+v", body.Data[0].WorstEPSS)
	}
	if len(fe.lookups) != 1 || !slices.Equal(fe.lookups[0], []string{"CVE-2026-0002"}) {
		t.Errorf("score lookups = %v, want one lookup of the emitted row's CVE only", fe.lookups)
	}
}

func TestList_RawAdvisoriesNeverReachTheResponse(t *testing.T) {
	deps := Deps{EPSS: newFakeEPSS(nil), OSV: &fakeOSVStore{}}
	deps.Advisory = advisory.NewResolver(&pagingAdvisoryStore{rows: []advisory.TenantAdvisoryRow{listRow("npm", "a", `[{"id":1,"severity":"high"}]`)}}, time.Hour, nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/advisories", nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleSecurityManager})
	listSecurityAdvisoriesHandler(deps)(c)
	if strings.Contains(w.Body.String(), "rawAdvisories") || strings.Contains(w.Body.String(), "worst_epss") {
		t.Errorf("body = %s", w.Body.String())
	}
}

func TestExploitPrediction_TiersFollowThePlainThresholds(t *testing.T) {
	cases := map[float64]string{1: "very_high", 0.9: "very_high", 0.8999: "high", 0.5: "high", 0.4999: "moderate", 0.2: "moderate", 0.1999: "low", 0.05: "low", 0.0499: "very_low", 0: "very_low"}
	for p, want := range cases {
		if got := newExploitPrediction(epss.Score{CVE: "CVE-2026-1", Probability: p, ScoreDate: scoreDate}).Tier; got != want {
			t.Errorf("tier(%v) = %s, want %s", p, got, want)
		}
	}
}
