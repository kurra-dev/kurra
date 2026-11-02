//go:build devquota

package quota

import (
	"testing"
	"time"
)

func TestWindowOverride(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  time.Duration
		ok    bool
	}{{"6m", 6 * time.Minute, true}, {"", 0, false}, {"soon", 0, false}, {"-1m", 0, false}} {
		t.Setenv("KURRA_DEV_QUOTA_WINDOW", tc.value)
		if w, ok := windowOverride(); w != tc.want || ok != tc.ok {
			t.Errorf("%q: %s, %v; want %s, %v", tc.value, w, ok, tc.want, tc.ok)
		}
	}
}
