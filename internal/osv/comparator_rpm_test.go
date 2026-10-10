package osv

import "testing"

func TestRPMComparator(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0-1", "1.0-1", 0},
		{"1.0-1", "1.0-2", -1},
		{"1.0", "1.0.1", -1},
		{"1.0", "1.0.0", -1},
		{"1.0~rc1-1", "1.0-1", -1},
		{"1.0~rc1", "1.0~rc2", -1},
		{"1.0^git1", "1.0", 1},
		{"1.0^git1", "1.0.1", -1},
		{"1.0^git1", "1.0^git2", -1},
		{"1.0010", "1.10", 0},
		{"1.10", "1.9", 1},
		{"1.a", "1.1", -1},
		{"1.0a", "1.0", 1},
		{"2:1.0-1", "1:9.9-9", 1},
		{"0:1.0-1", "1.0-1", 0},
		{"1.0", "1.0-5", 0},
		{"1:0.1.15-2.git2d0b8a3.module+el8.4.0+557+48ba8b2f", "1:0.1.15-2.git2d0b8a3.module+el8.4.0+557+48ba8b2f", 0},
		{"1:0.1.14-2.module+el8.4.0+557+48ba8b2f", "1:0.1.15-2.module+el8.4.0+557+48ba8b2f", -1},
		{"9.2.0-5.el9_3", "9.2.0-5.el9_3.1", -1},
		{"5.14.0-362.8.1.el9_3", "5.14.0-362.13.1.el9_3", -1},
	}
	for _, c := range cases {
		got, err := rpmComparator{}.Compare(c.a, c.b)
		if err != nil || got != c.want {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d", c.a, c.b, got, err, c.want)
		}
		back, err := rpmComparator{}.Compare(c.b, c.a)
		if err != nil || back != -c.want {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d", c.b, c.a, back, err, -c.want)
		}
	}
	for _, bad := range []string{"", "x:1.0", "-1"} {
		if _, err := (rpmComparator{}).Compare(bad, "1.0"); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
}
