//go:build enterprise

package main

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/cache"
)

// An enterprise build requires its governance controls; losing one from the
// list would let the wiring forget it without a failure.
func TestRequiredControls_EnterpriseIncludesGovernance(t *testing.T) {
	have := map[cache.Control]bool{}
	for _, c := range requiredControls {
		have[c] = true
	}
	for _, c := range []cache.Control{cache.ControlBlocklist, cache.ControlMinAge, cache.ControlSignaturePolicy, cache.ControlAttestationPol, cache.ControlReputation} {
		if !have[c] {
			t.Errorf("%s is not required in an enterprise build", c)
		}
	}
}
