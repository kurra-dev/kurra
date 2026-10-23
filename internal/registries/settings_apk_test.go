package registries_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func TestValidateSettings_Apk(t *testing.T) {
	cases := []struct {
		name     string
		kind     registries.Kind
		settings map[string]any
		ok       bool
	}{
		{"hosted nothing set", registries.KindHosted, nil, true},
		{"mirror nothing set", registries.KindMirror, nil, true},
		{"tenant signing", registries.KindHosted, map[string]any{"signing": "tenant"}, true},
		{"unknown signing mode", registries.KindHosted, map[string]any{"signing": "kurra"}, false},
		{"signing on a mirror", registries.KindMirror, map[string]any{"signing": "none"}, false},
		{"hosted architectures", registries.KindHosted, map[string]any{"architectures": []any{"x86_64", "aarch64"}}, true},
		{"hosted architectures as strings", registries.KindHosted, map[string]any{"architectures": []string{"armv7"}}, true},
		{"architecture with a slash", registries.KindHosted, map[string]any{"architectures": []any{"x86/64"}}, false},
		{"uppercase architecture", registries.KindHosted, map[string]any{"architectures": []any{"X86_64"}}, false},
		{"architectures not a list", registries.KindHosted, map[string]any{"architectures": "x86_64"}, false},
		{"architecture not a string", registries.KindHosted, map[string]any{"architectures": []any{1}}, false},
		{"hosted repositories", registries.KindHosted, map[string]any{"repositories": []any{"main", "testing"}}, true},
		{"repository with a slash", registries.KindHosted, map[string]any{"repositories": []any{"a/b"}}, false},
		{"mirror allowlists", registries.KindMirror, map[string]any{
			"branches": []any{"v3.20", "edge"}, "repositories": []any{"main", "community"}, "architectures": []any{"x86_64"},
		}, true},
		{"branch with a slash", registries.KindMirror, map[string]any{"branches": []any{"../edge"}}, false},
		{"branches on a hosted registry", registries.KindHosted, map[string]any{"branches": []any{"edge"}}, false},
		{"too many entries", registries.KindMirror, map[string]any{"architectures": tooManyEntries()}, false},
		{"unknown setting", registries.KindHosted, map[string]any{"compress": "zstd"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := registries.ValidateSettings(ecosystem.Apk, tc.kind, tc.settings)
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

func tooManyEntries() []any {
	out := make([]any, registries.MaxApkListEntries+1)
	for i := range out {
		out[i] = "x86_64"
	}
	return out
}

func TestApkSettingsAccessors(t *testing.T) {
	if got := registries.ApkSigning(nil); got != registries.SigningNone {
		t.Errorf("default signing = %q", got)
	}
	if got := registries.ApkSigning(map[string]any{"signing": "tenant"}); got != registries.SigningTenant {
		t.Errorf("signing = %q", got)
	}
	if got := registries.ApkHostedRepositories(nil); !slices.Equal(got, []string{"main"}) {
		t.Errorf("default repositories = %v", got)
	}
	if got := registries.ApkHostedArchitectures(nil); !slices.Equal(got, registries.DefaultApkArchitectures) {
		t.Errorf("default architectures = %v", got)
	}
	set := map[string]any{"architectures": []any{"armv7"}, "repositories": []any{"community"}, "branches": []any{"edge"}}
	if got := registries.ApkHostedArchitectures(set); !slices.Equal(got, []string{"armv7"}) {
		t.Errorf("architectures = %v", got)
	}
	if got := registries.ApkHostedRepositories(set); !slices.Equal(got, []string{"community"}) {
		t.Errorf("repositories = %v", got)
	}
	if got := registries.ApkBranches(set); !slices.Equal(got, []string{"edge"}) {
		t.Errorf("branches = %v", got)
	}
	if registries.ApkBranches(nil) != nil || registries.ApkMirrorRepositories(nil) != nil || registries.ApkMirrorArchitectures(nil) != nil {
		t.Error("an unset mirror allowlist should be nil")
	}
	if got := registries.ApkMirrorArchitectures(set); !slices.Equal(got, []string{"armv7"}) {
		t.Errorf("mirror architectures = %v", got)
	}
}
