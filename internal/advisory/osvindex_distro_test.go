package advisory_test

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/osv"
)

// distroReader serves a fixed list of distro versions in one page.
type distroReader struct {
	fakeCatalogReader
	versions []catalog.DistroVersion
}

func (r *distroReader) ListDistinctDistroVersions(context.Context, string, catalog.DistinctVersionFilter) (catalog.DistroVersionPage, error) {
	return catalog.DistroVersionPage{Versions: r.versions}, nil
}

func debianEntry(release, fixed string) osv.AffectedRecord {
	return osv.AffectedRecord{
		VulnerabilityID: "DEBIAN-CVE-" + release,
		Summary:         "perl issue",
		Affected: osv.Affected{
			Package: osv.Package{Ecosystem: release, Name: "perl"},
			Ranges:  []osv.Range{{Type: "ECOSYSTEM", Events: []osv.Event{{Introduced: "0"}, {Fixed: fixed}}}},
		},
	}
}

func TestOSVIndexer_IndexesADistroBySourcePackageAndRelease(t *testing.T) {
	ctx := context.Background()
	reader := &distroReader{versions: []catalog.DistroVersion{
		// Source stated by the file; cached by a bookworm mirror, before the fix.
		{Name: "libperl5.36", Version: "5.36.0-7+deb12u3", SourceName: "perl", Releases: []string{"Debian:12"}},
		// Source recovered from the pool path; the fixed version.
		{Name: "perl-base", Version: "5.36.0-7+deb12u4", SamplePath: "pool/main/p/perl/perl-base_5.36.0-7+deb12u4_amd64.deb", Releases: []string{"Debian:12"}},
		// No mirror with a release: cannot be judged, so no row is written.
		{Name: "perl", Version: "5.36.0-7+deb12u3", SourceName: "perl"},
	}}
	osvStore := &fakeOSV{
		states: map[string]osv.SyncState{"Debian": {Enabled: true, LastFullSyncAt: time.Now()}},
		affecting: map[string][]osv.AffectedRecord{"apt/perl": {
			debianEntry("Debian:12", "5.36.0-7+deb12u4"),
			// Another release's entry must not be applied to a bookworm package.
			debianEntry("Debian:13", "5.40.1-2"),
		}},
	}
	store := newFakeStore()

	x := &advisory.OSVIndexer{Reader: reader, OSV: osvStore, Store: store}
	if err := x.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	e, ok, _ := store.Get(ctx, "apt", "libperl5.36", "5.36.0-7+deb12u3")
	if !ok {
		t.Fatal("the unfixed bookworm package should have a row")
	}
	raw := advisory.ParseRawAdvisories(e.Advisories)
	if len(raw) != 1 || raw[0].ID.String() != "DEBIAN-CVE-Debian:12" {
		t.Errorf("advisories = %+v, want only the Debian:12 entry", raw)
	}
	if _, ok, _ := store.Get(ctx, "apt", "perl-base", "5.36.0-7+deb12u4"); ok {
		t.Error("the fixed package should have no row")
	}
	if _, ok, _ := store.Get(ctx, "apt", "perl", "5.36.0-7+deb12u3"); ok {
		t.Error("a package no mirror has a release for must not be written")
	}
}

func TestOSVIndexer_AnUndecidedRecordIsNotACleanResult(t *testing.T) {
	ctx := context.Background()
	reader := &distroReader{versions: []catalog.DistroVersion{
		{Name: "x", Version: "1.0-1", SourceName: "x", Releases: []string{"Ubuntu:22.04:LTS"}},
	}}
	osvStore := &fakeOSV{
		states: map[string]osv.SyncState{"Ubuntu": {Enabled: true, LastFullSyncAt: time.Now()}},
		affecting: map[string][]osv.AffectedRecord{"apt/x": {{
			VulnerabilityID: "UBUNTU-CVE-2024-0001",
			Affected: osv.Affected{
				Package: osv.Package{Ecosystem: "Ubuntu:22.04:LTS", Name: "x"},
				Ranges:  []osv.Range{{Type: "ECOSYSTEM", Events: []osv.Event{{Introduced: "0"}, {Fixed: "x:1.1"}}}},
			},
		}}},
	}
	store := newFakeStore()
	if err := store.Set(ctx, "apt", "x", "1.0-1", []byte(`[{"id":"earlier"}]`), time.Now()); err != nil {
		t.Fatal(err)
	}

	x := &advisory.OSVIndexer{Reader: reader, OSV: osvStore, Store: store}
	if err := x.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, ok, _ := store.Get(ctx, "apt", "x", "1.0-1"); !ok {
		t.Error("a record that could not be evaluated cleared the stored result")
	}
}
