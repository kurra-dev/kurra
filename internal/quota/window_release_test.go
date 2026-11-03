//go:build !devquota

package quota

import "testing"

func TestWindowOverride_IgnoredInARelease(t *testing.T) {
	t.Setenv("KURRA_DEV_QUOTA_WINDOW", "6m")
	if w, ok := windowOverride(); ok {
		t.Fatalf("a release build took the window override %s", w)
	}
}
