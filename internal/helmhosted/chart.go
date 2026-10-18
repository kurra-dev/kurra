package helmhosted

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/goccy/go-yaml"
	yamlv3 "gopkg.in/yaml.v3"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// Media types of a Helm chart stored as an OCI artifact.
const (
	MediaTypeConfig = "application/vnd.cncf.helm.config.v1+json"
	MediaTypeChart  = "application/vnd.cncf.helm.chart.content.v1.tar+gzip"
	MediaTypeProv   = "application/vnd.cncf.helm.chart.provenance.v1.prov"
)

const (
	// maxConfigBytes bounds the chart config blob a push is read from.
	maxConfigBytes = 1 << 20
	// maxChartYAMLBytes bounds the Chart.yaml read out of an archive.
	maxChartYAMLBytes = 1 << 20
	// maxInspectBytes bounds how much of an archive is decompressed while
	// looking for its Chart.yaml.
	maxInspectBytes = 128 << 20
)

// ErrNoChartYAML means the archive has no Chart.yaml at "<topdir>/Chart.yaml".
var ErrNoChartYAML = errors.New("helmhosted: archive has no Chart.yaml")

// Metadata is what a chart declares about itself.
type Metadata struct {
	Name    string
	Version string
	// Raw is the whole Chart.yaml (or chart config), passed through so the
	// repository index can carry keywords, maintainers, icon and the rest
	// without this package tracking every field.
	Raw map[string]any
}

// ParseArchive reads the Chart.yaml of a gzipped tar chart archive, the shape
// `helm package` makes: one top-level directory with Chart.yaml directly
// inside it. It reads at most maxInspectBytes of the decompressed archive.
func ParseArchive(r io.Reader) (Metadata, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return Metadata{}, fmt.Errorf("helmhosted: not a gzip archive: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(io.LimitReader(gz, maxInspectBytes))
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return Metadata{}, ErrNoChartYAML
		}
		if err != nil {
			return Metadata{}, fmt.Errorf("helmhosted: read archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		parts := strings.Split(path.Clean(hdr.Name), "/")
		if len(parts) != 2 || parts[1] != "Chart.yaml" {
			continue
		}
		if hdr.Size > maxChartYAMLBytes {
			return Metadata{}, fmt.Errorf("helmhosted: Chart.yaml is larger than %d bytes", maxChartYAMLBytes)
		}
		body, err := io.ReadAll(io.LimitReader(tr, maxChartYAMLBytes))
		if err != nil {
			return Metadata{}, fmt.Errorf("helmhosted: read Chart.yaml: %w", err)
		}
		return parseChartYAML(body)
	}
}

func parseChartYAML(body []byte) (Metadata, error) {
	var raw map[string]any
	if err := yaml.Unmarshal(body, &raw); err != nil {
		return Metadata{}, fmt.Errorf("helmhosted: parse Chart.yaml: %w", err)
	}
	return metadataOf(raw)
}

// parseConfig reads the config blob of a chart pushed as an OCI artifact,
// which is the chart's metadata as JSON.
func parseConfig(body []byte) (Metadata, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return Metadata{}, fmt.Errorf("helmhosted: the chart config is not a JSON object: %w", err)
	}
	return metadataOf(raw)
}

func metadataOf(raw map[string]any) (Metadata, error) {
	md := Metadata{Raw: raw}
	md.Name, _ = raw["name"].(string)
	md.Version, _ = raw["version"].(string)
	if md.Name == "" || md.Version == "" {
		return Metadata{}, errors.New("helmhosted: the chart metadata has no name or no version")
	}
	if err := indexable(raw); err != nil {
		return Metadata{}, err
	}
	return md, nil
}

// indexable refuses chart metadata that, written into the registry's classic
// index.yaml, would not read back: one chart must not make the index
// unparseable for every chart of the registry.
func indexable(raw map[string]any) error {
	if err := plainText(raw); err != nil {
		return err
	}
	out, err := yaml.Marshal(map[string]any{"entries": map[string]any{"c": []any{raw}}})
	if err != nil {
		return fmt.Errorf("helmhosted: the chart metadata cannot be indexed: %w", err)
	}
	var back struct {
		Entries map[string][]map[string]any `yaml:"entries"`
	}
	if err := yamlv3.Unmarshal(out, &back); err != nil || len(back.Entries["c"]) != 1 {
		return errors.New("helmhosted: the chart metadata does not survive the index")
	}
	return nil
}

// plainText refuses control characters, and line breaks in keys, anywhere in
// v; a value may hold a line feed.
func plainText(v any) error {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			if strings.ContainsAny(k, "\n") || badRunes(k) {
				return fmt.Errorf("helmhosted: the chart metadata key %q has a control character", k)
			}
			if err := plainText(e); err != nil {
				return err
			}
		}
	case []any:
		for _, e := range t {
			if err := plainText(e); err != nil {
				return err
			}
		}
	case string:
		if badRunes(t) {
			return errors.New("helmhosted: the chart metadata has a control character")
		}
	}
	return nil
}

// badRunes reports a control character other than tab and line feed, or a
// Unicode line or paragraph separator.
func badRunes(s string) bool {
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n':
		case r < 0x20, r >= 0x7f && r <= 0x9f, r == 0x2028, r == 0x2029, r == 0xfeff:
			return true
		}
	}
	return false
}

// ValidChartName reports whether name can be a chart name of a hosted
// registry. The chart name is the last component of its OCI repository, so it
// must be a valid repository name component, which is stricter than what Helm
// itself accepts (Helm allows upper case, for one).
func ValidChartName(name string) bool {
	return !strings.Contains(name, "/") && ociregistry.ValidName(name)
}

// VersionKey is the canonical key of a chart version, under which versions
// are compared and tombstoned. It is an error for a version that is not a
// semantic version.
func VersionKey(version string) (string, error) {
	return tombstones.CanonicalVersion(registries.Helm, version)
}

// TagFor is the OCI tag a chart version is pushed under: Helm writes "+" as
// "_" because a tag cannot hold a plus sign.
func TagFor(version string) string { return strings.ReplaceAll(version, "+", "_") }

// blobDesc names a blob a manifest refers to.
type blobDesc struct {
	Digest string
	Size   int64
}

type descriptorJSON struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
}

// buildManifest is the OCI manifest `helm push` makes for a chart, with the
// provenance layer first when there is one. It has no creation time, so
// uploading the same chart again produces the same manifest.
func buildManifest(name, version string, config, chart blobDesc, prov *blobDesc) []byte {
	layers := []descriptorJSON{}
	if prov != nil {
		layers = append(layers, descriptorJSON{MediaTypeProv, prov.Digest, prov.Size})
	}
	layers = append(layers, descriptorJSON{MediaTypeChart, chart.Digest, chart.Size})
	body, _ := json.Marshal(struct {
		SchemaVersion int               `json:"schemaVersion"`
		MediaType     string            `json:"mediaType"`
		Config        descriptorJSON    `json:"config"`
		Layers        []descriptorJSON  `json:"layers"`
		Annotations   map[string]string `json:"annotations"`
	}{
		SchemaVersion: 2, MediaType: ociregistry.MediaTypeOCIManifest,
		Config: descriptorJSON{MediaTypeConfig, config.Digest, config.Size}, Layers: layers,
		Annotations: map[string]string{"org.opencontainers.image.title": name, "org.opencontainers.image.version": version},
	})
	return body
}
