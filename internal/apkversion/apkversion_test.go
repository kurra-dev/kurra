package apkversion

import (
	"errors"
	"testing"
)

func TestCompare(t *testing.T) {
	// Each row is strictly ascending: a < b.
	less := [][2]string{
		{"1.0", "1.0.1"},
		{"1.0_rc1", "1.0"},
		{"1.0", "1.0_p1"},
		{"1.0", "1.0a"},
		{"1.0a", "1.0b"},
		{"1.0-r1", "1.0-r2"},
		{"1.0-r2", "1.0-r10"},
		{"1.2", "1.10"},
		{"1.9", "1.10"},
		{"1.01", "1.1"},
		{"1.05", "1.4"},
		{"1.0_alpha", "1.0_beta"},
		{"1.0_beta", "1.0_pre"},
		{"1.0_pre", "1.0_rc"},
		{"1.0_rc", "1.0"},
		{"1.0", "1.0_cvs"},
		{"1.0_cvs", "1.0_svn"},
		{"1.0_svn", "1.0_git"},
		{"1.0_git", "1.0_hg"},
		{"1.0_hg", "1.0_p"},
		{"1.0_rc1", "1.0_rc2"},
		{"1.0_rc", "1.0_rc1"},
		{"1.0_p1", "1.0_p2"},
		{"1.0_p1", "1.0.1"},
		{"1.0a", "1.0.1"},
		{"1.99", "2.0"},
		{"1.0_rc1_p1", "1.0_rc1_p2"},
		{"1.0_rc1", "1.0_rc1_p1"},
		{"2", "10"},
		{"1.0-r0", "1.0-r1"},
	}
	for _, c := range less {
		if got := Compare(c[0], c[1]); got != -1 {
			t.Errorf("Compare(%q,%q) = %d, want -1", c[0], c[1], got)
		}
		if got := Compare(c[1], c[0]); got != 1 {
			t.Errorf("Compare(%q,%q) = %d, want 1", c[1], c[0], got)
		}
	}
	equal := [][2]string{
		{"1.0", "1.0"},
		{"1.0-r0", "1.0"},
		{"01.0", "1.0"},
		{"1.0_rc", "1.0_rc0"},
		{"1.0~abc", "1.0~def"},
		{"1.0-r01", "1.0-r1"},
	}
	for _, c := range equal {
		if got := Compare(c[0], c[1]); got != 0 {
			t.Errorf("Compare(%q,%q) = %d, want 0", c[0], c[1], got)
		}
	}
}

func TestCompareInvalidSortsLow(t *testing.T) {
	if Compare("nope", "1.0") != -1 || Compare("1.0", "nope") != 1 {
		t.Fatal("invalid should sort below valid")
	}
}

func TestParseValid(t *testing.T) {
	good := []string{"1", "1.0", "1.2.3", "1.2.3a", "1.0_rc1", "1.0_alpha_p2", "1.0~abc123", "1.0-r5", "2.4.1_git20240101-r3", "1.0a_p1~ff-r0"}
	for _, s := range good {
		v, err := Parse(s)
		if err != nil {
			t.Errorf("Parse(%q): %v", s, err)
			continue
		}
		if v.String() != s {
			t.Errorf("String() = %q, want %q", v.String(), s)
		}
	}
	bad := []string{"", "a", ".1", "1.", "1..2", "1.0_", "1.0_foo", "1.0-r", "1.0-x1", "1.0~", "1.0~xyz", "1.0 ", "1.0/../x", "1.0A", "1.0-r1-r2", "1.0_rc1a"}
	for _, s := range bad {
		if Valid(s) {
			t.Errorf("Valid(%q) = true", s)
		}
	}
	long := make([]byte, 300)
	for i := range long {
		long[i] = '1'
	}
	if Valid(string(long)) {
		t.Error("oversize version accepted")
	}
}

func TestCanonical(t *testing.T) {
	tests := map[string]string{
		"1.0":               "1.0",
		"01.0":              "1.0",
		"1.0-r0":            "1.0",
		"1.0-r007":          "1.0-r7",
		"1.0_rc0":           "1.0_rc",
		"1.0_rc01":          "1.0_rc1",
		"1.01":              "1.01",
		"1.0_p1~abc-r2":     "1.0_p1~abc-r2",
		"not a version":     "not a version",
		"000":               "0",
		"1.2.3_git20240101": "1.2.3_git20240101",
	}
	for in, want := range tests {
		if got := Canonical(in); got != want {
			t.Errorf("Canonical(%q) = %q, want %q", in, got, want)
		}
	}
	if Canonical("1.0-r0") != Canonical("1.0") {
		t.Error("equal versions should share a canonical form")
	}
}

func TestSplitFilename(t *testing.T) {
	ok := []struct{ file, name, ver string }{
		{"busybox-1.36.1-r5.apk", "busybox", "1.36.1-r5"},
		{"py3-foo-bar-2.0_rc1-r0.apk", "py3-foo-bar", "2.0_rc1-r0"},
		{"libstdc++-13.2.1_git20231014-r0.apk", "libstdc++", "13.2.1_git20231014-r0"},
		{"lib-2d-1.0-r1.apk", "lib-2d", "1.0-r1"},
		{"x11-1.0a-r12.apk", "x11", "1.0a-r12"},
	}
	for _, c := range ok {
		n, v, err := SplitFilename(c.file)
		if err != nil || n != c.name || v != c.ver {
			t.Errorf("SplitFilename(%q) = %q %q %v, want %q %q", c.file, n, v, err, c.name, c.ver)
		}
	}
	bad := []string{"", "foo.apk", "foo-1.0.apk", "foo-1.0-r1", "-1.0-r1.apk", "Foo-1.0-r1.apk", "a/b-1.0-r1.apk", "foo-x-r1.apk", "../foo-1.0-r1.apk", "foo-1.0-r.apk"}
	for _, f := range bad {
		if _, _, err := SplitFilename(f); !errors.Is(err, ErrInvalid) {
			t.Errorf("SplitFilename(%q) err = %v, want ErrInvalid", f, err)
		}
	}
}
