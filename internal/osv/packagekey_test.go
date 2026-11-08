package osv

import (
	"slices"
	"testing"
	"time"
)

func TestKeysOf(t *testing.T) {
	vs := []Vulnerability{
		{ID: "A", Affected: []Affected{
			{Package: Package{Ecosystem: "Ubuntu:22.04:LTS", Name: "openssl"}},
			{Package: Package{Ecosystem: "PyPI", Name: "Foo_Bar"}},
		}},
		{ID: "B", Withdrawn: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Affected: []Affected{
			{Package: Package{Ecosystem: "PyPI", Name: "foo-bar"}},
			{Package: Package{Ecosystem: "Wolfi", Name: "glibc"}},
		}},
		{ID: "C"},
	}
	want := []PackageKey{
		{Family: "PyPI", LookupName: "foo-bar"},
		{Family: "Ubuntu", Release: "22.04:LTS", LookupName: "openssl"},
		{Family: "Wolfi", LookupName: "glibc"},
	}
	if got := KeysOf(vs); !slices.Equal(got, want) {
		t.Errorf("KeysOf = %v, want %v", got, want)
	}
	if got := KeysOf(nil); len(got) != 0 {
		t.Errorf("KeysOf(nil) = %v, want none", got)
	}
}

// A caller-supplied comparator evaluates ranges no built-in one can; without
// one only the enumerated versions are read.
func TestAffectsWith(t *testing.T) {
	aff := Affected{
		Package:  Package{Ecosystem: "npm", Name: "left-pad"},
		Ranges:   []Range{{Type: "SEMVER", Events: []Event{{Introduced: "0"}, {Fixed: "1.3.0"}}}},
		Versions: []string{"0.9.0"},
	}
	for _, tc := range []struct {
		cmp          VersionComparator
		version      string
		affected, ok bool
	}{
		{semverComparator{}, "1.2.9", true, true},
		{semverComparator{}, "1.3.0", false, true},
		{nil, "0.9.0", true, true},
		{nil, "1.2.9", false, false},
	} {
		affected, ok := AffectsWith(tc.cmp, tc.version, aff)
		if affected != tc.affected || ok != tc.ok {
			t.Errorf("AffectsWith(%T, %s) = %v, %v; want %v, %v", tc.cmp, tc.version, affected, ok, tc.affected, tc.ok)
		}
	}
	if a, ok := Affects("npm", "1.2.9", aff); a || ok {
		t.Errorf("Affects(npm) = %v, %v; npm has no built-in comparator", a, ok)
	}
}
