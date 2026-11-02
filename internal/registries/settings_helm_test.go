package registries_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// A Helm registry is an OCI registry (on its hostname) when it says so at
// creation, and a hosted one has the garbage collection settings of its OCI
// content.
func TestValidateSettings_Helm(t *testing.T) {
	cases := []struct {
		name     string
		kind     registries.Kind
		settings map[string]any
		ok       bool
	}{
		{"none", registries.KindHosted, nil, true},
		{"oci on a hosted registry", registries.KindHosted, map[string]any{"oci": true}, true},
		{"oci on a mirror", registries.KindMirror, map[string]any{"oci": true}, true},
		{"oci off", registries.KindHosted, map[string]any{"oci": false}, true},
		{"oci as text", registries.KindHosted, map[string]any{"oci": "yes"}, false},
		{"grace on a hosted registry", registries.KindHosted, map[string]any{"oci": true, "gc_grace_hours": float64(48)}, true},
		{"untagged days on a hosted registry", registries.KindHosted, map[string]any{"untagged_retention_days": float64(14)}, true},
		{"grace on a mirror", registries.KindMirror, map[string]any{"gc_grace_hours": float64(48)}, false},
		{"grace of zero", registries.KindHosted, map[string]any{"gc_grace_hours": float64(0)}, false},
		{"verify on a hosted registry", registries.KindHosted, map[string]any{"signature_policy": "verify"}, true},
		{"require on a hosted OCI registry", registries.KindHosted, map[string]any{"oci": true, "signature_policy": "require"}, true},
		{"an unknown signature policy", registries.KindHosted, map[string]any{"signature_policy": "optional"}, false},
		{"a signature policy that is not text", registries.KindHosted, map[string]any{"signature_policy": true}, false},
		{"a signature policy on a mirror", registries.KindMirror, map[string]any{"signature_policy": "verify"}, false},
		{"unknown setting", registries.KindHosted, map[string]any{"blob_fetch_mode": "cache_first"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := registries.ValidateSettings(ecosystem.Helm, tc.kind, tc.settings)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok = %v", err, tc.ok)
			}
		})
	}
}

func TestHelmAddressingFollowsTheOCISetting(t *testing.T) {
	if a, ok := registries.AddressingFor(ecosystem.Helm, map[string]any{"oci": true}); !ok || a != registries.AddressingHostname {
		t.Fatalf("OCI Helm registry: %q %v", a, ok)
	}
	if a, ok := registries.AddressingFor(ecosystem.Helm, nil); !ok || a != registries.AddressingPath {
		t.Fatalf("classic Helm registry: %q %v", a, ok)
	}
}
