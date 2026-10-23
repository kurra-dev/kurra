package registries_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// A hosted PyPI, npm or Maven registry lists the signers it accepts
// attestations from; a mirror takes none (its publishers are the tenant's).
func TestValidateSettings_AttestationPublishers(t *testing.T) {
	long := strings.Repeat("a", registries.MaxAttestationPublisherLength+1)
	tooMany := make([]any, registries.MaxAttestationPublishers+1)
	for i := range tooMany {
		tooMany[i] = "https://github.com/acme/*"
	}
	cases := []struct {
		name     string
		kind     registries.Kind
		settings map[string]any
		ok       bool
	}{
		{"a list", registries.KindHosted, map[string]any{"attestation_publishers": []any{"https://github.com/acme/*"}}, true},
		{"with a policy", registries.KindHosted, map[string]any{"attestations": "require-valid", "attestation_publishers": []any{"https://github.com/acme/*"}}, true},
		{"an empty list", registries.KindHosted, map[string]any{"attestation_publishers": []any{}}, true},
		{"not a list", registries.KindHosted, map[string]any{"attestation_publishers": "https://github.com/acme/*"}, false},
		{"not strings", registries.KindHosted, map[string]any{"attestation_publishers": []any{1}}, false},
		{"a blank pattern", registries.KindHosted, map[string]any{"attestation_publishers": []any{" "}}, false},
		{"a pattern that is too long", registries.KindHosted, map[string]any{"attestation_publishers": []any{long}}, false},
		{"too many patterns", registries.KindHosted, map[string]any{"attestation_publishers": tooMany}, false},
		{"on a mirror", registries.KindMirror, map[string]any{"attestation_publishers": []any{"https://github.com/acme/*"}}, false},
	}
	for _, eco := range []string{registries.PyPI, registries.NPM, registries.Maven} {
		for _, tc := range cases {
			t.Run(eco+"/"+tc.name, func(t *testing.T) {
				err := registries.ValidateSettings(ecosystem.Ecosystem(eco), tc.kind, tc.settings)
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
}

// Other ecosystems have no such setting.
func TestValidateSettings_AttestationPublishersElsewhere(t *testing.T) {
	err := registries.ValidateSettings(registries.RPM, registries.KindHosted, map[string]any{"attestation_publishers": []any{"x"}})
	if err == nil {
		t.Fatal("a hosted rpm registry accepted attestation_publishers")
	}
}

func TestAttestationPublishers(t *testing.T) {
	if got := registries.AttestationPublishers(nil); got != nil {
		t.Errorf("unset = %v, want none", got)
	}
	if got := registries.AttestationPublishers(map[string]any{"attestation_publishers": []any{" https://github.com/acme/* ", "", 3, "b"}}); !slices.Equal(got, []string{"https://github.com/acme/*", "b"}) {
		t.Errorf("trimmed list = %v", got)
	}
	if got := registries.AttestationPublishers(map[string]any{"attestation_publishers": []string{"a"}}); !slices.Equal(got, []string{"a"}) {
		t.Errorf("a []string = %v", got)
	}
}
