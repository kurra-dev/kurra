package app

import (
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
)

// A gateway with nothing wired must not pass: the error names every control
// the edition requires, so the missing assignment is easy to find.
func TestVerifyControls_AnUnwiredGatewayFailsAndNamesWhatIsMissing(t *testing.T) {
	gw := cache.New(registry.NewManager(), nil)
	err := verifyControls(gw, baseRequiredControls)
	if err == nil {
		t.Fatal("a gateway with no controls passed verification")
	}
	for _, c := range baseRequiredControls {
		if !strings.Contains(err.Error(), string(c)) {
			t.Errorf("error %q does not name %s", err, c)
		}
	}
}

func TestVerifyControls_NothingRequiredPasses(t *testing.T) {
	if err := verifyControls(cache.New(registry.NewManager(), nil), nil); err != nil {
		t.Fatal(err)
	}
}

// Every edition requires the controls that exist in every edition.
func TestRequiredControls_IncludeTheOnesEveryEditionWires(t *testing.T) {
	have := map[cache.Control]bool{}
	for _, c := range baseRequiredControls {
		have[c] = true
	}
	for _, c := range []cache.Control{cache.ControlSettings, cache.ControlCatalog, cache.ControlRefusalIndex, cache.ControlSignatureRecords} {
		if !have[c] {
			t.Errorf("%s is not required", c)
		}
	}
}
