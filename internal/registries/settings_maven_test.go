package registries_test

import (
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// The version policy and signature policy are settings of hosted Maven
// registries only, with fixed values.
func TestValidateSettings_Maven(t *testing.T) {
	cases := []struct {
		name     string
		kind     registries.Kind
		settings map[string]any
		ok       bool
	}{
		{"release only", registries.KindHosted, map[string]any{"version_policy": "release"}, true},
		{"both set", registries.KindHosted, map[string]any{"version_policy": "snapshot", "signature_policy": "require"}, true},
		{"verify", registries.KindHosted, map[string]any{"signature_policy": "verify"}, true},
		{"attestations", registries.KindHosted, map[string]any{"attestations": "require-valid"}, true},
		{"unknown attestations", registries.KindHosted, map[string]any{"attestations": "require"}, false},
		{"attestations on a mirror", registries.KindMirror, map[string]any{"attestations": "accept"}, false},
		{"none", registries.KindHosted, nil, true},
		{"unknown version policy", registries.KindHosted, map[string]any{"version_policy": "latest"}, false},
		{"unknown signature policy", registries.KindHosted, map[string]any{"signature_policy": "optional"}, false},
		{"not a string", registries.KindHosted, map[string]any{"signature_policy": 3}, false},
		{"unknown setting", registries.KindHosted, map[string]any{"unknown": "x"}, false},
		{"on a mirror", registries.KindMirror, map[string]any{"version_policy": "release"}, false},
		{"mirror with none", registries.KindMirror, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := registries.ValidateSettings(ecosystem.Maven, tc.kind, tc.settings)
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

func TestMavenPolicyDefaults(t *testing.T) {
	if got := registries.MavenVersionPolicy(nil); got != registries.VersionPolicyMixed {
		t.Errorf("default version policy = %q, want mixed", got)
	}
	if got := registries.MavenSignaturePolicy(map[string]any{}); got != registries.SignaturePolicyVerify {
		t.Errorf("default signature policy = %q, want verify", got)
	}
	if got := registries.MavenVersionPolicy(map[string]any{"version_policy": "release"}); got != "release" {
		t.Errorf("version policy = %q", got)
	}
}
