// Package helmchart is the classic index.yaml catalog for a tenant-hosted
// virtual Helm registry (internal/helmregistry) — what `helm repo add` +
// `helm repo update` + `helm install repo/chart` need. Populated directly
// by uploading a chart .tgz (see internal/api/helmregistry.go's
// chart-upload endpoint), and indirectly by `helm push oci://...`
// (internal/manifesttag is the OCI-side equivalent — see
// internal/api/helmregistry_catalog_sync.go for how a write to one
// catalog also populates the other). Chart-archive parsing lives here
// too: it's what directly produces what gets stored, so keeping it in
// one package avoids splitting a tightly coupled concern.
package helmchart

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
)

// ErrNotFound is returned by Store lookups when the requested chart
// version doesn't exist.
var ErrNotFound = errors.New("helmchart: not found")

// ErrNoChartYAML is returned by ParseArchive when the archive has no
// Chart.yaml at "<topdir>/Chart.yaml" — not a valid Helm chart package.
var ErrNoChartYAML = errors.New("helmchart: archive has no Chart.yaml")

// Metadata is what ParseArchive extracts from a chart's Chart.yaml.
type Metadata struct {
	Name        string
	Version     string
	AppVersion  string
	Description string
	// Rest is the full parsed Chart.yaml, including Name/Version/
	// AppVersion/Description above — passed through verbatim rather than
	// typed field-by-field, so index.yaml generation
	// (internal/api/helmregistry_classic.go) can re-embed keywords,
	// maintainers, home, icon, dependencies, etc. without this package
	// needing to track every Chart.yaml schema field.
	Rest map[string]any
}

// ParseArchive extracts and parses Chart.yaml out of a gzipped tar archive
// — the shape both `helm package` and `helm push` produce. Real Helm
// charts package as a single top-level directory (conventionally named
// after the chart) with Chart.yaml directly inside it; this looks for
// exactly that shape, matching Helm's own loader, rather than a bare
// top-level Chart.yaml.
func ParseArchive(r io.Reader) (Metadata, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return Metadata{}, fmt.Errorf("helmchart: not a gzip archive: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return Metadata{}, ErrNoChartYAML
		}
		if err != nil {
			return Metadata{}, fmt.Errorf("helmchart: read archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}

		parts := strings.Split(path.Clean(hdr.Name), "/")
		if len(parts) != 2 || parts[1] != "Chart.yaml" {
			continue
		}

		body, err := io.ReadAll(tr)
		if err != nil {
			return Metadata{}, fmt.Errorf("helmchart: read Chart.yaml: %w", err)
		}
		return parseChartYAML(body)
	}
}

func parseChartYAML(body []byte) (Metadata, error) {
	var raw map[string]any
	if err := yaml.Unmarshal(body, &raw); err != nil {
		return Metadata{}, fmt.Errorf("helmchart: parse Chart.yaml: %w", err)
	}

	md := Metadata{Rest: raw}
	md.Name, _ = raw["name"].(string)
	md.Version, _ = raw["version"].(string)
	md.AppVersion, _ = raw["appVersion"].(string)
	md.Description, _ = raw["description"].(string)
	if md.Name == "" || md.Version == "" {
		return Metadata{}, fmt.Errorf("helmchart: Chart.yaml missing name or version")
	}
	return md, nil
}

// Chart is one uploaded chart version in a virtual registry's classic
// catalog.
type Chart struct {
	ID            string         `json:"id"`
	RegistryID    string         `json:"registry_id"`
	Name          string         `json:"name"`
	Version       string         `json:"version"`
	ContentDigest string         `json:"content_digest"` // sha256 of the chart .tgz bytes; also its blob storage key
	SizeBytes     int64          `json:"size_bytes"`
	AppVersion    string         `json:"app_version,omitempty"`
	Description   string         `json:"description,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
} //@name HelmChart

// Store persists a virtual registry's classic chart catalog.
type Store interface {
	// UpsertChart stores/replaces the (registryID, md.Name, md.Version)
	// entry — re-uploading the same name+version overwrites, matching
	// manifesttag.Store.UpsertTag's "repointing is normal" semantics.
	UpsertChart(ctx context.Context, registryID string, md Metadata, contentDigest string, sizeBytes int64) (Chart, error)

	// GetChart returns ErrNotFound if the version doesn't exist.
	GetChart(ctx context.Context, registryID, name, version string) (Chart, error)

	// ListCharts returns every chart version for registryID.
	ListCharts(ctx context.Context, registryID string) ([]Chart, error)

	DeleteChart(ctx context.Context, registryID, name, version string) error
}
