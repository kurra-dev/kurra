package oci

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// Helm still pulls a chart whose chart layer has the legacy
// application/tar+gzip media type, so on a helm mirror such a chart is a
// chart: unsigned without provenance, never not-applicable (which a require
// policy passes).
func TestVerifyContent_ALegacyLayerChartIsNotNotApplicable(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	config, _ := json.Marshal(map[string]string{"name": chartName, "version": chartVer})
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"config":        map[string]any{"mediaType": helmConfigType, "digest": r.add(config), "size": len(config)},
		"layers":        []map[string]any{{"mediaType": "application/tar+gzip", "digest": digestOf(chartArchive), "size": len(chartArchive)}},
	})
	p := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(p, manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	art := registry.Artifact{Ecosystem: "helm", Name: chartRepo, Path: "manifests/" + digestOf(manifest)}

	v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), art, registry.ContentFile{Path: p})

	if v.State == registry.VerificationNotApplicable {
		t.Fatalf("a legacy-layer chart is judged not applicable, so signatures: require passes it unsigned: %+v", v)
	}
}

// Helm picks a chart's config and chart descriptors by media type from the
// config and the layers alike, so a chart whose Helm config sits in the layers
// and whose chart blob is the manifest config is still a chart to Helm, and
// must not be judged not applicable.
func TestVerifyContent_AChartWithItsConfigAmongTheLayersIsNotNotApplicable(t *testing.T) {
	signer := newSigner(t)
	r := newChartRegistry(t)
	config, _ := json.Marshal(map[string]string{"name": chartName, "version": chartVer})
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"config":        map[string]any{"mediaType": helmChartType, "digest": digestOf(chartArchive), "size": len(chartArchive)},
		"layers":        []map[string]any{{"mediaType": helmConfigType, "digest": r.add(config), "size": len(config)}},
	})
	p := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(p, manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	art := registry.Artifact{Ecosystem: "helm", Name: chartRepo, Path: "manifests/" + digestOf(manifest)}

	v := r.adapter(registered(t, signer)).VerifyContent(context.Background(), art, registry.ContentFile{Path: p})

	if v.State == registry.VerificationNotApplicable {
		t.Fatalf("a chart with its Helm config among the layers is judged not applicable: %+v", v)
	}
}
