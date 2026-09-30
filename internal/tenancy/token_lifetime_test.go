package tenancy

import "testing"

func TestEffectiveSettings_TokenMaxLifetime_Ceiling(t *testing.T) {
	k := TokenMaxLifetimeDaysKey
	cases := []struct {
		name        string
		tenant, org map[string]any
		want        any
	}{
		{"org only", nil, map[string]any{k: 30.0}, 30.0},
		{"tenant only", map[string]any{k: 14.0}, nil, 14.0},
		{"tenant lower wins", map[string]any{k: 14.0}, map[string]any{k: 30.0}, 14.0},
		{"tenant higher capped to org", map[string]any{k: 90.0}, map[string]any{k: 30.0}, 30.0},
		{"malformed org falls back to tenant", map[string]any{k: 14.0}, map[string]any{k: "x"}, 14.0},
		{"neither", nil, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := effectiveSettingsFor(t, tc.tenant, tc.org)[k]
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTokenMaxLifetime(t *testing.T) {
	if _, ok := TokenMaxLifetime(map[string]any{}); ok {
		t.Fatal("unset must mean no policy")
	}
	if _, ok := TokenMaxLifetime(map[string]any{TokenMaxLifetimeDaysKey: 0.0}); ok {
		t.Fatal("non-positive must mean no policy")
	}
	d, ok := TokenMaxLifetime(map[string]any{TokenMaxLifetimeDaysKey: 14.0})
	if !ok || d.Hours() != 14*24 {
		t.Fatalf("got %v, %v", d, ok)
	}
}

func TestValidateTokenCeiling(t *testing.T) {
	k := TokenMaxLifetimeDaysKey
	if c, v := ValidateTokenCeiling(map[string]any{k: 60.0}, map[string]any{k: 30.0}); !v || c != 30 {
		t.Fatalf("above ceiling: got %v, %v", c, v)
	}
	if _, v := ValidateTokenCeiling(map[string]any{k: 30.0}, map[string]any{k: 30.0}); v {
		t.Fatal("equal to ceiling is allowed")
	}
	if _, v := ValidateTokenCeiling(map[string]any{k: 60.0}, map[string]any{}); v {
		t.Fatal("no org ceiling means no violation")
	}
}

func TestValidateTokenLifetimeSetting(t *testing.T) {
	k := TokenMaxLifetimeDaysKey
	for _, ok := range []map[string]any{{}, {k: nil}, {k: 7.0}} {
		if !ValidateTokenLifetimeSetting(ok) {
			t.Fatalf("%v should be valid", ok)
		}
	}
	for _, bad := range []map[string]any{{k: 0.0}, {k: -1.0}, {k: "30"}, {k: true}} {
		if ValidateTokenLifetimeSetting(bad) {
			t.Fatalf("%v should be invalid", bad)
		}
	}
}
