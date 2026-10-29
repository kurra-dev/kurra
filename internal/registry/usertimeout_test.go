package registry

import (
	"runtime"
	"testing"
)

// The dial control is set exactly where the platform has TCP_USER_TIMEOUT.
func TestDialControl_OnlyOnLinux(t *testing.T) {
	if got, want := DialControl != nil, runtime.GOOS == "linux"; got != want {
		t.Fatalf("DialControl set = %v on %s, want %v", got, runtime.GOOS, want)
	}
}
