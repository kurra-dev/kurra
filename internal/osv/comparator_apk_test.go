package osv

import "testing"

func TestApkComparator(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"2.4.55-r0", "2.4.55-r0", 0},
		{"2.4.54-r1", "2.4.55-r0", -1},
		{"2.4.55-r0", "2.4.55-r1", -1},
		{"1.10.0-r0", "1.9.0-r0", 1},
		{"1.2.3_rc1-r0", "1.2.3-r0", -1},
		{"1.2.3_p1-r0", "1.2.3-r0", 1},
		{"1.2.3a-r0", "1.2.3-r0", 1},
	}
	for _, c := range cases {
		got, err := apkComparator{}.Compare(c.a, c.b)
		if err != nil || got != c.want {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d", c.a, c.b, got, err, c.want)
		}
	}
	if _, err := (apkComparator{}).Compare("not a version", "1.0-r0"); err == nil {
		t.Error("expected an error for a malformed version")
	}
}
