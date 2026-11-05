package catalog

import (
	"errors"
	"slices"
	"testing"
)

func TestHostedEcosystem(t *testing.T) {
	for in, want := range map[string]string{
		"npm":           "npm-published",
		"npm-published": "npm-published",
		"maven":         "maven-published",
		"docker":        "docker-published",
		"published":     "published-published",
	} {
		if got := HostedEcosystem(in); got != want {
			t.Errorf("HostedEcosystem(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitEcosystem(t *testing.T) {
	for _, tc := range []struct {
		in         string
		ecosystem  string
		wantHosted bool
	}{
		{"npm", "npm", false},
		{"npm-published", "npm", true},
		{"pypi-published", "pypi", true},
		{"docker", "docker", false},
		{"-published", "-published", false},
		{"", "", false},
		{"published", "published", false},
	} {
		ecosystem, hosted := SplitEcosystem(tc.in)
		if ecosystem != tc.ecosystem || hosted != tc.wantHosted {
			t.Errorf("SplitEcosystem(%q) = %q, %v; want %q, %v", tc.in, ecosystem, hosted, tc.ecosystem, tc.wantHosted)
		}
	}
}

func TestAddressedEcosystem(t *testing.T) {
	for _, tc := range []struct {
		ecosystem string
		hosted    bool
		want      string
	}{
		{"npm", false, "npm"},
		{"npm", true, "npm-published"},
		{"", true, ""},
	} {
		got, err := AddressedEcosystem(tc.ecosystem, tc.hosted)
		if err != nil || got != tc.want {
			t.Errorf("AddressedEcosystem(%q, %v) = %q, %v; want %q", tc.ecosystem, tc.hosted, got, err, tc.want)
		}
	}
	for _, hosted := range []bool{false, true} {
		if _, err := AddressedEcosystem("npm-published", hosted); !errors.Is(err, ErrHostedSuffix) {
			t.Errorf("AddressedEcosystem(npm-published, %v) err = %v, want ErrHostedSuffix", hosted, err)
		}
	}
}

func TestFilterEcosystems(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name       string
		ecosystems []string
		hosted     *bool
		want       []string
	}{
		{"nothing", nil, nil, nil},
		{"both", []string{"npm", "pypi"}, nil, []string{"npm", "npm-published", "pypi", "pypi-published"}},
		{"hosted only", []string{"npm"}, &yes, []string{"npm-published"}},
		{"mirrors only", []string{"npm"}, &no, []string{"npm"}},
	} {
		got, err := FilterEcosystems(tc.ecosystems, tc.hosted)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: FilterEcosystems = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}

	every, err := FilterEcosystems(nil, &yes)
	if err != nil || !slices.Contains(every, "npm-published") || !slices.Contains(every, "docker-published") || slices.Contains(every, "npm") {
		t.Errorf("FilterEcosystems(nil, hosted) = %v, %v; want every ecosystem's hosted id", every, err)
	}
	if _, err := FilterEcosystems([]string{"npm-published"}, nil); !errors.Is(err, ErrHostedSuffix) {
		t.Errorf("FilterEcosystems(npm-published) err = %v, want ErrHostedSuffix", err)
	}
}
