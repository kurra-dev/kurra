package tenancy

import "testing"

func TestSignaturePolicy(t *testing.T) {
	cases := []struct {
		name     string
		settings map[string]any
		want     string
	}{
		{"unset", map[string]any{}, SignatureOff},
		{"base", map[string]any{SignaturePolicyKey: "warn"}, SignatureWarn},
		{"override tightens", map[string]any{SignaturePolicyKey: "warn", SignaturePolicyOverridesKey: map[string]any{"npm": "require"}}, SignatureRequire},
		{"override cannot loosen", map[string]any{SignaturePolicyKey: "require", SignaturePolicyOverridesKey: map[string]any{"npm": "off"}}, SignatureRequire},
		{"other ecosystem ignored", map[string]any{SignaturePolicyOverridesKey: map[string]any{"pypi": "require"}}, SignatureOff},
		{"malformed is absent", map[string]any{SignaturePolicyKey: "strict"}, SignatureOff},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := SignaturePolicy(c.settings, "npm"); got != c.want {
				t.Fatalf("SignaturePolicy = %q, want %q", got, c.want)
			}
		})
	}
}

func TestMergeSignatureSetting(t *testing.T) {
	effective := map[string]any{
		SignaturePolicyKey:          "require",
		SignaturePolicyOverridesKey: map[string]any{"npm": "warn"},
	}
	mergeSignatureSetting(effective, SignaturePolicyKey, "warn")
	mergeSignatureSetting(effective, SignaturePolicyOverridesKey, map[string]any{"npm": "require", "pypi": "warn"})

	if effective[SignaturePolicyKey] != SignatureRequire {
		t.Fatalf("a looser org value replaced the tenant's stricter one: %v", effective[SignaturePolicyKey])
	}
	overrides := effective[SignaturePolicyOverridesKey].(map[string]any)
	if overrides["npm"] != SignatureRequire || overrides["pypi"] != SignatureWarn {
		t.Fatalf("overrides = %v", overrides)
	}
	if mergeSignatureSetting(effective, "other_key", "x") {
		t.Fatal("merged a key that is not a signature setting")
	}
}

func TestValidateSignatureSettings(t *testing.T) {
	if issues := ValidateSignatureSettings(map[string]any{SignaturePolicyKey: "warn", SignaturePolicyOverridesKey: map[string]any{"npm": "require"}}); len(issues) != 0 {
		t.Fatalf("valid settings rejected: %v", issues)
	}
	issues := ValidateSignatureSettings(map[string]any{SignaturePolicyKey: "strict", SignaturePolicyOverridesKey: map[string]any{"npm": 3}})
	if len(issues) != 2 {
		t.Fatalf("issues = %v, want 2", issues)
	}
}

func TestValidateSignatureFloors(t *testing.T) {
	org := map[string]any{SignaturePolicyKey: "warn", SignaturePolicyOverridesKey: map[string]any{"npm": "require"}}

	if issues := ValidateSignatureFloors(map[string]any{SignaturePolicyKey: "require"}, org); len(issues) != 0 {
		t.Fatalf("stricter tenant value rejected: %v", issues)
	}
	issues := ValidateSignatureFloors(map[string]any{
		SignaturePolicyKey:          "off",
		SignaturePolicyOverridesKey: map[string]any{"npm": "warn"},
	}, org)
	if len(issues) != 2 {
		t.Fatalf("issues = %v, want the base and the npm override", issues)
	}
}
