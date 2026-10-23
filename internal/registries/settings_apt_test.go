package registries_test

import (
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func TestValidateSettings_Apt(t *testing.T) {
	cases := []struct {
		name     string
		kind     registries.Kind
		settings map[string]any
		ok       bool
	}{
		{"nothing set", registries.KindHosted, nil, true},
		{"tenant signing", registries.KindHosted, map[string]any{"signing": "tenant"}, true},
		{"unknown signing mode", registries.KindHosted, map[string]any{"signing": "kurra"}, false},
		{"architectures from JSON", registries.KindHosted, map[string]any{"architectures": []any{"amd64", "arm64"}}, true},
		{"architectures as strings", registries.KindHosted, map[string]any{"architectures": []string{"amd64"}}, true},
		{"all is not concrete", registries.KindHosted, map[string]any{"architectures": []any{"all"}}, false},
		{"source is not an architecture", registries.KindHosted, map[string]any{"architectures": []any{"source"}}, false},
		{"architecture with a slash", registries.KindHosted, map[string]any{"architectures": []any{"amd/64"}}, false},
		{"architectures not a list", registries.KindHosted, map[string]any{"architectures": "amd64"}, false},
		{"architecture not a string", registries.KindHosted, map[string]any{"architectures": []any{1}}, false},
		{"origin and label", registries.KindHosted, map[string]any{"origin": "Acme", "label": "Acme apt"}, true},
		{"empty origin", registries.KindHosted, map[string]any{"origin": ""}, false},
		{"label with a newline", registries.KindHosted, map[string]any{"label": "a\nb: c"}, false},
		{"valid until in days", registries.KindHosted, map[string]any{"valid_until_days": float64(14)}, true},
		{"valid until zero", registries.KindHosted, map[string]any{"valid_until_days": 0}, false},
		{"valid until too long", registries.KindHosted, map[string]any{"valid_until_days": 400}, false},
		{"valid until fractional", registries.KindHosted, map[string]any{"valid_until_days": 1.5}, false},
		{"unknown setting", registries.KindHosted, map[string]any{"compress": "zstd"}, false},
		{"mirror with none", registries.KindMirror, nil, true},
		{"setting on a mirror", registries.KindMirror, map[string]any{"origin": "x"}, false},
		{"osv release on a mirror", registries.KindMirror, map[string]any{"osv_release": "Debian:12"}, true},
		{"osv release for Ubuntu", registries.KindMirror, map[string]any{"osv_release": "Ubuntu:22.04:LTS"}, true},
		{"osv release for an interim Ubuntu", registries.KindMirror, map[string]any{"osv_release": "Ubuntu:25.10"}, true},
		{"osv release for Ubuntu Pro", registries.KindMirror, map[string]any{"osv_release": "Ubuntu:Pro:18.04:LTS"}, true},
		{"osv release for an Ubuntu codename", registries.KindMirror, map[string]any{"osv_release": "Ubuntu:jammy"}, false},
		{"osv release must be a Debian or Ubuntu release", registries.KindMirror, map[string]any{"osv_release": "Alpine:v3.20"}, false},
		{"osv release must be text", registries.KindMirror, map[string]any{"osv_release": 12}, false},
		{"osv release on a hosted registry", registries.KindHosted, map[string]any{"osv_release": "Debian:12"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := registries.ValidateSettings(ecosystem.Apt, tc.kind, tc.settings)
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

func TestAptSettingsAccessors(t *testing.T) {
	reg := registries.Registry{Slug: "acme-prod", Settings: map[string]any{}}
	if o, l := registries.AptOriginLabel(reg); o != "acme-prod" || l != "acme-prod" {
		t.Errorf("default origin and label = %q, %q, want the slug", o, l)
	}
	reg.Settings = map[string]any{"origin": "Acme", "label": "Acme Packages", "valid_until_days": float64(7), "architectures": []any{"amd64", "arm64"}}
	if o, l := registries.AptOriginLabel(reg); o != "Acme" || l != "Acme Packages" {
		t.Errorf("origin and label = %q, %q", o, l)
	}
	if got := registries.AptValidUntilDays(reg.Settings); got != 7 {
		t.Errorf("valid until days = %d", got)
	}
	if got := registries.AptValidUntilDays(nil); got != 0 {
		t.Errorf("default valid until days = %d, want 0", got)
	}
	if got := registries.AptArchitectures(reg.Settings); len(got) != 2 || got[0] != "amd64" {
		t.Errorf("architectures = %v", got)
	}
	if got := registries.AptSigning(nil); got != registries.SigningNone {
		t.Errorf("default signing = %q", got)
	}
}
