package tenancy

import (
	"reflect"
	"testing"
)

func TestMatchPattern(t *testing.T) {
	for _, tc := range []struct {
		pattern, s string
		want       bool
	}{
		{"lodash", "lodash", true},
		{"lodash", "lodash-es", false},
		{"@myorg/*", "@myorg/app", true},
		{"@myorg/*", "@other/app", false},
		{"*", "anything/at/all", true},
		{"https://github.com/myorg/*", "https://github.com/myorg/repo/.github/workflows/release.yml@refs/tags/v1", true},
		{"https://github.com/myorg/*", "https://github.com/myorganization/repo", false},
		{"https://github.com/*/repo/.github/workflows/*.yml@*", "https://github.com/a/repo/.github/workflows/release.yml@refs/heads/main", true},
		{"https://github.com/*/repo/.github/workflows/*.yml@*", "https://github.com/a/repo/.github/workflows/release.yaml@refs/heads/main", false},
		{"a*b*c", "abc", true},
		{"a*b*c", "acb", false},
		{"*suffix", "has-suffix", true},
		{"prefix*", "prefix", true},
		{"", "", true},
		{"", "x", false},
	} {
		if got := MatchPattern(tc.pattern, tc.s); got != tc.want {
			t.Errorf("MatchPattern(%q, %q) = %v, want %v", tc.pattern, tc.s, got, tc.want)
		}
	}
}

func TestAttestationPolicy_OverridesOnlyTighten(t *testing.T) {
	s := map[string]any{
		AttestationPolicyKey:          "warn",
		AttestationPolicyOverridesKey: map[string]any{"npm": "require", "pypi": "off", "go": "bogus"},
	}
	for eco, want := range map[string]string{"npm": "require", "pypi": "warn", "go": "warn", "cargo": "warn"} {
		if got := AttestationPolicy(s, eco); got != want {
			t.Errorf("AttestationPolicy(%s) = %s, want %s", eco, got, want)
		}
	}
	if got := AttestationPolicy(map[string]any{}, "npm"); got != "off" {
		t.Errorf("default = %s, want off", got)
	}
}

func TestEffectiveAttestationSettings_FloorsAndLists(t *testing.T) {
	merged := map[string]any{
		AttestationPolicyKey:     "off",
		AttestationScopeKey:      []any{"@team/*"},
		AttestationPublishersKey: []any{"https://github.com/team/*"},
	}
	org := map[string]any{
		AttestationPolicyKey:     "require",
		AttestationScopeKey:      []any{"@org/*", "lodash"},
		AttestationPublishersKey: []any{"https://github.com/org/*", "https://github.com/partner/*"},
	}
	for k, v := range org {
		if !mergeAttestationSetting(merged, k, v) {
			t.Fatalf("%s was not handled", k)
		}
	}
	if got := AttestationPolicy(merged, "npm"); got != "require" {
		t.Fatalf("a tenant cannot loosen the organization's mode: %s", got)
	}
	if got := AttestationScope(merged); !reflect.DeepEqual(got, []string{"@org/*", "lodash", "@team/*"}) {
		t.Fatalf("scope = %v", got)
	}
	pubs := AttestationPublishers(merged)
	if len(pubs) != 2 {
		t.Fatalf("publisher lists = %v, want the organization's and the tenant's", pubs)
	}
	// A publisher must satisfy both lists, so the tenant narrows the organization's.
	if allowed(pubs, "https://github.com/org/repo/x") {
		t.Fatal("a publisher only the organization allows was accepted")
	}
	if allowed(pubs, "https://github.com/team/repo/x") {
		t.Fatal("a publisher only the tenant allows was accepted")
	}
}

func allowed(lists [][]string, publisher string) bool {
	for _, l := range lists {
		if !MatchesAny(l, publisher) {
			return false
		}
	}
	return true
}

func TestAttestationPublishers_FlatAndAbsent(t *testing.T) {
	if got := AttestationPublishers(map[string]any{}); got != nil {
		t.Fatalf("absent = %v", got)
	}
	if got := AttestationPublishers(map[string]any{AttestationPublishersKey: []any{}}); got != nil {
		t.Fatalf("empty = %v", got)
	}
	got := AttestationPublishers(map[string]any{AttestationPublishersKey: []any{"a", " b ", ""}})
	if !reflect.DeepEqual(got, [][]string{{"a", "b"}}) {
		t.Fatalf("flat = %v", got)
	}
	// Only the organization sets one: the merged form is one list.
	merged := map[string]any{}
	mergeAttestationSetting(merged, AttestationPublishersKey, []any{"x"})
	if got := AttestationPublishers(merged); !reflect.DeepEqual(got, [][]string{{"x"}}) {
		t.Fatalf("org only = %v", got)
	}
}

func TestValidateAttestationSettings(t *testing.T) {
	if issues := ValidateAttestationSettings(map[string]any{
		AttestationPolicyKey:          "require",
		AttestationPolicyOverridesKey: map[string]any{"npm": "warn"},
		AttestationScopeKey:           []any{"@org/*"},
		AttestationPublishersKey:      []any{"https://github.com/org/*"},
	}); len(issues) != 0 {
		t.Fatalf("valid settings rejected: %v", issues)
	}
	bad := map[string]any{
		AttestationPolicyKey:          "strict",
		AttestationPolicyOverridesKey: map[string]any{"npm": "nope"},
		AttestationScopeKey:           "not a list",
		AttestationPublishersKey:      []any{"ok", 3},
	}
	issues := ValidateAttestationSettings(bad)
	keys := map[string]bool{}
	for _, i := range issues {
		keys[i.Key] = true
	}
	for _, want := range []string{AttestationPolicyKey, AttestationPolicyOverridesKey + ".npm", AttestationScopeKey, AttestationPublishersKey} {
		if !keys[want] {
			t.Errorf("no issue for %s; got %v", want, issues)
		}
	}
	tooMany := make([]any, maxAttestationPatterns+1)
	for i := range tooMany {
		tooMany[i] = "p"
	}
	if issues := ValidateAttestationSettings(map[string]any{AttestationScopeKey: tooMany}); len(issues) != 1 {
		t.Fatalf("an oversized list was accepted: %v", issues)
	}
}

func TestValidateAttestationFloors(t *testing.T) {
	org := map[string]any{AttestationPolicyKey: "warn", AttestationPolicyOverridesKey: map[string]any{"npm": "require"}}
	if issues := ValidateAttestationFloors(map[string]any{AttestationPolicyKey: "off"}, org); len(issues) != 1 {
		t.Fatalf("a looser base: %v", issues)
	}
	if issues := ValidateAttestationFloors(map[string]any{AttestationPolicyKey: "warn", AttestationPolicyOverridesKey: map[string]any{"npm": "warn"}}, org); len(issues) != 1 {
		t.Fatalf("a looser override: %v", issues)
	}
	if issues := ValidateAttestationFloors(map[string]any{AttestationPolicyKey: "require"}, org); len(issues) != 0 {
		t.Fatalf("a stricter tenant was rejected: %v", issues)
	}
}
