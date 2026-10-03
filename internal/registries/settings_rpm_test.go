package registries_test

import (
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
)

// The signing mode is a setting of hosted RPM registries only, with fixed
// values.
func TestValidateSettings_RPM(t *testing.T) {
	cases := []struct {
		name     string
		kind     registries.Kind
		settings map[string]any
		ok       bool
	}{
		{"tenant signing", registries.KindHosted, map[string]any{"signing": "tenant"}, true},
		{"no signing", registries.KindHosted, map[string]any{"signing": "none"}, true},
		{"nothing set", registries.KindHosted, nil, true},
		{"unknown mode", registries.KindHosted, map[string]any{"signing": "kurra"}, false},
		{"not a string", registries.KindHosted, map[string]any{"signing": true}, false},
		{"unknown setting", registries.KindHosted, map[string]any{"compress": "zstd"}, false},
		{"on a mirror", registries.KindMirror, map[string]any{"signing": "tenant"}, false},
		{"mirror with none", registries.KindMirror, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := registries.ValidateSettings(registries.RPM, tc.kind, tc.settings)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok = %v", err, tc.ok)
			}
			var settingsErr *registries.SettingsError
			if err != nil && !errors.As(err, &settingsErr) {
				t.Fatalf("err = %T, want *SettingsError", err)
			}
		})
	}
}

func TestRPMSigningDefault(t *testing.T) {
	if got := registries.RPMSigning(nil); got != registries.SigningNone {
		t.Errorf("default signing = %q, want none", got)
	}
	if got := registries.RPMSigning(map[string]any{"signing": "tenant"}); got != registries.SigningTenant {
		t.Errorf("signing = %q, want tenant", got)
	}
}
