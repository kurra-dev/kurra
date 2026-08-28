package cache

import "testing"

func TestResolveFetchMode_DefaultsToCacheFirst(t *testing.T) {
	if got := ResolveFetchMode(nil, "npm"); got != FetchModeCacheFirst {
		t.Fatalf("got %v, want FetchModeCacheFirst", got)
	}
	if got := ResolveFetchMode(map[string]any{}, "npm"); got != FetchModeCacheFirst {
		t.Fatalf("got %v, want FetchModeCacheFirst", got)
	}
}

func TestResolveFetchMode_TenantOrgDefault(t *testing.T) {
	settings := map[string]any{"fetch_mode": "direct"}
	if got := ResolveFetchMode(settings, "npm"); got != FetchModeDirect {
		t.Fatalf("got %v, want FetchModeDirect", got)
	}
}

func TestResolveFetchMode_PerEcosystemOverrideWinsOverDefault(t *testing.T) {
	settings := map[string]any{
		"fetch_mode":           "direct",
		"fetch_mode_overrides": map[string]any{"npm": "cache_first"},
	}
	if got := ResolveFetchMode(settings, "npm"); got != FetchModeCacheFirst {
		t.Fatalf("npm: got %v, want FetchModeCacheFirst (override)", got)
	}
	if got := ResolveFetchMode(settings, "pypi"); got != FetchModeDirect {
		t.Fatalf("pypi: got %v, want FetchModeDirect (default, no override)", got)
	}
}

func TestResolveFetchMode_UnrecognizedValueFallsBackToCacheFirst(t *testing.T) {
	settings := map[string]any{"fetch_mode": "yolo"}
	if got := ResolveFetchMode(settings, "npm"); got != FetchModeCacheFirst {
		t.Fatalf("got %v, want the safe default FetchModeCacheFirst", got)
	}
}
