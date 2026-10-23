package registries_test

import (
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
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
		{"osv release on a mirror", registries.KindMirror, map[string]any{"osv_release": "Rocky Linux:9"}, true},
		{"osv release for AlmaLinux", registries.KindMirror, map[string]any{"osv_release": "AlmaLinux:8"}, true},
		{"osv release for SUSE", registries.KindMirror, map[string]any{"osv_release": "SUSE:Linux Enterprise Server 12 SP5"}, true},
		{"osv release for a SUSE module", registries.KindMirror, map[string]any{"osv_release": "SUSE:Linux Enterprise Module for Basesystem 15 SP6"}, true},
		{"osv release for SUSE LTSS", registries.KindMirror, map[string]any{"osv_release": "SUSE:Linux Enterprise Server 15 SP3-LTSS"}, true},
		{"osv release for openSUSE Leap", registries.KindMirror, map[string]any{"osv_release": "openSUSE:Leap 15.6"}, true},
		{"osv release for openSUSE Tumbleweed", registries.KindMirror, map[string]any{"osv_release": "openSUSE:Tumbleweed"}, true},
		{"osv release for SUSE without a product", registries.KindMirror, map[string]any{"osv_release": "SUSE:"}, false},
		{"osv release for Red Hat is not offered", registries.KindMirror, map[string]any{"osv_release": "Red Hat:enterprise_linux:9::appstream"}, false},
		{"osv release must be an RPM distro", registries.KindMirror, map[string]any{"osv_release": "Debian:12"}, false},
		{"osv release must be text", registries.KindMirror, map[string]any{"osv_release": 9}, false},
		{"osv release on a hosted registry", registries.KindHosted, map[string]any{"osv_release": "Rocky Linux:9"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := registries.ValidateSettings(ecosystem.RPM, tc.kind, tc.settings)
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
