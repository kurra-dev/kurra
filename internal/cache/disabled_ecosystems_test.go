package cache

import "testing"

func TestIsEcosystemDisabled_DefaultsToFalse(t *testing.T) {
	if IsEcosystemDisabled(nil, "npm") {
		t.Fatal("nil settings: got disabled, want enabled (safe default)")
	}
	if IsEcosystemDisabled(map[string]any{}, "npm") {
		t.Fatal("empty settings: got disabled, want enabled (safe default)")
	}
}

func TestIsEcosystemDisabled_MatchesOnlyListedEcosystems(t *testing.T) {
	settings := map[string]any{"disabled_ecosystems": []any{"npm", "pypi"}}
	if !IsEcosystemDisabled(settings, "npm") {
		t.Fatal("npm: got enabled, want disabled (listed)")
	}
	if !IsEcosystemDisabled(settings, "pypi") {
		t.Fatal("pypi: got enabled, want disabled (listed)")
	}
	if IsEcosystemDisabled(settings, "maven") {
		t.Fatal("maven: got disabled, want enabled (not listed)")
	}
}

func TestIsEcosystemDisabled_MalformedValueFailsOpen(t *testing.T) {
	if IsEcosystemDisabled(map[string]any{"disabled_ecosystems": "npm"}, "npm") {
		t.Fatal("string instead of array: got disabled, want enabled (safe default)")
	}
	if IsEcosystemDisabled(map[string]any{"disabled_ecosystems": []any{123}}, "npm") {
		t.Fatal("non-string array entry: got disabled, want enabled (safe default)")
	}
}
