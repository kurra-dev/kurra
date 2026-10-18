package rubygemshosted

import "testing"

// A requirement is written into the info document as it is, so anything that
// would break its line or field syntax is refused.
func TestIndexRequirement(t *testing.T) {
	for _, ok := range []string{">= 0", "~> 1.2", ">= 1.0&< 2.0.pre", "= 3.0.0.rc1"} {
		if !indexRequirement.MatchString(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", ">= 1.0\nevil 1.0 abc", ">= 1.0,other:>= 0", ">= 1.0|checksum:x", "1.0", ">=1.0"} {
		if indexRequirement.MatchString(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
