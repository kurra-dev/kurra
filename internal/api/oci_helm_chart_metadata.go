// oci_helm_chart_metadata.go extracts a Helm chart's Chart.yaml-derived
// fields from the one place the wire format actually carries them: a
// chart manifest's config blob. The Helm OCI Support spec
// (helm.sh/docs/topics/registries) defines that blob's media type
// (application/vnd.cncf.helm.config.v1+json) as literally Chart.yaml
// marshaled to JSON — the same bytes helm.sh/helm/v3/pkg/chart.Metadata
// round-trips through on push — so this is real data already crossing
// the wire on every chart pull, just not parsed out until now. kurra's
// own reader here is a clean-room decode of that documented shape, not a
// dependency on Helm's own module.
//
// Extraction shares its entry point with oci_image_history.go's
// Docker/OCI history extraction — see maybeRecordOCIConfigMetadata's doc.
package api

import (
	"encoding/json"

	"github.com/kurra-dev/kurra/internal/ociimage"
)

// helmChartMaintainer/helmChartDependency/helmChartConfig decode exactly
// the fields this file needs off a Helm chart's config blob, matching
// helm.sh/helm/v3/pkg/chart.Metadata's own json tags for the fields
// PackageDetailHelm.dc.html actually shows — not the full struct
// (home/sources/keywords/icon/condition/tags/deprecated/annotations/
// kubeVersion/type all go unused here).
type helmChartMaintainer struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type helmChartDependency struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	Repository string `json:"repository"`
}

type helmChartConfig struct {
	Version      string                `json:"version"`
	AppVersion   string                `json:"appVersion"`
	Description  string                `json:"description"`
	Maintainers  []helmChartMaintainer `json:"maintainers"`
	Dependencies []helmChartDependency `json:"dependencies"`
}

// parseHelmChartMetadata decodes body (a Helm chart's config blob) into
// the ChartMetadata oci_helm_chart_metadata records. ok is false for
// anything that doesn't decode as valid JSON, or that decodes but plainly
// isn't a chart config at all — version is the one field every valid
// Chart.yaml is required to set (helm.sh/docs/topics/charts#the-chartyaml-file),
// so its absence means either a malformed blob or one kurra
// misidentified as a chart config in the first place. Same "skip
// recording, never fail the request" contract as parseOCIImageHistory.
func parseHelmChartMetadata(body []byte) (meta ociimage.ChartMetadata, ok bool) {
	var cfg helmChartConfig
	if err := json.Unmarshal(body, &cfg); err != nil {
		return ociimage.ChartMetadata{}, false
	}
	if cfg.Version == "" {
		return ociimage.ChartMetadata{}, false
	}

	maintainers := make([]ociimage.ChartMaintainer, len(cfg.Maintainers))
	for i, m := range cfg.Maintainers {
		maintainers[i] = ociimage.ChartMaintainer{Name: m.Name, Email: m.Email}
	}
	dependencies := make([]ociimage.ChartDependency, len(cfg.Dependencies))
	for i, d := range cfg.Dependencies {
		dependencies[i] = ociimage.ChartDependency{Name: d.Name, Version: d.Version, Repository: d.Repository}
	}

	return ociimage.ChartMetadata{
		Version:      cfg.Version,
		AppVersion:   cfg.AppVersion,
		Description:  cfg.Description,
		Maintainers:  maintainers,
		Dependencies: dependencies,
	}, true
}
