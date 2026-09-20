package osv

import "testing"

func TestGoModComparator(t *testing.T) {
	cmp := goModComparator{}
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.3", "v1.2.4", -1},
		{"1.2.3", "v1.2.3", 0}, // missing "v" prefix tolerated
		{"v2.0.0", "v1.9.9", 1},
		{"v1.2.3+incompatible", "v1.2.3", 0},
	}
	for _, tc := range cases {
		got, err := cmp.Compare(tc.a, tc.b)
		if err != nil {
			t.Fatalf("Compare(%q, %q): %v", tc.a, tc.b, err)
		}
		if got != tc.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	if _, err := cmp.Compare("not-a-version", "v1.0.0"); err == nil {
		t.Fatal("expected an error for an unparseable go version")
	}
}

func TestSemverComparator(t *testing.T) {
	cmp := semverComparator{}
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.1", -1},
		{"1.2.0", "1.2.0", 0},
		{"2.0.0", "1.9.9", 1},
		{"1.0.0-alpha", "1.0.0", -1},
	}
	for _, tc := range cases {
		got, err := cmp.Compare(tc.a, tc.b)
		if err != nil {
			t.Fatalf("Compare(%q, %q): %v", tc.a, tc.b, err)
		}
		if got != tc.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	if _, err := cmp.Compare("not-a-version", "1.0.0"); err == nil {
		t.Fatal("expected an error for an unparseable cargo version")
	}
}

func TestNuGetComparator(t *testing.T) {
	cmp := nugetComparator{}
	cases := []struct {
		a, b string
		want int
	}{
		{"13.0.3", "13.0.3", 0},
		{"13.0.3", "13.0.3.1", -1},   // missing revision pads as 0
		{"1.0.0", "1.0.0-beta", 1},   // release outranks any prerelease
		{"1.0.0-alpha", "1.0.0-beta", -1},
		{"1.0.0+build1", "1.0.0+build2", 0}, // build metadata never affects ordering
		{"2.0", "1.9.9.9", 1},
	}
	for _, tc := range cases {
		got, err := cmp.Compare(tc.a, tc.b)
		if err != nil {
			t.Fatalf("Compare(%q, %q): %v", tc.a, tc.b, err)
		}
		if got != tc.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	if _, err := cmp.Compare("1.2.3.4.5", "1.0.0"); err == nil {
		t.Fatal("expected an error for a 5-segment nuget version")
	}
}

func TestMavenComparator(t *testing.T) {
	cmp := mavenComparator{}
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0.0", 0},
		{"1", "1.0.0", 0},
		{"1-ga", "1", 0},
		{"1.0-alpha1", "1.0", -1},
		{"1.0", "1.0-sp1", -1},
		{"1.0-alpha1", "1.0-beta1", -1},
		{"1.0-beta1", "1.0-rc1", -1},
		{"1.0-rc1", "1.0-snapshot", -1},
		{"1.0-snapshot", "1.0", -1},
		{"1.0.1", "1.0-alpha", 1},
		{"2.0", "1.9.9", 1},
	}
	for _, tc := range cases {
		got, err := cmp.Compare(tc.a, tc.b)
		if err != nil {
			t.Fatalf("Compare(%q, %q): %v", tc.a, tc.b, err)
		}
		if got != tc.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}
