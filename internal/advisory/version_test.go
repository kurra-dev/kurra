package advisory_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/advisory"
)

func TestIsExactVersion(t *testing.T) {
	cases := []struct {
		version string
		exact   bool
	}{
		{"4.17.4", true},
		{"0.0.1", true},
		{"1.0.0-beta.1", true},
		{"1.0.0-0", true},
		{"1.0.0+build.5", true},
		{"1.0.0-rc.1+build.5", true},

		{"^4.0.0", false},
		{"~4.0.0", false},
		{">=1.2.3", false},
		{"<4.17.21", false},
		{"*", false},
		{"1.2.x", false},
		{"1.2.3 - 2.0.0", false},
		{"1.2.3 || 2.0.0", false},
		{"", false},
		{"latest", false},
	}
	for _, c := range cases {
		if got := advisory.IsExactVersion(c.version); got != c.exact {
			t.Errorf("IsExactVersion(%q) = %v, want %v", c.version, got, c.exact)
		}
	}
}
