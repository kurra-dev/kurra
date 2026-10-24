package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/kev"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/policy"
)

// fakeKEV is a kev.Reader over a fixed entry map that records its lookups.
type fakeKEV struct {
	mu        sync.Mutex
	entries   map[string]kev.Entry
	state     kev.State
	lookupErr error
	stateErr  error
	lookups   [][]string
}

func (f *fakeKEV) Lookup(_ context.Context, ids []string) (map[string]kev.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups = append(f.lookups, slices.Clone(ids))
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	out := map[string]kev.Entry{}
	for _, id := range ids {
		if e, ok := f.entries[id]; ok {
			out[id] = e
		}
	}
	return out, nil
}

func (f *fakeKEV) GetState(context.Context) (kev.State, error) { return f.state, f.stateErr }

var kevReleased = time.Date(2026, 10, 23, 19, 30, 18, 0, time.UTC)

func newFakeKEV(entries ...kev.Entry) *fakeKEV {
	f := &fakeKEV{
		entries: map[string]kev.Entry{},
		state:   kev.State{DateReleased: kevReleased, LastSuccessAt: time.Date(2026, 10, 24, 8, 0, 0, 0, time.UTC)},
	}
	for _, e := range entries {
		f.entries[e.CVE] = e
	}
	return f
}

func kevEntry(cve string, added string, ransomware bool) kev.Entry {
	d, _ := time.Parse(time.DateOnly, added)
	due := d.AddDate(0, 0, 21)
	return kev.Entry{
		CVE: cve, VendorProject: "Vendor", Product: "Product", VulnerabilityName: "Flaw " + cve,
		RequiredAction: "Apply updates.", DateAdded: d, DueDate: &due, KnownRansomware: ransomware,
		ReferenceURLs: []string{"https://nvd.nist.gov/vuln/detail/" + cve},
	}
}

func TestKEV_DetailOSV(t *testing.T) {
	ctx := context.Background()
	store := &fakeOSVStore{
		syncStates: map[string]osv.SyncState{"PyPI": syncedState()},
		affecting: map[string][]osv.AffectedRecord{"pypi/django": {
			osvRecord("PYSEC-1", "CVE-2026-0001", "CVE-2026-0002", "CVE-2026-0003"),
			osvRecord("PYSEC-2", "CVE-2026-0004"),
			osvRecord("PYSEC-3"),
		}},
	}
	fk := newFakeKEV(
		kevEntry("CVE-2026-0001", "2025-03-01", false),
		kevEntry("CVE-2026-0002", "2025-01-01", false),
		kevEntry("CVE-2026-0003", "2025-09-01", true),
	)
	got := osvVulnerabilitiesForDetail(ctx, Deps{OSV: store, KEV: fk}, "pypi", "django", "1.0.0")
	if got.Status != "checked" || len(got.Advisories) != 3 {
		t.Fatalf("status = %+v", got)
	}
	a := got.Advisories[0]
	var order []string
	for _, k := range a.KEV {
		order = append(order, k.CVE)
	}
	// Ransomware-linked first, then the earliest listed.
	if want := []string{"CVE-2026-0003", "CVE-2026-0002", "CVE-2026-0001"}; !slices.Equal(order, want) {
		t.Errorf("kev order = %v, want %v", order, want)
	}
	if k := a.KEV[0]; !k.KnownRansomwareUse || k.DateAdded != "2025-09-01" || k.DueDate != "2025-09-22" || k.VendorProject != "Vendor" || len(k.ReferenceURLs) != 1 {
		t.Errorf("entry = %+v", k)
	}
	if got.Advisories[1].KEV != nil || got.Advisories[2].KEV != nil {
		t.Errorf("advisories not on the catalogue carry kev: %+v / %+v", got.Advisories[1].KEV, got.Advisories[2].KEV)
	}
	if got.KEVAsOf == nil || *got.KEVAsOf != "2026-10-23" || got.KEVSyncedAt == nil {
		t.Errorf("kev freshness = %v %v", got.KEVAsOf, got.KEVSyncedAt)
	}
	if len(fk.lookups) != 1 {
		t.Errorf("catalogue lookups = %d, want 1", len(fk.lookups))
	}
}

func TestKEV_DetailCapsEntriesPerAdvisory(t *testing.T) {
	var cves []string
	var entries []kev.Entry
	for i := range 7 {
		cve := "CVE-2026-" + strconv.Itoa(1000+i)
		cves = append(cves, cve)
		entries = append(entries, kevEntry(cve, "2025-01-0"+strconv.Itoa(i+1), false))
	}
	store := &fakeOSVStore{
		syncStates: map[string]osv.SyncState{"PyPI": syncedState()},
		affecting:  map[string][]osv.AffectedRecord{"pypi/django": {osvRecord("PYSEC-1", cves...)}},
	}
	got := osvVulnerabilitiesForDetail(context.Background(), Deps{OSV: store, KEV: newFakeKEV(entries...)}, "pypi", "django", "1.0.0")
	if n := len(got.Advisories[0].KEV); n != maxDetailKEV {
		t.Errorf("entries = %d, want %d", n, maxDetailKEV)
	}
}

func TestKEV_DetailNPMThroughGHSA(t *testing.T) {
	resolver := advisory.NewResolver(&getStore{entry: advisory.Entry{Advisories: json.RawMessage(npmAdvisories), CheckedAt: time.Now()}}, time.Hour, nil)
	osvStore := &countingOSV{fakeOSVStore: &fakeOSVStore{
		syncStates: map[string]osv.SyncState{"npm": syncedState()},
		aliases:    map[string][]string{"GHSA-aaaa-bbbb-cccc": {"CVE-2020-11023"}},
	}}
	fk := newFakeKEV(kevEntry("CVE-2020-11023", "2025-01-23", false))
	got := vulnerabilitiesForDetail(context.Background(), Deps{Advisory: resolver, OSV: osvStore, KEV: fk}, "npm", "jquery", "3.4.0", "")
	if len(got.Advisories) != 3 || len(got.Advisories[0].KEV) != 1 || got.Advisories[0].KEV[0].CVE != "CVE-2020-11023" {
		t.Fatalf("advisories = %+v", got.Advisories)
	}
	if got.Advisories[1].KEV != nil {
		t.Error("an unresolved GHSA reads as absent")
	}
	if osvStore.aliasCalls != 1 || len(fk.lookups) != 1 {
		t.Errorf("alias lookups = %d, catalogue lookups = %d, want one each", osvStore.aliasCalls, len(fk.lookups))
	}
}

func TestKEV_RansomwareFalseIsSerialisedAndReferencesNeverNull(t *testing.T) {
	e := kevEntry("CVE-2026-0001", "2025-01-01", false)
	e.ReferenceURLs = nil
	e.DueDate = nil
	raw, err := json.Marshal(newKnownExploited(e))
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{`"known_ransomware_use":false`, `"reference_urls":[]`} {
		if !strings.Contains(s, want) {
			t.Errorf("%s lacks %s", s, want)
		}
	}
	if strings.Contains(s, "due_date") {
		t.Errorf("a missing due date must be omitted, not null: %s", s)
	}
}

func TestKEV_UnavailableOmitsEverything(t *testing.T) {
	store := func() *fakeOSVStore {
		return &fakeOSVStore{
			syncStates: map[string]osv.SyncState{"PyPI": syncedState()},
			affecting:  map[string][]osv.AffectedRecord{"pypi/django": {osvRecord("PYSEC-1", "CVE-2026-0001")}},
		}
	}
	entry := kevEntry("CVE-2026-0001", "2025-01-01", false)
	epssStore := newFakeEPSS(map[string]float64{"CVE-2026-0001": 0.5})

	cases := map[string]*fakeKEV{
		"lookup error":       {entries: map[string]kev.Entry{"CVE-2026-0001": entry}, state: newFakeKEV().state, lookupErr: errors.New("db down")},
		"state error":        {entries: map[string]kev.Entry{"CVE-2026-0001": entry}, stateErr: errors.New("db down")},
		"never applied":      {entries: map[string]kev.Entry{"CVE-2026-0001": entry}},
		"sync state missing": {entries: map[string]kev.Entry{"CVE-2026-0001": entry}, state: kev.State{}},
	}
	for name, fk := range cases {
		t.Run(name, func(t *testing.T) {
			got := osvVulnerabilitiesForDetail(context.Background(), Deps{OSV: store(), KEV: fk, EPSS: epssStore}, "pypi", "django", "1.0.0")
			if got.Status != "checked" || got.Advisories[0].KEV != nil || got.KEVAsOf != nil || got.KEVSyncedAt != nil {
				t.Errorf("got kev=%v asOf=%v synced=%v, want none of them", got.Advisories[0].KEV, got.KEVAsOf, got.KEVSyncedAt)
			}
			if got.Advisories[0].EPSS == nil || got.EPSSAsOf == nil {
				t.Error("a KEV failure took EPSS down with it")
			}
		})
	}
	t.Run("nil store", func(t *testing.T) {
		got := osvVulnerabilitiesForDetail(context.Background(), Deps{OSV: store(), EPSS: epssStore}, "pypi", "django", "1.0.0")
		if got.Advisories[0].KEV != nil || got.KEVAsOf != nil || got.Advisories[0].EPSS == nil {
			t.Errorf("got %+v", got)
		}
	})
}

func TestKEV_EPSSAbsentKEVPresentStillResolvesOnce(t *testing.T) {
	resolver := advisory.NewResolver(&getStore{entry: advisory.Entry{Advisories: json.RawMessage(npmAdvisories), CheckedAt: time.Now()}}, time.Hour, nil)
	osvStore := &countingOSV{fakeOSVStore: &fakeOSVStore{
		syncStates: map[string]osv.SyncState{"npm": syncedState()},
		aliases:    map[string][]string{"GHSA-aaaa-bbbb-cccc": {"CVE-2020-11023"}},
	}}
	got := vulnerabilitiesForDetail(context.Background(), Deps{Advisory: resolver, OSV: osvStore, KEV: newFakeKEV(kevEntry("CVE-2020-11023", "2025-01-23", false))}, "npm", "jquery", "3.4.0", "")
	if len(got.Advisories[0].KEV) != 1 || got.Advisories[0].EPSS != nil || got.EPSSAsOf != nil {
		t.Errorf("got %+v", got.Advisories[0])
	}
	if osvStore.aliasCalls != 1 {
		t.Errorf("alias lookups = %d, want 1 even with no EPSS store", osvStore.aliasCalls)
	}
}

func TestKEV_BothSignalsAbsentResolvesNothing(t *testing.T) {
	resolver := advisory.NewResolver(&getStore{entry: advisory.Entry{Advisories: json.RawMessage(npmAdvisories), CheckedAt: time.Now()}}, time.Hour, nil)
	osvStore := &countingOSV{fakeOSVStore: &fakeOSVStore{syncStates: map[string]osv.SyncState{"npm": syncedState()}}}
	got := vulnerabilitiesForDetail(context.Background(), Deps{Advisory: resolver, OSV: osvStore}, "npm", "jquery", "3.4.0", "")
	if got.Status != "checked" || osvStore.aliasCalls != 0 {
		t.Errorf("status %q, alias lookups %d, want none", got.Status, osvStore.aliasCalls)
	}
}

func TestKEVAsOf_IsTheUTCDate(t *testing.T) {
	for _, tc := range []struct {
		released time.Time
		want     string
	}{
		{time.Date(2026, 10, 23, 23, 59, 59, 0, time.UTC), "2026-10-23"},
		{time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC), "2026-10-24"},
		{time.Date(2026, 10, 23, 23, 0, 0, 0, time.FixedZone("UTC-5", -5*3600)), "2026-10-24"}, // 04:00 UTC the next day
	} {
		fk := newFakeKEV()
		fk.state.DateReleased = tc.released
		if got := newKEVView(context.Background(), Deps{KEV: fk}); got.asOf == nil || *got.asOf != tc.want {
			t.Errorf("released %s: asOf = %v, want %s", tc.released, got.asOf, tc.want)
		}
	}
}

// ---- list ----

// kevRows is a list shaped like the EPSS one: row c has 12 advisories and the
// 11th, the least severe and so cut from the listed ten, is the one on the catalogue.
func kevRows() []advisory.TenantAdvisoryRow {
	var many []string
	for i := range 12 {
		cve := "CVE-2026-" + strconv.Itoa(2000+i)
		sev := "high"
		if i == 10 {
			sev = "info"
		}
		many = append(many, `{"id":`+strconv.Itoa(500+i)+`,"title":"t","severity":"`+sev+`","aliases":["`+cve+`"]}`)
	}
	return []advisory.TenantAdvisoryRow{
		listRow("pypi", "a", `[{"id":"PYSEC-1","severity":"high","aliases":["CVE-2026-0001"]}]`), // on the catalogue
		listRow("pypi", "b", `[{"id":"PYSEC-2","severity":"high","aliases":["CVE-2026-0002"]}]`), // resolvable, not on it
		listRow("npm", "c", `[`+strings.Join(many, ",")+`]`),
		listRow("npm", "d", `[{"id":3,"severity":"low"}]`), // no CVE and none through OSV
	}
}

func kevListDeps(fk *fakeKEV) (Deps, *countingOSV) {
	o := &countingOSV{fakeOSVStore: &fakeOSVStore{syncStates: map[string]osv.SyncState{"npm": syncedState(), "PyPI": syncedState()}}}
	return Deps{KEV: fk, OSV: o}, o
}

func TestKEV_ListRowReadingsCoverTheFullAdvisorySet(t *testing.T) {
	fk := newFakeKEV(
		kevEntry("CVE-2026-0001", "2025-03-01", false),
		kevEntry("CVE-2026-2010", "2025-01-01", true), // the truncated 11th advisory of row c
	)
	deps, _ := kevListDeps(fk)
	code, body := runList(t, deps, &pagingAdvisoryStore{rows: kevRows()}, "")
	if code != http.StatusOK || len(body.Data) != 4 {
		t.Fatalf("status %d, rows %d", code, len(body.Data))
	}
	a, b, c, d := body.Data[0], body.Data[1], body.Data[2], body.Data[3]

	if a.KEVCount == nil || *a.KEVCount != 1 || a.WorstKEV == nil || a.WorstKEV.CVE != "CVE-2026-0001" || a.KEVRansomware == nil || *a.KEVRansomware {
		t.Errorf("row a = count %v worst %+v ransomware %v", a.KEVCount, a.WorstKEV, a.KEVRansomware)
	}
	// Checked and none: a count of zero, which is not the same as absent.
	if b.KEVCount == nil || *b.KEVCount != 0 || b.WorstKEV != nil || b.KEVRansomware == nil || *b.KEVRansomware {
		t.Errorf("row b = count %v worst %+v", b.KEVCount, b.WorstKEV)
	}
	if len(c.Advisories) != maxRowAdvisories || c.AdvisoryCount != 12 {
		t.Fatalf("row c lists %d of %d", len(c.Advisories), c.AdvisoryCount)
	}
	// The KEV advisory is the 11th and not listed, yet the row still has its facts.
	if c.WorstKEV == nil || c.WorstKEV.CVE != "CVE-2026-2010" || c.KEVCount == nil || *c.KEVCount != 1 || c.KEVRansomware == nil || !*c.KEVRansomware {
		t.Errorf("row c = count %v worst %+v ransomware %v, want the truncated advisory's entry", c.KEVCount, c.WorstKEV, c.KEVRansomware)
	}
	// Nothing resolved to a CVE, so the row makes no claim at all.
	if d.KEVCount != nil || d.KEVRansomware != nil || d.WorstKEV != nil {
		t.Errorf("row d = count %v worst %+v: an unresolved row must omit the fields", d.KEVCount, d.WorstKEV)
	}
	if body.Meta.KEVAsOf == nil || *body.Meta.KEVAsOf != "2026-10-23" || body.Meta.KEVSyncedAt == nil {
		t.Errorf("meta = %v %v", body.Meta.KEVAsOf, body.Meta.KEVSyncedAt)
	}
}

func TestKEV_ListedAdvisoriesCarryNoKEVField(t *testing.T) {
	deps, _ := kevListDeps(newFakeKEV(kevEntry("CVE-2026-0001", "2025-03-01", false)))
	deps.Advisory = advisory.NewResolver(&pagingAdvisoryStore{rows: kevRows()}, time.Hour, nil)
	_, body := runList(t, deps, &pagingAdvisoryStore{rows: kevRows()}, "")
	raw, err := json.Marshal(body.Data[0].Advisories)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"kev`) {
		t.Errorf("a listed advisory carries a KEV field: %s", raw)
	}
}

func TestKEV_ListUnavailableOmitsRowFieldsAndMeta(t *testing.T) {
	for name, fk := range map[string]*fakeKEV{
		"lookup error": {entries: map[string]kev.Entry{}, state: newFakeKEV().state, lookupErr: errors.New("db down")},
		"never synced": newFakeKEVNeverApplied(),
	} {
		t.Run(name, func(t *testing.T) {
			deps, _ := kevListDeps(fk)
			_, body := runList(t, deps, &pagingAdvisoryStore{rows: kevRows()}, "")
			for _, r := range body.Data {
				if r.KEVCount != nil || r.KEVRansomware != nil || r.WorstKEV != nil {
					t.Errorf("row %s carries KEV fields: %v %+v", r.Name, r.KEVCount, r.WorstKEV)
				}
			}
			if body.Meta.KEVAsOf != nil || body.Meta.KEVSyncedAt != nil {
				t.Errorf("meta carries KEV freshness %v %v next to a signal that could not be read", body.Meta.KEVAsOf, body.Meta.KEVSyncedAt)
			}
		})
	}
}

func newFakeKEVNeverApplied() *fakeKEV { return &fakeKEV{entries: map[string]kev.Entry{}} }

func TestKEV_ListOneResolutionAndOneLookupPerSignal(t *testing.T) {
	fk := newFakeKEV(kevEntry("CVE-2026-0001", "2025-03-01", false))
	fe := newFakeEPSS(map[string]float64{"CVE-2026-0001": 0.5})
	deps, o := kevListDeps(fk)
	deps.EPSS = fe
	_, body := runList(t, deps, &pagingAdvisoryStore{rows: kevRows()}, "")
	if len(body.Data) != 4 {
		t.Fatalf("rows = %d", len(body.Data))
	}
	if len(fk.lookups) != 1 || len(fe.lookups) != 1 || o.aliasCalls > 1 {
		t.Errorf("catalogue lookups = %d, score lookups = %d, alias lookups = %d, want one of each per response", len(fk.lookups), len(fe.lookups), o.aliasCalls)
	}
}

func TestKEV_ListWithoutEPSSStillClearsRawAdvisoriesAndReads(t *testing.T) {
	deps, _ := kevListDeps(newFakeKEV(kevEntry("CVE-2026-0001", "2025-03-01", false)))
	_, body := runList(t, deps, &pagingAdvisoryStore{rows: kevRows()}, "")
	if body.Data[0].WorstKEV == nil {
		t.Error("KEV was not read when the EPSS store is nil")
	}
	raw, _ := json.Marshal(body)
	if strings.Contains(string(raw), "rawAdvisories") || strings.Contains(string(raw), "worst_epss") {
		t.Errorf("body = %s", raw)
	}
}

func TestKEV_ListZeroRowsStillCarriesTheMeta(t *testing.T) {
	deps, _ := kevListDeps(newFakeKEV())
	_, body := runList(t, deps, &pagingAdvisoryStore{}, "")
	if len(body.Data) != 0 || body.Meta.KEVAsOf == nil || *body.Meta.KEVAsOf != "2026-10-23" {
		t.Errorf("rows %d, meta %v", len(body.Data), body.Meta.KEVAsOf)
	}
}

func TestKEV_ListBothSignalsNilTouchesNothing(t *testing.T) {
	o := &countingOSV{fakeOSVStore: &fakeOSVStore{syncStates: map[string]osv.SyncState{"npm": syncedState()}}}
	_, body := runList(t, Deps{OSV: o}, &pagingAdvisoryStore{rows: kevRows()}, "")
	if o.aliasCalls != 0 || body.Meta.KEVAsOf != nil {
		t.Errorf("alias lookups = %d, kev meta = %v, want none", o.aliasCalls, body.Meta.KEVAsOf)
	}
}

func TestKEV_ListDecisionFilteredPathLooksUpOnlyEmittedRows(t *testing.T) {
	mk := func(name, cve string) advisory.TenantAdvisoryRow {
		return listRow("pypi", name, `[{"id":"PYSEC-`+name+`","severity":"high","aliases":["`+cve+`"]}]`)
	}
	rows := []advisory.TenantAdvisoryRow{mk("a", "CVE-2026-0001"), mk("b", "CVE-2026-0002"), mk("c", "CVE-2026-0003"), mk("d", "CVE-2026-0004")}
	fk := newFakeKEV(kevEntry("CVE-2026-0002", "2025-01-01", false))
	deps := Deps{
		KEV:         fk,
		OSV:         &fakeOSVStore{syncStates: map[string]osv.SyncState{"PyPI": syncedState()}},
		Blocklist:   decisionByName{"a": policy.Allow, "b": policy.Block, "c": policy.Allow, "d": policy.Block},
		Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureAdvisoryBlock: true}},
	}
	_, body := runList(t, deps, &pagingAdvisoryStore{rows: rows}, "decision=block&limit=1")
	if len(body.Data) != 1 || body.Data[0].Name != "b" || body.Data[0].WorstKEV == nil {
		t.Fatalf("rows = %+v", body.Data)
	}
	if len(fk.lookups) != 1 || !slices.Equal(fk.lookups[0], []string{"CVE-2026-0002"}) {
		t.Errorf("catalogue lookups = %v, want one lookup of the emitted row's CVE only", fk.lookups)
	}
}
