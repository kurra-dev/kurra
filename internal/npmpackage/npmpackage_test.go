package npmpackage

import "testing"

func TestRevString_RoundTripsThroughParseRev(t *testing.T) {
	for _, rev := range []int64{1, 2, 17, 123456} {
		pkg := Package{ID: "pkg-1", Rev: rev}
		s := RevString(pkg)
		got, ok := ParseRev(s)
		if !ok || got != rev {
			t.Fatalf("ParseRev(%q) = %d, %v; want %d", s, got, ok, rev)
		}
	}
	if RevString(Package{ID: "a", Rev: 3}) == RevString(Package{ID: "b", Rev: 3}) {
		t.Fatal("two packages at the same rev share a _rev")
	}
}

func TestParseRev(t *testing.T) {
	for s, want := range map[string]int64{"1-kurra": 1, "42-abcdef": 42, "7-": 7} {
		if got, ok := ParseRev(s); !ok || got != want {
			t.Errorf("ParseRev(%q) = %d, %v; want %d", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "1", "x-abc", "0-abc", "-1-abc", "1.5-abc"} {
		if _, ok := ParseRev(s); ok {
			t.Errorf("ParseRev(%q) accepted", s)
		}
	}
}
