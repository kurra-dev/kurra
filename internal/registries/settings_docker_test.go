package registries_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// The blob fetch mode is a setting of Docker mirrors only, with fixed values.
// The retired direct is still accepted.
func TestValidateSettings_Docker(t *testing.T) {
	cases := []struct {
		name     string
		kind     registries.Kind
		settings map[string]any
		ok       bool
	}{
		{"retired direct on a mirror", registries.KindMirror, map[string]any{"blob_fetch_mode": "direct"}, true},
		{"cache first on a mirror", registries.KindMirror, map[string]any{"blob_fetch_mode": "cache_first"}, true},
		{"none", registries.KindMirror, nil, true},
		{"hosted with none", registries.KindHosted, nil, true},
		{"unknown mode", registries.KindMirror, map[string]any{"blob_fetch_mode": "stream"}, false},
		{"not a string", registries.KindMirror, map[string]any{"blob_fetch_mode": true}, false},
		{"unknown setting", registries.KindMirror, map[string]any{"unknown": "x"}, false},
		{"on a hosted registry", registries.KindHosted, map[string]any{"blob_fetch_mode": "direct"}, false},
		{"build info cache on a mirror", registries.KindMirror, map[string]any{"build_info": "cache"}, true},
		{"build info off on a mirror", registries.KindMirror, map[string]any{"build_info": "off"}, true},
		{"unknown build info mode", registries.KindMirror, map[string]any{"build_info": "on"}, false},
		{"build info on a hosted registry", registries.KindHosted, map[string]any{"build_info": "auto"}, false},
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

// A refused value offers cache_first only.
func TestValidateSettings_DockerOffersCacheFirstOnly(t *testing.T) {
	err := registries.ValidateSettings(ecosystem.Docker, registries.KindMirror, map[string]any{"blob_fetch_mode": "stream"})
	var se *registries.SettingsError
	if !errors.As(err, &se) || se.Message != "must be cache_first" {
		t.Fatalf("err = %v, want one that offers cache_first only", err)
	}
}

// A mirror that stores the retired direct reports cache_first, the mode it
// now means, and its stored settings are left as they are.
func TestRegistryMarshalJSON_ReportsTheEffectiveBlobFetchMode(t *testing.T) {
	report := func(t *testing.T, r registries.Registry) any {
		t.Helper()
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			Settings map[string]any `json:"settings"`
		}
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m.Settings["blob_fetch_mode"]
	}
	stored := map[string]any{"blob_fetch_mode": "direct"}
	r := registries.Registry{Ecosystem: ecosystem.Docker, Kind: registries.KindMirror, Settings: stored}
	if got := report(t, r); got != registries.BlobFetchCacheFirst {
		t.Fatalf("reported blob_fetch_mode = %v, want cache_first", got)
	}
	if stored["blob_fetch_mode"] != "direct" {
		t.Fatal("the registry's own settings were changed")
	}
	r.Settings = map[string]any{"blob_fetch_mode": "cache_first"}
	if got := report(t, r); got != registries.BlobFetchCacheFirst {
		t.Fatalf("reported blob_fetch_mode = %v, want cache_first", got)
	}
	r.Settings = map[string]any{}
	if got := report(t, r); got != nil {
		t.Fatalf("reported blob_fetch_mode = %v, want none for a mirror that sets none", got)
	}
}
