package registries_test

import (
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// The attestations policy is the one setting of a hosted npm registry.
func TestValidateSettings_NPM(t *testing.T) {
	cases := []struct {
		name     string
		kind     registries.Kind
		settings map[string]any
		ok       bool
	}{
		{"ignore", registries.KindHosted, map[string]any{"attestations": "ignore"}, true},
		{"accept", registries.KindHosted, map[string]any{"attestations": "accept"}, true},
		{"require-valid", registries.KindHosted, map[string]any{"attestations": "require-valid"}, true},
		{"none", registries.KindHosted, nil, true},
		{"unknown policy", registries.KindHosted, map[string]any{"attestations": "require"}, false},
		{"not a string", registries.KindHosted, map[string]any{"attestations": true}, false},
		{"unknown setting", registries.KindHosted, map[string]any{"unknown": "x"}, false},
		{"on a mirror", registries.KindMirror, map[string]any{"attestations": "accept"}, false},
		{"mirror with none", registries.KindMirror, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := registries.ValidateSettings(ecosystem.NPM, tc.kind, tc.settings)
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
