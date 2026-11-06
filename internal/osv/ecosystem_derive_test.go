package osv

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// wantOSVToKurra is the OSV family to kurra ecosystem mapping, written out
// by hand. The tables are derived from the ecosystem descriptors, so adding
// a family is an edit in both places on purpose.
var wantOSVToKurra = map[string]string{
	"npm":         "npm",
	"PyPI":        "pypi",
	"Go":          "go",
	"crates.io":   "cargo",
	"Maven":       "maven",
	"NuGet":       "nuget",
	"RubyGems":    "rubygems",
	"Packagist":   "composer",
	"Debian":      "apt",
	"Alpine":      "apk",
	"Rocky Linux": "rpm",
	"AlmaLinux":   "rpm",
	"Ubuntu":      "apt",
	"SUSE":        "rpm",
	"openSUSE":    "rpm",
	"Homebrew":    "homebrew",
}

func TestVulnerabilityURL(t *testing.T) {
	rec := func(eco, name, id string, upstream ...string) AffectedRecord {
		r := AffectedRecord{VulnerabilityID: id, Upstream: upstream}
		r.Affected.Package = Package{Ecosystem: eco, Name: name}
		return r
	}
	for _, tc := range []struct {
		rec  AffectedRecord
		want string
	}{
		{rec("npm", "lodash", "GHSA-35jh-r3h4-6jhm"), "https://osv.dev/vulnerability/GHSA-35jh-r3h4-6jhm"},
		{rec("Debian:12", "openssl", "DSA-5532-1", "CVE-2023-5363"), "https://osv.dev/vulnerability/DSA-5532-1"},
		{rec("Homebrew", "augeas", "BREW-augeas-CVE-2025-2588", "CVE-2025-2588"), "https://osv.dev/vulnerability/CVE-2025-2588"},
		{rec("Homebrew", "abcde", "BREW-abcde-1", "CPANSA-Mojolicious-2021-02", "GHSA-xxxx-yyyy-zzzz"), "https://osv.dev/vulnerability/GHSA-xxxx-yyyy-zzzz"},
		{rec("Homebrew", "openssl@3", "BREW-openssl@3-1", "CPANSA-X-1"), "https://formulae.brew.sh/formula/openssl@3"},
		{rec("Homebrew", "jq", "BREW-jq-1"), "https://formulae.brew.sh/formula/jq"},
	} {
		if got := VulnerabilityURL(tc.rec); got != tc.want {
			t.Errorf("VulnerabilityURL(%s) = %s, want %s", tc.rec.VulnerabilityID, got, tc.want)
		}
	}
}

// Homebrew's records are its own, not osv.dev's.
func TestFromOSVDev(t *testing.T) {
	for family := range wantOSVToKurra {
		if got, want := FromOSVDev(family), family != "Homebrew"; got != want {
			t.Errorf("FromOSVDev(%q) = %v, want %v", family, got, want)
		}
	}
}

func TestDerivedTablesMatchTheMapping(t *testing.T) {
	if !maps.Equal(osvToKurra, wantOSVToKurra) {
		t.Fatalf("osvToKurra = %v, want %v", osvToKurra, wantOSVToKurra)
	}

	// The reverse, recomputed from the wanted mapping.
	wantReverse := map[string][]string{}
	for family, eco := range wantOSVToKurra {
		wantReverse[eco] = append(wantReverse[eco], family)
	}
	for _, families := range wantReverse {
		slices.Sort(families)
	}
	if len(kurraToOSV) != len(wantReverse) {
		t.Errorf("kurraToOSV has %d ecosystems, want %d", len(kurraToOSV), len(wantReverse))
	}
	for eco, want := range wantReverse {
		if got := OSVFamilies(eco); !slices.Equal(got, want) {
			t.Errorf("OSVFamilies(%q) = %v, want %v", eco, got, want)
		}
		first, ok := KurraToOSV(eco)
		if !ok || first != want[0] {
			t.Errorf("KurraToOSV(%q) = %q, %v; want %q", eco, first, ok, want[0])
		}
	}

	for _, eco := range []string{"terraform", "docker", "helm", "", "oci"} {
		if got := OSVFamilies(eco); len(got) != 0 {
			t.Errorf("OSVFamilies(%q) = %v, want none", eco, got)
		}
		if first, ok := KurraToOSV(eco); ok || first != "" {
			t.Errorf("KurraToOSV(%q) = %q, %v; want unmapped", eco, first, ok)
		}
	}

	if got, want := SyncEcosystems(), slices.Sorted(maps.Keys(wantOSVToKurra)); !slices.Equal(got, want) {
		t.Errorf("SyncEcosystems() = %v, want %v", got, want)
	}
}

func TestInvertFamilies(t *testing.T) {
	toKurra, toOSV := invertFamilies([]ecosystem.Descriptor{
		{ID: "a", OSVFamilies: []string{"Z", "B"}},
		{ID: "b"},
		{ID: "c", OSVFamilies: []string{"M"}},
	})
	if want := map[string]string{"Z": "a", "B": "a", "M": "c"}; !maps.Equal(toKurra, want) {
		t.Errorf("toKurra = %v, want %v", toKurra, want)
	}
	if want := []string{"B", "Z"}; !slices.Equal(toOSV["a"], want) {
		t.Errorf(`toOSV["a"] = %v, want %v`, toOSV["a"], want)
	}
	if _, ok := toOSV["b"]; ok {
		t.Errorf("an ecosystem without families has an entry: %v", toOSV["b"])
	}
	if want := []string{"M"}; !slices.Equal(toOSV["c"], want) {
		t.Errorf(`toOSV["c"] = %v, want %v`, toOSV["c"], want)
	}
}

func TestInvertFamiliesPanicsOnAFamilyMappedTwice(t *testing.T) {
	for name, ds := range map[string][]ecosystem.Descriptor{
		"two ecosystems": {
			{ID: "a", OSVFamilies: []string{"X"}},
			{ID: "b", OSVFamilies: []string{"X"}},
		},
		"one ecosystem": {
			{ID: "a", OSVFamilies: []string{"X", "X"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				r := recover()
				msg, _ := r.(string)
				if !strings.Contains(msg, `family "X" is mapped to both`) {
					t.Errorf("recovered %v, want a duplicate-family panic", r)
				}
			}()
			invertFamilies(ds)
		})
	}
}

func TestComparatorsAreTheOSVIndexedEcosystems(t *testing.T) {
	var want []string
	for _, d := range ecosystem.Descriptors() {
		if d.OSVIndexed {
			want = append(want, string(d.ID))
		}
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(comparators)); !slices.Equal(got, want) {
		t.Errorf("comparators are %v, but the OSV indexed ecosystems are %v", got, want)
	}
}
