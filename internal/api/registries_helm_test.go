package api

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
)

// A classic Helm mirror takes merge_pruned_versions and chart_hosts; changing
// either is an audited event, an unchanged value is not, and the settings are
// refused where they do not apply.
func TestRegistries_HelmClassicMirrorSettings(t *testing.T) {
	e := newRegistryEnv(t)
	mirror := func(slug string, settings any) map[string]any {
		return map[string]any{"ecosystem": "helm", "kind": "mirror", "slug": slug, "upstream_url": "https://93.184.216.34/charts", "settings": settings}
	}

	plain := e.mustCreate(t, mirror("plain", nil))
	if plain.Addressing != registries.AddressingPath || registries.HelmMergePrunedVersions(plain.Settings) {
		t.Fatalf("default classic mirror = %+v", plain)
	}
	if n := countAction(e.auditActions(), audit.ActionRegistryMergePruned) + countAction(e.auditActions(), audit.ActionRegistryChartHosts); n != 0 {
		t.Fatalf("%d settings audit events for a default mirror", n)
	}

	merged := e.mustCreate(t, mirror("merged", map[string]any{"merge_pruned_versions": true, "chart_hosts": []any{"github.com"}}))
	if !registries.HelmMergePrunedVersions(merged.Settings) || len(registries.HelmChartHosts(merged.Settings)) != 1 {
		t.Fatalf("created settings = %v", merged.Settings)
	}
	if countAction(e.auditActions(), audit.ActionRegistryMergePruned) != 1 || countAction(e.auditActions(), audit.ActionRegistryChartHosts) != 1 {
		t.Fatalf("audit after creating a merging mirror: %v", e.auditActions())
	}

	for name, body := range map[string]map[string]any{
		"merge on an oci mirror":   mirror("ocim", map[string]any{"oci": true, "merge_pruned_versions": true}),
		"hosts with a scheme":      mirror("scheme", map[string]any{"chart_hosts": []any{"https://github.com"}}),
		"merge that is not a bool": mirror("notbool", map[string]any{"merge_pruned_versions": "yes"}),
		"merge on a hosted one": {"ecosystem": "helm", "kind": "hosted", "slug": "hosted",
			"settings": map[string]any{"merge_pruned_versions": true}},
	} {
		if rec := e.do(http.MethodPost, registriesPath, "tok-admin", body); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("create with %s: status %d: %s", name, rec.Code, rec.Body.String())
		}
	}

	path := registriesPath + "/" + plain.ID
	update := func(token string, settings map[string]any) int {
		return e.do(http.MethodPatch, path, token, map[string]any{"settings": settings}).Code
	}
	if code := update("tok-admin", map[string]any{"merge_pruned_versions": true}); code != http.StatusOK {
		t.Fatalf("turning merging on: %d", code)
	}
	last := e.audit.events[len(e.audit.events)-1]
	if last.Action != audit.ActionRegistryMergePruned || auditFieldJSON(last, "changes") != `{"merge_pruned_versions":{"new":true,"old":false}}` {
		t.Fatalf("last audit event = %+v", last)
	}
	before := len(e.auditActions())
	if code := update("tok-admin", map[string]any{"merge_pruned_versions": true}); code != http.StatusOK {
		t.Fatalf("repeat: %d", code)
	}
	if got := countAction(e.auditActions()[before:], audit.ActionRegistryMergePruned); got != 0 {
		t.Fatalf("an unchanged setting wrote %d audit events", got)
	}
	if code := update("tok-admin", map[string]any{"merge_pruned_versions": true, "chart_hosts": []any{"a.example.com", "b.example.com"}}); code != http.StatusOK {
		t.Fatalf("setting hosts: %d", code)
	}
	last = e.audit.events[len(e.audit.events)-1]
	if last.Action != audit.ActionRegistryChartHosts || auditFieldJSON(last, "changes") != `{"chart_hosts":{"new":["a.example.com","b.example.com"],"old":[]}}` {
		t.Fatalf("last audit event = %+v", last)
	}
	if code := update("tok-admin", map[string]any{}); code != http.StatusOK {
		t.Fatalf("clearing: %d", code)
	}
	if countAction(e.auditActions(), audit.ActionRegistryMergePruned) != 3 {
		t.Fatalf("turning merging off was not audited: %v", e.auditActions())
	}
	if code := update("tok-reader", map[string]any{"merge_pruned_versions": true}); code != http.StatusForbidden {
		t.Fatalf("reader update: %d", code)
	}
}

// Whether a Helm registry is an OCI registry on its own hostname is fixed when
// it is created, like the rest of what forms its URL.
func TestRegistries_HelmOCISettingCannotChange(t *testing.T) {
	e := newRegistryEnv(t)
	classic := e.mustCreate(t, map[string]any{"ecosystem": "helm", "kind": "mirror", "slug": "classic", "upstream_url": "https://93.184.216.34/charts"})
	oci := e.mustCreate(t, map[string]any{"ecosystem": "helm", "kind": "mirror", "slug": "ocimirror", "upstream_url": "https://93.184.216.34", "settings": map[string]any{"oci": true}})

	for _, tc := range []struct {
		name     string
		reg      registries.Registry
		settings map[string]any
		want     int
	}{
		{"classic to oci", classic, map[string]any{"oci": true}, http.StatusUnprocessableEntity},
		{"oci to classic", oci, map[string]any{}, http.StatusUnprocessableEntity},
		{"oci stays oci", oci, map[string]any{"oci": true}, http.StatusOK},
		{"classic stays classic", classic, map[string]any{"merge_pruned_versions": true}, http.StatusOK},
	} {
		rec := e.do(http.MethodPatch, registriesPath+"/"+tc.reg.ID, "tok-admin", map[string]any{"settings": tc.settings})
		if rec.Code != tc.want {
			t.Errorf("%s: status %d: %s", tc.name, rec.Code, rec.Body.String())
		}
	}
}
