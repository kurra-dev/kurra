package osv

import "testing"

func TestPyPIComparator(t *testing.T) {
	cmp := pypiComparator{}
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "2.0.0", -1},
		{"1.0.0a1", "1.0.0b1", -1},
		{"1.0.0b1", "1.0.0rc1", -1},
		{"1.0.0rc1", "1.0.0", -1},
		{"1.0.0", "1.0.0.post1", -1},
		{"1.0.0.dev1", "1.0.0a1", -1},
		{"1!1.0.0", "2.0.0", 1},
		{"1.0", "1.0.0", 0},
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
		t.Fatal("expected an error for an unparseable pypi version")
	}
	if _, err := cmp.Compare("1.0.0", "not-a-version"); err == nil {
		t.Fatal("expected an error for an unparseable pypi version on the right side")
	}
}
