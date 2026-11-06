package advisory_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/osv"
)

type fakeOSV struct {
	states    map[string]osv.SyncState
	affecting map[string][]osv.AffectedRecord
	aliases   map[string][]string
}

func (f *fakeOSV) Upsert(context.Context, osv.Vulnerability) error { return nil }
func (f *fakeOSV) UpsertBatch(context.Context, []osv.Vulnerability) error {
	return nil
}
func (f *fakeOSV) AliasesByID(_ context.Context, ids []string) (map[string][]string, error) {
	out := make(map[string][]string)
	for _, id := range ids {
		if a, ok := f.aliases[id]; ok {
			out[id] = a
		}
	}
	return out, nil
}
func (f *fakeOSV) EnableEcosystem(context.Context, string, string) (bool, error) {
	return false, nil
}
func (f *fakeOSV) DisableEcosystem(context.Context, string) (bool, error) { return false, nil }
func (f *fakeOSV) RecordSync(context.Context, string, osv.SyncProgress) error {
	return nil
}
func (f *fakeOSV) FindAffecting(_ context.Context, ecosystem, name string) ([]osv.AffectedRecord, error) {
	return f.affecting[ecosystem+"/"+name], nil
}
func (f *fakeOSV) GetSyncState(_ context.Context, ecosystem string) (osv.SyncState, bool, error) {
	s, ok := f.states[ecosystem]
	return s, ok, nil
}
func (f *fakeOSV) SetSyncState(context.Context, string, osv.SyncState) error { return nil }
func (f *fakeOSV) ListEnabledEcosystems(context.Context) ([]string, error)   { return nil, nil }

func TestOSVIndexer_IndexesAffectedVersionsAndClearsFixedOnes(t *testing.T) {
	ctx := context.Background()
	reader := &fakeCatalogReader{pages: [][]catalog.DistinctVersion{
		{{Name: "serde", Version: "1.0.0"}, {Name: "serde", Version: "1.0.5"}},
		{{Name: "serde", Version: "1.2.0"}, {Name: "tokio", Version: "1.0.0"}},
	}}
	osvStore := &fakeOSV{
		states: map[string]osv.SyncState{"crates.io": {Enabled: true, LastFullSyncAt: time.Now()}},
		affecting: map[string][]osv.AffectedRecord{"cargo/serde": {{
			VulnerabilityID: "RUSTSEC-2024-0001",
			Summary:         "bad deserialize",
			Severity:        []osv.Severity{{Type: "CVSS_V3", Score: "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}},
			Aliases:         []string{"CVE-2024-1"},
			Affected: osv.Affected{Ranges: []osv.Range{{Type: "SEMVER", Events: []osv.Event{
				{Introduced: "0"}, {Fixed: "1.1.0"},
			}}}},
		}}},
	}
	store := newFakeStore()
	// A row for a version that is no longer affected must be removed.
	if err := store.Set(ctx, "cargo", "serde", "1.2.0", json.RawMessage(`[{"id":"OLD"}]`), time.Now()); err != nil {
		t.Fatal(err)
	}

	x := &advisory.OSVIndexer{Reader: reader, OSV: osvStore, Store: store}
	if err := x.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, v := range []string{"1.0.0", "1.0.5"} {
		e, ok, _ := store.Get(ctx, "cargo", "serde", v)
		if !ok {
			t.Fatalf("serde %s: no row", v)
		}
		raw := advisory.ParseRawAdvisories(e.Advisories)
		if len(raw) != 1 || raw[0].ID.String() != "RUSTSEC-2024-0001" || raw[0].Severity != "critical" {
			t.Fatalf("serde %s: got %+v", v, raw)
		}
		if got := raw[0].VulnerableRange(); got != "<1.1.0" {
			t.Errorf("vulnerable range = %q", got)
		}
		if got := raw[0].AliasIDs(); len(got) != 1 || got[0] != "CVE-2024-1" {
			t.Errorf("aliases = %v", got)
		}
		if raw[0].CVSSInfo() == nil {
			t.Error("cvss missing")
		}
	}
	if _, ok, _ := store.Get(ctx, "cargo", "serde", "1.2.0"); ok {
		t.Error("serde 1.2.0 is fixed; its row should be gone")
	}
	if _, ok, _ := store.Get(ctx, "cargo", "tokio", "1.0.0"); ok {
		t.Error("tokio has no advisories; no row expected")
	}
	// Unsynced ecosystems are skipped: nothing written for them.
	if _, ok, _ := store.Get(ctx, "pypi", "serde", "1.0.0"); ok {
		t.Error("pypi is not synced; no row expected")
	}
}

// A bottle is catalogued as its formula and pkg_version, which is what
// Homebrew's records range over; their CVE ids are upstream ids.
func TestOSVIndexer_Homebrew(t *testing.T) {
	ctx := context.Background()
	reader := &fakeCatalogReader{pages: [][]catalog.DistinctVersion{{
		{Name: "augeas", Version: "1.14.1"}, {Name: "augeas", Version: "1.14.1_1"},
		{Name: "augeas", Version: "1.14.1_2"}, {Name: "augeas", Version: "1.15.0"},
	}}}
	osvStore := &fakeOSV{
		states: map[string]osv.SyncState{"Homebrew": {Enabled: true, LastFullSyncAt: time.Now()}},
		affecting: map[string][]osv.AffectedRecord{"homebrew/augeas": {{
			VulnerabilityID: "BREW-augeas-CVE-2025-2588",
			Summary:         "augeas crash",
			Upstream:        []string{"CVE-2025-2588"},
			Affected: osv.Affected{
				Package: osv.Package{Ecosystem: "Homebrew", Name: "augeas"},
				Ranges:  []osv.Range{{Type: "ECOSYSTEM", Events: []osv.Event{{Introduced: "0"}, {Fixed: "1.14.1_2"}}}},
			},
		}}},
	}
	store := newFakeStore()
	if err := (&advisory.OSVIndexer{Reader: reader, OSV: osvStore, Store: store}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, v := range []string{"1.14.1", "1.14.1_1"} {
		e, ok, _ := store.Get(ctx, "homebrew", "augeas", v)
		if !ok {
			t.Fatalf("augeas %s: no row", v)
		}
		raw := advisory.ParseRawAdvisories(e.Advisories)
		if len(raw) != 1 || raw[0].ID.String() != "BREW-augeas-CVE-2025-2588" {
			t.Fatalf("augeas %s: got %+v", v, raw)
		}
		if got := raw[0].AliasIDs(); len(got) != 1 || got[0] != "CVE-2025-2588" {
			t.Errorf("augeas %s: alias ids = %v, want the upstream CVE", v, got)
		}
		if raw[0].URL != "https://osv.dev/vulnerability/CVE-2025-2588" {
			t.Errorf("augeas %s: url = %s", v, raw[0].URL)
		}
	}
	for _, v := range []string{"1.14.1_2", "1.15.0"} {
		if _, ok, _ := store.Get(ctx, "homebrew", "augeas", v); ok {
			t.Errorf("augeas %s is fixed; no row expected", v)
		}
	}
}
