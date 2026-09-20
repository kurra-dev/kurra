package osv

import "testing"

func TestAffects_ExactVersionsFastPath(t *testing.T) {
	aff := Affected{Versions: []string{"1.2.3", "1.2.4"}}
	if affected, ok := Affects("cargo", "1.2.3", aff); !affected || !ok {
		t.Fatalf("Affects = (%v, %v), want (true, true)", affected, ok)
	}
	if affected, ok := Affects("cargo", "1.2.5", aff); affected || !ok {
		t.Fatalf("Affects = (%v, %v), want (false, true) — an enumerated list with no match is a confident miss", affected, ok)
	}
}

func TestAffects_SingleFixedRange(t *testing.T) {
	aff := Affected{Ranges: []Range{{
		Type:   "SEMVER",
		Events: []Event{{Introduced: "0"}, {Fixed: "1.5.0"}},
	}}}
	cases := []struct {
		version string
		want    bool
	}{
		{"0.0.1", true},
		{"1.4.9", true},
		{"1.5.0", false},
		{"2.0.0", false},
	}
	for _, tc := range cases {
		affected, ok := Affects("cargo", tc.version, aff)
		if !ok {
			t.Fatalf("Affects(%q): not determined", tc.version)
		}
		if affected != tc.want {
			t.Errorf("Affects(%q) = %v, want %v", tc.version, affected, tc.want)
		}
	}
}

func TestAffects_DisjointIntroducedFixedPairs(t *testing.T) {
	aff := Affected{Ranges: []Range{{
		Type: "SEMVER",
		Events: []Event{
			{Introduced: "1.0.0"}, {Fixed: "1.5.0"},
			{Introduced: "2.0.0"}, {Fixed: "2.5.0"},
		},
	}}}
	cases := []struct {
		version string
		want    bool
	}{
		{"0.9.0", false},
		{"1.2.0", true},
		{"1.6.0", false},
		{"2.2.0", true},
		{"2.6.0", false},
	}
	for _, tc := range cases {
		affected, ok := Affects("cargo", tc.version, aff)
		if !ok {
			t.Fatalf("Affects(%q): not determined", tc.version)
		}
		if affected != tc.want {
			t.Errorf("Affects(%q) = %v, want %v", tc.version, affected, tc.want)
		}
	}
}

func TestAffects_LastAffectedInclusive(t *testing.T) {
	aff := Affected{Ranges: []Range{{
		Type:   "SEMVER",
		Events: []Event{{Introduced: "0"}, {LastAffected: "1.2.0"}},
	}}}
	if affected, ok := Affects("cargo", "1.2.0", aff); !ok || !affected {
		t.Fatalf("last_affected boundary should be inclusive: got (%v, %v)", affected, ok)
	}
	if affected, ok := Affects("cargo", "1.2.1", aff); !ok || affected {
		t.Fatalf("just past last_affected should be unaffected: got (%v, %v)", affected, ok)
	}
}

func TestAffects_NoComparatorForEcosystem(t *testing.T) {
	aff := Affected{Ranges: []Range{{Type: "SEMVER", Events: []Event{{Introduced: "0"}}}}}
	if _, ok := Affects("docker", "1.0.0", aff); ok {
		t.Fatal("docker has no OSV ecosystem/comparator — expected ok=false")
	}
}

func TestAffects_UnparseableVersionIsUndetermined(t *testing.T) {
	aff := Affected{Ranges: []Range{{Type: "SEMVER", Events: []Event{{Introduced: "0"}, {Fixed: "1.0.0"}}}}}
	if _, ok := Affects("cargo", "not-a-semver", aff); ok {
		t.Fatal("expected ok=false for a version this ecosystem's comparator can't parse")
	}
}

func TestAffects_GitRangeSkippedNotFailed(t *testing.T) {
	aff := Affected{
		Ranges: []Range{
			{Type: "GIT", Events: []Event{{Introduced: "deadbeef"}}},
			{Type: "SEMVER", Events: []Event{{Introduced: "0"}, {Fixed: "1.0.0"}}},
		},
	}
	affected, ok := Affects("cargo", "0.5.0", aff)
	if !ok || !affected {
		t.Fatalf("expected the SEMVER range to still resolve this: got (%v, %v)", affected, ok)
	}
}

func TestAffects_EmptyAffectedIsUndetermined(t *testing.T) {
	if _, ok := Affects("cargo", "1.0.0", Affected{}); ok {
		t.Fatal("an Affected entry with neither Versions nor Ranges can't be determined")
	}
}
