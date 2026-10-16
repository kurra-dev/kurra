package catalog

import "testing"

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
