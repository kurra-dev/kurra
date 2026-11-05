package homebrewversion

import (
	"bufio"
	"errors"
	"flag"
	"os"
	"strconv"
	"strings"
	"testing"
)

// From brew's test/version_spec.rb and pkg_version_spec.rb. Each row is
// strictly ascending: a < b.
var less = [][2]string{
	{"0.1", "0.2"},
	{"1.2.2", "1.2.3"},
	{"1.2.4", "1.2.4.1"},
	{"1.2.3alpha4", "1.2.3"},
	{"1.2.3beta2", "1.2.3"},
	{"1.2.3rc3", "1.2.3"},
	{"1.2.3", "1.2.3-p34"},
	{"1.2.3", "HEAD"},
	{"1.2.3", "HEAD-fedcba"},
	{"1.2.3alpha", "1.2.3"},
	{"1.2.3", "1.2.3a"},
	{"1.2.3alpha3", "1.2.3alpha4"},
	{"1.2.3alpha4", "1.2.3alpha10"},
	{"1.2.3alpha4", "1.2.3beta2"},
	{"1.2.3beta2", "1.2.3pre3"},
	{"1.2.3pre3", "1.2.3rc2"},
	{"1.2.3rc3", "1.2.3rc10"},
	{"1.2.3rc3", "1.2.3-p34"},
	{"1.2.3-p9", "1.2.3-p34"},
	{"1.2.3.post33", "1.2.3.post34"},
	{"1.2.3rc35", "1.2.3.post34"},
	{"1.2.3", "1.2.3.post34"},
	{"2.1.0-p194", "2.1-p195"},
	{"2.1-p194", "2.1.0-p195"},
	{"2-p194", "2.1-p195"},
	{"1.0", "1.0_1"},
	{"1.0_1", "1.0_2"},
	{"1.0_2", "1.0_10"},
	{"1.0_1", "1.1"},
	// Numbers of any length.
	{"9999999999999999999999", "10000000000000000000000"},
}

var equal = [][2]string{
	{"0.1", "0.1.0"},
	{"HEAD-abcdef", "HEAD-fedcba"},
	{"HEAD", "HEAD-fedcba"},
	{"1.2.3alpha4", "1.2.3a4"},
	{"1.2.3alpha4", "1.2.3A4"},
	{"1.2.3beta2", "1.2.3b2"},
	{"1.2.3pre9", "1.2.3PRE9"},
	{"1.2.3rc3", "1.2.3RC3"},
	{"1.2.3-p34", "1.2.3-P34"},
	{"1.0", "1.0_0"},
	{"01.2", "1.2"},
}

func TestCompare(t *testing.T) {
	check := func(a, b string, want int) {
		t.Helper()
		if got, err := Compare(a, b); err != nil || got != want {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d", a, b, got, err, want)
		}
	}
	for _, p := range less {
		check(p[0], p[1], -1)
		check(p[1], p[0], 1)
	}
	for _, p := range equal {
		check(p[0], p[1], 0)
		check(p[1], p[0], 0)
	}
}

// golden is a file of a, b and brew's PkgVersion#<=> answer, tab separated.
// testdata/brew_golden.tsv was written by brew 6.0.22 for pairs drawn from
// homebrew/core stable versions and Homebrew advisory range events (mostly one
// formula's), and lettered versions against each other. -golden runs a larger
// corpus written the same way.
var golden = flag.String("golden", "testdata/brew_golden.tsv", "brew comparison pairs")

func TestCompare_MatchesBrew(t *testing.T) {
	f, err := os.Open(*golden)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "\t")
		if len(parts) != 3 {
			t.Fatalf("line %d: %q", n+1, sc.Text())
		}
		want, err := strconv.Atoi(parts[2])
		if err != nil {
			t.Fatalf("line %d: %v", n+1, err)
		}
		n++
		if got, err := Compare(parts[0], parts[1]); err != nil || got != want {
			t.Errorf("Compare(%q, %q) = %d, %v; brew says %d", parts[0], parts[1], got, err, want)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n < 500 {
		t.Fatalf("golden file has %d pairs", n)
	}
}

func TestParse_Refuses(t *testing.T) {
	for _, s := range []string{"", " ", "_", "---", "1.0 beta", "1.0\n", "1.0\x00", "1.0é", strings.Repeat("1", 257)} {
		if _, err := Parse(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("Parse(%q) = %v, want ErrInvalid", s, err)
		}
		if _, err := Compare(s, "1.0"); err == nil {
			t.Errorf("Compare(%q, 1.0) did not fail", s)
		}
	}
}

func TestCompareScheme(t *testing.T) {
	for _, tc := range []struct {
		aScheme int
		a       string
		bScheme int
		b       string
		want    int
	}{
		// A version renumbered under a new scheme is newer, however it reads.
		{0, "2023.1", 1, "1.0", -1},
		{1, "1.0", 0, "2023.1", 1},
		{1, "1.0", 1, "1.1", -1},
		{0, "1.1", 0, "1.1", 0},
	} {
		if got, err := CompareScheme(tc.aScheme, tc.a, tc.bScheme, tc.b); err != nil || got != tc.want {
			t.Errorf("CompareScheme(%d, %q, %d, %q) = %d, %v; want %d", tc.aScheme, tc.a, tc.bScheme, tc.b, got, err, tc.want)
		}
	}
	if _, err := CompareScheme(1, "", 0, "1.0"); err == nil {
		t.Error("CompareScheme accepted an empty version")
	}
}
