package registries_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// The module passthrough policy is a setting of Terraform mirrors only, with
// fixed values.
func TestValidateSettings_Terraform(t *testing.T) {
	cases := []struct {
		name     string
		kind     registries.Kind
		settings map[string]any
		ok       bool
	}{
		{"block on a mirror", registries.KindMirror, map[string]any{"module_passthrough": "block"}, true},
		{"allow on a mirror", registries.KindMirror, map[string]any{"module_passthrough": "allow"}, true},
		{"none", registries.KindMirror, nil, true},
		{"hosted with none", registries.KindHosted, nil, true},
		{"unknown policy", registries.KindMirror, map[string]any{"module_passthrough": "deny"}, false},
		{"not a string", registries.KindMirror, map[string]any{"module_passthrough": true}, false},
		{"unknown setting", registries.KindMirror, map[string]any{"unknown": "x"}, false},
		{"on a hosted registry", registries.KindHosted, map[string]any{"module_passthrough": "block"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := registries.ValidateSettings(ecosystem.Terraform, tc.kind, tc.settings)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok = %v", err, tc.ok)
			}
		})
	}
}

func TestModulePassthroughDefault(t *testing.T) {
	if got := registries.ModulePassthrough(nil); got != registries.ModulePassthroughAllow {
		t.Errorf("default = %q, want allow", got)
	}
	if got := registries.ModulePassthrough(map[string]any{"module_passthrough": "block"}); got != registries.ModulePassthroughBlock {
		t.Errorf("policy = %q, want block", got)
	}
}
