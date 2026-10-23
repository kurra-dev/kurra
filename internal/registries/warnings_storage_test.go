package registries

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

func TestWarnings_StorageMissing(t *testing.T) {
	reg := Registry{Ecosystem: ecosystem.NPM, Kind: KindMirror, UpstreamURL: "https://registry.npmjs.org"}

	cases := []struct {
		name string
		env  *Environment
		want bool
	}{
		{"no environment computes nothing", nil, false},
		{"storage configured", &Environment{StorageConfigured: true}, false},
		{"storage missing", &Environment{StorageConfigured: false}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := reg
			r.Environment = tc.env
			b, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			var out struct {
				Warnings    []string `json:"warnings"`
				Environment any      `json:"Environment"`
			}
			if err := json.Unmarshal(b, &out); err != nil {
				t.Fatal(err)
			}
			if out.Environment != nil {
				t.Fatalf("environment is serialised: %s", b)
			}
			got := len(out.Warnings) > 0 && strings.Contains(out.Warnings[0], "no storage configured")
			if got != tc.want {
				t.Fatalf("storage warning present = %v, want %v (warnings %q)", got, tc.want, out.Warnings)
			}
		})
	}
}

func TestWarnings_StorageMissingComesFirst(t *testing.T) {
	r := Registry{Ecosystem: ecosystem.Docker, Kind: KindMirror, UpstreamURL: "https://registry-1.docker.io", Environment: &Environment{}}
	got := r.computeWarnings()
	if len(got) != 2 || !strings.Contains(got[0], "no storage configured") || !strings.Contains(got[1], "Docker Hub") {
		t.Fatalf("warnings = %q, want the storage warning then the Docker Hub one", got)
	}
}
