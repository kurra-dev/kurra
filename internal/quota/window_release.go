//go:build !devquota

package quota

import "time"

// windowOverride is never set in a release build; see window_devquota.go.
func windowOverride() (time.Duration, bool) { return 0, false }
