package registries_test

import (
	"testing"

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
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := registries.ValidateSettings(registries.Docker, tc.kind, tc.settings)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok = %v", err, tc.ok)
			}
		})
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
