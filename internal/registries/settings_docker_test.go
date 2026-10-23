package registries_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// The blob fetch mode is a setting of Docker mirrors only, with fixed values.
func TestValidateSettings_Docker(t *testing.T) {
	cases := []struct {
		name     string
		kind     registries.Kind
		settings map[string]any
		ok       bool
	}{
		{"direct on a mirror", registries.KindMirror, map[string]any{"blob_fetch_mode": "direct"}, true},
		{"cache first on a mirror", registries.KindMirror, map[string]any{"blob_fetch_mode": "cache_first"}, true},
		{"none", registries.KindMirror, nil, true},
		{"hosted with none", registries.KindHosted, nil, true},
		{"unknown mode", registries.KindMirror, map[string]any{"blob_fetch_mode": "stream"}, false},
		{"not a string", registries.KindMirror, map[string]any{"blob_fetch_mode": true}, false},
		{"unknown setting", registries.KindMirror, map[string]any{"unknown": "x"}, false},
		{"on a hosted registry", registries.KindHosted, map[string]any{"blob_fetch_mode": "direct"}, false},
		{"grace on a hosted registry", registries.KindHosted, map[string]any{"gc_grace_hours": float64(48)}, true},
		{"untagged days on a hosted registry", registries.KindHosted, map[string]any{"untagged_retention_days": 14}, true},
		{"grace on a mirror", registries.KindMirror, map[string]any{"gc_grace_hours": float64(48)}, false},
		{"untagged days on a mirror", registries.KindMirror, map[string]any{"untagged_retention_days": float64(14)}, false},
		{"grace of zero", registries.KindHosted, map[string]any{"gc_grace_hours": float64(0)}, false},
		{"grace above the bound", registries.KindHosted, map[string]any{"gc_grace_hours": float64(721)}, false},
		{"grace with a fraction", registries.KindHosted, map[string]any{"gc_grace_hours": 1.5}, false},
		{"untagged days of zero", registries.KindHosted, map[string]any{"untagged_retention_days": float64(0)}, false},
		{"untagged days as text", registries.KindHosted, map[string]any{"untagged_retention_days": "14"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := registries.ValidateSettings(ecosystem.Docker, tc.kind, tc.settings)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok = %v", err, tc.ok)
			}
		})
	}
}

func TestDockerGCSettingsDefaults(t *testing.T) {
	if got := registries.DockerGCGraceHours(nil); got != registries.DefaultGCGraceHours {
		t.Errorf("grace default = %d", got)
	}
	if got := registries.DockerGCGraceHours(map[string]any{"gc_grace_hours": float64(6)}); got != 6 {
		t.Errorf("grace = %d, want 6", got)
	}
	if got := registries.DockerUntaggedRetentionDays(nil); got != 0 {
		t.Errorf("untagged default = %d, want 0 (keep)", got)
	}
	if got := registries.DockerUntaggedRetentionDays(map[string]any{"untagged_retention_days": float64(14)}); got != 14 {
		t.Errorf("untagged = %d, want 14", got)
	}
}

func TestDockerBlobFetchModeDefault(t *testing.T) {
	if got := registries.DockerBlobFetchMode(nil); got != registries.BlobFetchCacheFirst {
		t.Errorf("default = %q, want cache_first", got)
	}
	if got := registries.DockerBlobFetchMode(map[string]any{"blob_fetch_mode": "direct"}); got != registries.BlobFetchDirect {
		t.Errorf("mode = %q, want direct", got)
	}
}
