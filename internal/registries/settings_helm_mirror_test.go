package registries_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// merge_pruned_versions and chart_hosts belong to classic Helm mirrors: a
// mirror without its own hostname.
func TestValidateSettings_HelmClassicMirror(t *testing.T) {
	cases := []struct {
		name     string
		kind     registries.Kind
		settings map[string]any
		ok       bool
	}{
		{"none", registries.KindMirror, nil, true},
		{"oci mirror", registries.KindMirror, map[string]any{"oci": true}, true},
		{"merge on", registries.KindMirror, map[string]any{"merge_pruned_versions": true}, true},
		{"merge off", registries.KindMirror, map[string]any{"merge_pruned_versions": false}, true},
		{"merge as text", registries.KindMirror, map[string]any{"merge_pruned_versions": "yes"}, false},
		{"merge on a hosted registry", registries.KindHosted, map[string]any{"merge_pruned_versions": true}, false},
		{"merge on an oci mirror", registries.KindMirror, map[string]any{"oci": true, "merge_pruned_versions": true}, false},
		{"hosts", registries.KindMirror, map[string]any{"chart_hosts": []any{"github.com", "objects.example.com:8443"}}, true},
		{"no hosts", registries.KindMirror, map[string]any{"chart_hosts": []any{}}, true},
		{"hosts as strings", registries.KindMirror, map[string]any{"chart_hosts": []string{"github.com"}}, true},
		{"hosts on a hosted registry", registries.KindHosted, map[string]any{"chart_hosts": []any{"github.com"}}, false},
		{"hosts on an oci mirror", registries.KindMirror, map[string]any{"oci": true, "chart_hosts": []any{"github.com"}}, false},
		{"host with a scheme", registries.KindMirror, map[string]any{"chart_hosts": []any{"https://github.com"}}, false},
		{"host with a path", registries.KindMirror, map[string]any{"chart_hosts": []any{"github.com/org"}}, false},
		{"host with user info", registries.KindMirror, map[string]any{"chart_hosts": []any{"u@github.com"}}, false},
		{"empty host", registries.KindMirror, map[string]any{"chart_hosts": []any{""}}, false},
		{"host that is not text", registries.KindMirror, map[string]any{"chart_hosts": []any{1}}, false},
		{"hosts that are not a list", registries.KindMirror, map[string]any{"chart_hosts": "github.com"}, false},
		{"unknown setting", registries.KindMirror, map[string]any{"verify": true}, false},
		{"grace on a hosted registry", registries.KindHosted, map[string]any{"gc_grace_hours": float64(48)}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := registries.ValidateSettings(ecosystem.Helm, tc.kind, tc.settings)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok = %v", err, tc.ok)
			}
		})
	}

	tooMany := make([]any, registries.MaxChartHosts+1)
	for i := range tooMany {
		tooMany[i] = "h.example.com"
	}
	if err := registries.ValidateSettings(ecosystem.Helm, registries.KindMirror, map[string]any{"chart_hosts": tooMany}); err == nil {
		t.Error("a list longer than the bound was accepted")
	}
}

func TestHelmMirrorSettingAccessors(t *testing.T) {
	if registries.HelmMergePrunedVersions(nil) {
		t.Error("merge_pruned_versions defaults to on")
	}
	if !registries.HelmMergePrunedVersions(map[string]any{"merge_pruned_versions": true}) {
		t.Error("merge_pruned_versions not read")
	}
	got := registries.HelmChartHosts(map[string]any{"chart_hosts": []any{" GitHub.com ", "b.example.com:8443", 3}})
	if len(got) != 2 || got[0] != "github.com" || got[1] != "b.example.com:8443" {
		t.Errorf("chart hosts = %v", got)
	}
	if registries.HelmChartHosts(nil) == nil || len(registries.HelmChartHosts(nil)) != 0 {
		t.Error("no hosts should be an empty list")
	}
}
