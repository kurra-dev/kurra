package osv

import "testing"

func TestDpkgComparator(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0", 0},
		{"1.0-1", "1.0-2", -1},
		{"1.0-0", "1.0", 0},
		{"1.0~rc1", "1.0", -1},
		{"1.0~rc1", "1.0~rc2", -1},
		{"1.0~~", "1.0~", -1},
		{"1.0", "1.0+b1", -1},
		{"1.0a", "1.0", 1},
		{"1.0", "1.0.1", -1},
		{"1:0.1", "2.0", 1},
		{"0:2.0", "2.0", 0},
		{"1.10", "1.9", 1},
		{"1.01", "1.1", 0},
		{"5.36.0-7+deb12u3", "5.36.0-7+deb12u4", -1},
		{"5.36.0-7+deb12u3", "5.36.0-7", 1},
		{"2.36-9+deb12u7", "2.36-9+deb12u10", -1},
		{"1.2-3-4", "1.2-3-5", -1},
		{"7.88.1-10+deb12u5", "7.88.1-10+deb12u5", 0},
		{"1.0-1~bpo12+1", "1.0-1", -1},
	}
	for _, c := range cases {
		got, err := dpkgComparator{}.Compare(c.a, c.b)
		if err != nil || got != c.want {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d", c.a, c.b, got, err, c.want)
		}
		back, err := dpkgComparator{}.Compare(c.b, c.a)
		if err != nil || back != -c.want {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d", c.b, c.a, back, err, -c.want)
		}
	}
	for _, bad := range []string{"", "x:1.0", "-1", ":1.0"} {
		if _, err := (dpkgComparator{}).Compare(bad, "1.0"); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
}

func TestAffectsIn_AppliesOnlyTheCachedRelease(t *testing.T) {
	rng := []Range{{Type: "ECOSYSTEM", Events: []Event{{Introduced: "0"}, {Fixed: "5.36.0-7+deb12u4"}}}}
	bookworm := Affected{Package: Package{Ecosystem: "Debian:12", Name: "perl"}, Ranges: rng}
	trixie := Affected{Package: Package{Ecosystem: "Debian:13", Name: "perl"}, Ranges: []Range{{Type: "ECOSYSTEM", Events: []Event{{Introduced: "0"}, {Fixed: "5.40.1-2"}}}}}

	// deb12u3 predates the bookworm fix: affected under Debian:12, and the
	// trixie entry must not make a bookworm package look worse or better.
	if got, ok := AffectsIn("apt", "Debian:12", "5.36.0-7+deb12u3", bookworm); !got || !ok {
		t.Errorf("bookworm entry: got (%v, %v), want affected", got, ok)
	}
	if got, ok := AffectsIn("apt", "Debian:12", "5.36.0-7+deb12u3", trixie); got || !ok {
		t.Errorf("trixie entry for a bookworm package: got (%v, %v), want a confident not-affected", got, ok)
	}
	if got, ok := AffectsIn("apt", "Debian:12", "5.36.0-7+deb12u4", bookworm); got || !ok {
		t.Errorf("fixed version: got (%v, %v), want not affected", got, ok)
	}
	if got, ok := AffectsIn("apt", "", "5.36.0-7+deb12u3", trixie); !got || !ok {
		t.Errorf("no release filter: got (%v, %v), want the entry evaluated", got, ok)
	}
}
