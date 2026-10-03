package nugetpackage_test

import (
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
)

func TestValidateID(t *testing.T) {
	cases := []struct {
		id   string
		want error // nil, ErrInvalidID or ErrUnsupportedID
	}{
		{"Acme", nil},
		{"Acme.Widgets", nil},
		{"Acme.Widgets-Core_2", nil},
		{"A", nil},
		{"_a", nil},
		{"A" + strings.Repeat("b", 99), nil},
		{"A" + strings.Repeat("b", 100), nugetpackage.ErrUnsupportedID},
		{"Ünicode.Pkg", nugetpackage.ErrUnsupportedID},
		{"İ.Pkg", nugetpackage.ErrUnsupportedID},
		{"日本語", nugetpackage.ErrUnsupportedID},
		{"", nugetpackage.ErrInvalidID},
		{"Acme Widgets", nugetpackage.ErrInvalidID},
		{"Acme..Widgets", nugetpackage.ErrInvalidID},
		{".Acme", nugetpackage.ErrInvalidID},
		{"Acme.", nugetpackage.ErrInvalidID},
		{"Acme-.Widgets", nugetpackage.ErrInvalidID},
		{"../etc/passwd", nugetpackage.ErrInvalidID},
		{"Acme/Widgets", nugetpackage.ErrInvalidID},
		{"Acme\x00", nugetpackage.ErrInvalidID},
	}
	for _, tc := range cases {
		err := nugetpackage.ValidateID(tc.id)
		if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Errorf("ValidateID(%q) = %v, want %v", tc.id, err, tc.want)
		}
	}
	err := nugetpackage.ValidateID("Ünicode.Pkg")
	if err == nil || !strings.Contains(err.Error(), "kurra accepts ASCII package ids only (letters, digits, '_', separated by '.' or '-', max 100 characters)") {
		t.Errorf("the message for a non-ASCII id is %v", err)
	}
}

func TestIDKeyIsASCIILowercase(t *testing.T) {
	if got := nugetpackage.IDKey("Acme.WIDGETS-Core"); got != "acme.widgets-core" {
		t.Fatalf("IDKey = %q", got)
	}
}

func TestParseVersion(t *testing.T) {
	cases := map[string]string{
		"1.0.0":        "1.0.0",
		"1.0":          "1.0.0",
		"1":            "1.0.0",
		"1.0.0.0":      "1.0.0",
		"01.00.000":    "1.0.0",
		"1.2.3.4":      "1.2.3.4",
		"1.2.3.04":     "1.2.3.4",
		"1.0.0+meta":   "1.0.0",
		"1.0.7+r3456":  "1.0.7",
		"1.0.0-Beta":   "1.0.0-beta",
		"1.0.0-BETA.1": "1.0.0-beta.1",
		"1.0-rc.01":    "1.0.0-rc.1",
	}
	for in, want := range cases {
		got, err := nugetpackage.ParseVersion(in)
		if err != nil || got != want {
			t.Errorf("ParseVersion(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "latest", "1.0.0.0.0", "../1.0.0", "1.0.0/..", "a.b.c", "1.0.0-", "v1.0.0"} {
		if got, err := nugetpackage.ParseVersion(bad); err == nil {
			t.Errorf("ParseVersion(%q) = %q, want an error", bad, got)
		}
	}
}

func TestCompareKeys(t *testing.T) {
	ordered := []string{
		"0.0.1", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11",
		"1.0.0-rc.1", "1.0.0", "1.0.0.1", "1.0.1", "1.9.0", "1.10.0", "2.0.0-a", "2.0.0", "10.0.0",
		"99999999999999999999.0.0",
	}
	shuffled := append([]string(nil), ordered...)
	for i := range shuffled {
		j := (i*7 + 3) % len(shuffled)
		shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
	}
	sort.Slice(shuffled, func(i, j int) bool { return nugetpackage.CompareKeys(shuffled[i], shuffled[j]) < 0 })
	if strings.Join(shuffled, " ") != strings.Join(ordered, " ") {
		t.Fatalf("sorted = %v\nwant     %v", shuffled, ordered)
	}
	for _, v := range ordered {
		if nugetpackage.CompareKeys(v, v) != 0 {
			t.Errorf("CompareKeys(%q, %q) != 0", v, v)
		}
	}
}

func TestIsSemVer2(t *testing.T) {
	cases := []struct {
		version string
		ranges  []string
		want    bool
	}{
		{"1.0.0", nil, false},
		{"1.0.0-beta", nil, false},
		{"1.0.0-beta1", nil, false},
		{"1.0.0-beta.1", nil, true},
		{"1.0.0+build", nil, true},
		{"1.0.0-beta+build", nil, true},
		{"1.0.0", []string{"1.0.0"}, false},
		{"1.0.0", []string{"[1.0.0, 2.0.0)"}, false},
		{"1.0.0", []string{"[1.0.0-rc.1, 2.0.0)"}, true},
		{"1.0.0", []string{"(, 2.0.0+meta]"}, true},
		{"1.0.0", []string{"[1.0.0-rc1,2.0.0)"}, false},
	}
	for _, tc := range cases {
		var groups []nugetpackage.DependencyGroup
		for _, r := range tc.ranges {
			groups = append(groups, nugetpackage.DependencyGroup{Dependencies: []nugetpackage.Dependency{{ID: "x", Range: r}}})
		}
		if got := nugetpackage.IsSemVer2(tc.version, groups); got != tc.want {
			t.Errorf("IsSemVer2(%q, %v) = %v, want %v", tc.version, tc.ranges, got, tc.want)
		}
	}
}

func TestBlobKeyIsUnderTheRegistryPrefix(t *testing.T) {
	if got := nugetpackage.BlobKey("reg-1", "abc"); got != "reg-1/nuget/blobs/sha256/abc" {
		t.Fatalf("BlobKey = %q", got)
	}
}

func TestMetadataTypesDefault(t *testing.T) {
	if got := (nugetpackage.Metadata{}).Types(); len(got) != 1 || got[0].Name != nugetpackage.DefaultPackageType {
		t.Fatalf("Types = %+v", got)
	}
	m := nugetpackage.Metadata{PackageTypes: []nugetpackage.PackageType{{Name: "DotnetTool"}}}
	if got := m.Types(); len(got) != 1 || got[0].Name != "DotnetTool" {
		t.Fatalf("Types = %+v", got)
	}
}
