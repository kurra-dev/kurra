package tenancy

import (
	"testing"
	"time"
)

func TestEffectiveSettings_MinAgeDays_LargerWins(t *testing.T) {
	k := MinAgeDaysKey
	cases := []struct {
		name        string
		tenant, org map[string]any
		want        any
	}{
		{"org only", nil, map[string]any{k: 7.0}, 7.0},
		{"tenant only", map[string]any{k: 14.0}, nil, 14.0},
		{"tenant stricter", map[string]any{k: 14.0}, map[string]any{k: 7.0}, 14.0},
		{"tenant looser raised to org floor", map[string]any{k: 3.0}, map[string]any{k: 7.0}, 7.0},
		{"tenant zero raised to org floor", map[string]any{k: 0.0}, map[string]any{k: 7.0}, 7.0},
		{"malformed org falls back to tenant", map[string]any{k: 14.0}, map[string]any{k: "x"}, 14.0},
		{"negative org falls back to tenant", map[string]any{k: 14.0}, map[string]any{k: -1.0}, 14.0},
		{"malformed tenant yields org", map[string]any{k: "x"}, map[string]any{k: 7.0}, 7.0},
		{"neither", nil, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := effectiveSettingsFor(t, tc.tenant, tc.org)[k]; got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEffectiveSettings_MinAgeOverrides_PerEcosystemMax(t *testing.T) {
	k := MinAgeOverridesKey
	tenant := map[string]any{k: map[string]any{"npm": 3.0, "pypi": 30.0}}
	org := map[string]any{k: map[string]any{"npm": 14.0, "cargo": 5.0, "go": "x"}}
	got, _ := effectiveSettingsFor(t, tenant, org)[k].(map[string]any)
	want := map[string]any{"npm": 14.0, "pypi": 30.0, "cargo": 5.0}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for eco, d := range want {
		if got[eco] != d {
			t.Fatalf("%s: got %v, want %v", eco, got[eco], d)
		}
	}
	if len(tenant[k].(map[string]any)) != 2 {
		t.Fatal("merge must not mutate the tenant's own settings")
	}
}

func TestEffectiveSettings_MinAgeEnums_StrictestWins(t *testing.T) {
	cases := []struct {
		key, tenant, org string
		want             any
	}{
		{MinAgeUnknownActionKey, "", "block", "block"},
		{MinAgeUnknownActionKey, "allow", "block", "block"},
		{MinAgeUnknownActionKey, "block", "allow", "block"},
		{MinAgeUnknownActionKey, "", "allow", "allow"},
		{MinAgeUnknownActionKey, "allow", "allow", "allow"},
		{MinAgeUnknownActionKey, "allow", "bogus", "allow"},
		{MinAgeSecurityFixBypassKey, "auto", "off", "off"},
		{MinAgeSecurityFixBypassKey, "off", "auto", "off"},
		{MinAgeSecurityFixBypassKey, "", "auto", "auto"},
		{MinAgeSecurityFixBypassKey, "auto", "auto", "auto"},
	}
	for _, tc := range cases {
		tenant, org := map[string]any{}, map[string]any{tc.key: tc.org}
		if tc.tenant != "" {
			tenant[tc.key] = tc.tenant
		}
		if got := effectiveSettingsFor(t, tenant, org)[tc.key]; got != tc.want {
			t.Errorf("%s tenant=%q org=%q: got %v, want %v", tc.key, tc.tenant, tc.org, got, tc.want)
		}
	}
}

func TestMinAge(t *testing.T) {
	s := map[string]any{
		MinAgeDaysKey:      7.0,
		MinAgeOverridesKey: map[string]any{"npm": 14.0, "pypi": 2.0},
	}
	if p := MinAge(s, "npm"); p.Age != 14*24*time.Hour {
		t.Fatalf("npm override tightens: %v", p.Age)
	}
	if p := MinAge(s, "pypi"); p.Age != 7*24*time.Hour {
		t.Fatalf("an override below the base is ignored: %v", p.Age)
	}
	if p := MinAge(s, "cargo"); p.Age != 7*24*time.Hour {
		t.Fatalf("base applies to other ecosystems: %v", p.Age)
	}
	if p := MinAge(map[string]any{}, "npm"); p.Age != 7*24*time.Hour || !p.BlockUnknown || !p.SecurityFixBypass || p.FirstSeenFloor {
		t.Fatalf("defaults: %+v", p)
	}
	if p := MinAge(map[string]any{MinAgeDaysKey: 0.0}, "npm"); p.Age != 0 {
		t.Fatalf("an explicit 0 turns the policy off: %+v", p)
	}
	p := MinAge(map[string]any{MinAgeUnknownActionKey: "allow", MinAgeSecurityFixBypassKey: "auto"}, "npm")
	if p.BlockUnknown || !p.SecurityFixBypass {
		t.Fatalf("explicit values: %+v", p)
	}
}

func TestMinAge_FirstSeenFloorDefaultsOff(t *testing.T) {
	if MinAge(map[string]any{}, "go").FirstSeenFloor {
		t.Fatal("the first-seen floor must be off unless the organization enforces it")
	}
	if !MinAge(map[string]any{MinAgeFirstSeenKey: MinAgeFirstSeenEnforce}, "go").FirstSeenFloor {
		t.Fatal("enforce must keep the floor on")
	}
	if MinAge(map[string]any{MinAgeFirstSeenKey: MinAgeFirstSeenOff}, "go").FirstSeenFloor {
		t.Fatal("off must turn the floor off")
	}
	if MinAge(map[string]any{MinAgeFirstSeenKey: "bogus"}, "go").FirstSeenFloor {
		t.Fatal("an unrecognised value must mean the default, off")
	}
}

func TestEffectiveSettings_MinAgeFirstSeenIsOrganizationOnly(t *testing.T) {
	k := MinAgeFirstSeenKey
	cases := []struct {
		name        string
		tenant, org map[string]any
		want        any
	}{
		{"tenant cannot turn it off", map[string]any{k: "off"}, nil, nil},
		{"tenant cannot turn it off over an org enforce", map[string]any{k: "off"}, map[string]any{k: "enforce"}, "enforce"},
		{"org turns it off", nil, map[string]any{k: "off"}, "off"},
		{"org off is not lifted by a tenant enforce", map[string]any{k: "enforce"}, map[string]any{k: "off"}, "off"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := effectiveSettingsFor(t, tc.tenant, tc.org)[k]; got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestValidateMinAgeSettings(t *testing.T) {
	if got := ValidateMinAgeSettings(map[string]any{
		MinAgeDaysKey:              7.0,
		MinAgeOverridesKey:         map[string]any{"npm": 14.0},
		MinAgeUnknownActionKey:     "block",
		MinAgeSecurityFixBypassKey: "auto",
	}); len(got) != 0 {
		t.Fatalf("valid settings rejected: %v", got)
	}
	bad := ValidateMinAgeSettings(map[string]any{
		MinAgeDaysKey:              -1.0,
		MinAgeOverridesKey:         map[string]any{"npm": "x"},
		MinAgeUnknownActionKey:     "maybe",
		MinAgeSecurityFixBypassKey: "approval",
	})
	if len(bad) != 4 {
		t.Fatalf("want 4 issues, got %v", bad)
	}
	if got := ValidateMinAgeSettings(map[string]any{MinAgeOverridesKey: "npm"}); len(got) != 1 {
		t.Fatalf("non-map overrides: %v", got)
	}
}

func TestValidateMinAgeFloors(t *testing.T) {
	org := map[string]any{
		MinAgeDaysKey:              7.0,
		MinAgeOverridesKey:         map[string]any{"npm": 14.0},
		MinAgeUnknownActionKey:     "block",
		MinAgeSecurityFixBypassKey: "off",
	}
	ok := map[string]any{
		MinAgeDaysKey:      7.0,
		MinAgeOverridesKey: map[string]any{"npm": 14.0, "pypi": 30.0},
	}
	if got := ValidateMinAgeFloors(ok, org); len(got) != 0 {
		t.Fatalf("at-floor settings rejected: %v", got)
	}
	bad := map[string]any{
		MinAgeDaysKey:              3.0,
		MinAgeOverridesKey:         map[string]any{"npm": 10.0, "pypi": 5.0},
		MinAgeUnknownActionKey:     "allow",
		MinAgeSecurityFixBypassKey: "auto",
	}
	// days, npm and pypi overrides, and both enums
	if got := ValidateMinAgeFloors(bad, org); len(got) != 5 {
		t.Fatalf("want 5 violations, got %v", got)
	}
	if got := ValidateMinAgeFloors(bad, map[string]any{}); len(got) != 0 {
		t.Fatalf("no org floor means no violation: %v", got)
	}
}

// An organization that requires an age and leaves the unknown action unset
// runs on its strict default, and a tenant may not be looser than that. The
// security-fix bypass defaults to auto, so only an organization that sets it
// off holds its tenants to off.
func TestMinAge_OrganizationAgeHoldsTheStrictDefaults(t *testing.T) {
	loose := map[string]any{MinAgeUnknownActionKey: MinAgeActionAllow, MinAgeSecurityFixBypassKey: MinAgeBypassAuto}
	for name, tc := range map[string]struct {
		org                     map[string]any
		blockUnknown, fixBypass bool
		issues                  int
	}{
		"days":                 {map[string]any{MinAgeDaysKey: 14.0}, true, true, 1},
		"one ecosystem":        {map[string]any{MinAgeOverridesKey: map[string]any{"npm": 14.0}}, true, true, 1},
		"days, malformed enum": {map[string]any{MinAgeDaysKey: 14.0, MinAgeUnknownActionKey: "bogus"}, true, true, 1},
		"days, bypass off":     {map[string]any{MinAgeDaysKey: 14.0, MinAgeSecurityFixBypassKey: MinAgeBypassOff}, true, false, 2},
		"days, allows unknown": {map[string]any{MinAgeDaysKey: 14.0, MinAgeUnknownActionKey: MinAgeActionAllow}, false, true, 0},
		"days, allows both":    {map[string]any{MinAgeDaysKey: 14.0, MinAgeUnknownActionKey: MinAgeActionAllow, MinAgeSecurityFixBypassKey: MinAgeBypassAuto}, false, true, 0},
		"no age":               {map[string]any{MinAgeDaysKey: 0.0, MinAgeOverridesKey: map[string]any{"npm": 0.0}}, false, true, 0},
		"nothing set":          {nil, false, true, 0},
	} {
		t.Run(name, func(t *testing.T) {
			p := MinAge(effectiveSettingsFor(t, loose, tc.org), "npm")
			if p.BlockUnknown != tc.blockUnknown || p.SecurityFixBypass != tc.fixBypass {
				t.Errorf("effective policy = %+v, want block unknown %v, fix bypass %v", p, tc.blockUnknown, tc.fixBypass)
			}
			if got := ValidateMinAgeFloors(loose, tc.org); len(got) != tc.issues {
				t.Errorf("issues = %v, want %d", got, tc.issues)
			}
		})
	}
}
