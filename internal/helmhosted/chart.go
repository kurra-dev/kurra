package helmhosted

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"reflect"
	"strings"

	"github.com/goccy/go-yaml"
	yamlv3 "gopkg.in/yaml.v3"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociregistry"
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
// inside it. It reads at most maxInspectBytes of the decompressed archive. An
// entry Helm could take for another file than its name says is refused.
func ParseArchive(r io.Reader) (Metadata, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return Metadata{}, fmt.Errorf("helmhosted: not a gzip archive: %w", err)
	}
	defer func() { _ = gz.Close() }()

	// Helm merges every Chart.yaml it meets, so a second one at the chart
	// root is refused rather than ignored: the archive is read to its end.
	limited := &io.LimitedReader{R: gz, N: maxInspectBytes}
	tr := tar.NewReader(limited)
	var chartYAML []byte
	found := false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if limited.N <= 0 {
				return Metadata{}, fmt.Errorf("helmhosted: the archive unpacks to more than %d bytes", maxInspectBytes)
			}
			if !found {
				return Metadata{}, ErrNoChartYAML
			}
			return parseChartYAML(chartYAML)
		}
		if err != nil {
			return Metadata{}, fmt.Errorf("helmhosted: read archive: %w", err)
		}
		if err := plainEntry(hdr); err != nil {
			return Metadata{}, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		parts := strings.Split(hdr.Name, "/")
		if len(parts) != 2 || parts[1] != "Chart.yaml" {
			continue
		}
		if found {
			return Metadata{}, errors.New("helmhosted: archive has more than one Chart.yaml at the chart root")
		}
		if hdr.Size > maxChartYAMLBytes {
			return Metadata{}, fmt.Errorf("helmhosted: Chart.yaml is larger than %d bytes", maxChartYAMLBytes)
		}
		chartYAML, err = io.ReadAll(io.LimitReader(tr, maxChartYAMLBytes))
		if err != nil {
			return Metadata{}, fmt.Errorf("helmhosted: read Chart.yaml: %w", err)
		}
		found = true
	}
}

// plainEntry refuses an archive entry that Helm reads otherwise than its name
// and type say. Helm reads the content of every entry that is not a directory,
// splits a name with a backslash on the backslash, and drops a name's first
// element whatever it is. `helm package` writes none of what is refused here.
func plainEntry(hdr *tar.Header) error {
	switch hdr.Typeflag {
	case tar.TypeXGlobalHeader:
		return nil
	case tar.TypeReg, tar.TypeDir:
	default:
		return fmt.Errorf("helmhosted: the archive entry %q is not a regular file or a directory", hdr.Name)
	}
	name := hdr.Name
	if hdr.Typeflag == tar.TypeDir {
		name = strings.TrimSuffix(name, "/")
	}
	if strings.Contains(name, `\`) || path.Clean(name) != name || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
		return fmt.Errorf("helmhosted: the archive entry name %q is not a plain relative path", hdr.Name)
	}
	return nil
}

func parseChartYAML(body []byte) (Metadata, error) {
	var raw map[string]any
	if err := yaml.Unmarshal(body, &raw); err != nil {
		return Metadata{}, fmt.Errorf("helmhosted: parse Chart.yaml: %w", err)
	}
	md, err := metadataOf(raw)
	if err != nil {
		return Metadata{}, err
	}
	// Helm's YAML reader is another one, which resolves a merge key ("<<")
	// differently, so the chart must be the same one to both.
	var helm map[string]any
	if err := yamlv3.Unmarshal(body, &helm); err != nil {
		return Metadata{}, fmt.Errorf("helmhosted: parse Chart.yaml: %w", err)
	}
	if helm["name"] != md.Name || helm["version"] != md.Version {
		return Metadata{}, errors.New("helmhosted: the name or version in Chart.yaml is ambiguous")
	}
	return md, nil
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
	if err := exactKeys(raw); err != nil {
		return Metadata{}, err
	}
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

// metadataFields are the names of chartMetadata's fields in a Chart.yaml.
var metadataFields = func() []string {
	t := reflect.TypeFor[chartMetadata]()
	names := make([]string, t.NumField())
	for i := range names {
		names[i], _, _ = strings.Cut(t.Field(i).Tag.Get("json"), ",")
	}
	return names
}()

// exactKeys refuses a key that is a metadata field in another letter case.
// Helm matches keys ignoring case, so it would read such a key as the field.
// Only an upload is held to this: a chart stored earlier must not break the
// index it is listed in.
func exactKeys(raw map[string]any) error {
	for k := range raw {
		for _, f := range metadataFields {
			if k != f && strings.EqualFold(k, f) {
				return fmt.Errorf("helmhosted: the chart metadata key %q must be spelled %q", k, f)
			}
		}
	}
	return nil
}

// indexable refuses chart metadata that, written into the registry's classic
// index.yaml, would not read back: one chart must not make the index
// unparseable for every chart of the registry.
func indexable(raw map[string]any) error {
	_, err := indexEntryOf(raw)
	return err
}

// chartMetadata is the metadata Helm reads from an index entry, typed as
// Helm's chart.Metadata types it: a field of another type fails Helm's decode
// of the whole index.
type chartMetadata struct {
	Name         string            `json:"name,omitempty"`
	Home         string            `json:"home,omitempty"`
	Sources      []string          `json:"sources,omitempty"`
	Version      string            `json:"version,omitempty"`
	Description  string            `json:"description,omitempty"`
	Keywords     []string          `json:"keywords,omitempty"`
	Maintainers  []chartMaintainer `json:"maintainers,omitempty"`
	Icon         string            `json:"icon,omitempty"`
	APIVersion   string            `json:"apiVersion,omitempty"`
	Condition    string            `json:"condition,omitempty"`
	Tags         string            `json:"tags,omitempty"`
	AppVersion   string            `json:"appVersion,omitempty"`
	Deprecated   bool              `json:"deprecated,omitempty"`
	Annotations  map[string]string `json:"annotations,omitempty"`
	KubeVersion  string            `json:"kubeVersion,omitempty"`
	Dependencies []chartDependency `json:"dependencies,omitempty"`
	Type         string            `json:"type,omitempty"`
}

type chartMaintainer struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
	URL   string `json:"url,omitempty"`
}

type chartDependency struct {
	Name         string   `json:"name"`
	Version      string   `json:"version,omitempty"`
	Repository   string   `json:"repository"`
	Condition    string   `json:"condition,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Enabled      bool     `json:"enabled,omitempty"`
	ImportValues []any    `json:"import-values,omitempty"`
	Alias        string   `json:"alias,omitempty"`
}

// indexEntryOf is raw as the classic index lists it: only the fields of
// chart.Metadata, each typed as Helm types it, so the entry decodes for every
// Helm client. A known field of the wrong type is an error; an unknown one is
// left out. The entry must also read back from the index's YAML.
func indexEntryOf(raw map[string]any) (map[string]any, error) {
	if err := plainText(raw); err != nil {
		return nil, err
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("helmhosted: the chart metadata cannot be indexed: %w", err)
	}
	var md chartMetadata
	if err := json.Unmarshal(b, &md); err != nil {
		return nil, fmt.Errorf("helmhosted: the chart metadata has a field Helm reads as another type: %w", err)
	}
	if b, err = json.Marshal(md); err != nil {
		return nil, fmt.Errorf("helmhosted: the chart metadata cannot be indexed: %w", err)
	}
	var entry map[string]any
	if err := json.Unmarshal(b, &entry); err != nil {
		return nil, fmt.Errorf("helmhosted: the chart metadata cannot be indexed: %w", err)
	}
	out, err := yaml.Marshal(map[string]any{"entries": map[string]any{"c": []any{entry}}})
	if err != nil {
		return nil, fmt.Errorf("helmhosted: the chart metadata cannot be indexed: %w", err)
	}
	var back struct {
		Entries map[string][]map[string]any `yaml:"entries"`
	}
	if err := yamlv3.Unmarshal(out, &back); err != nil || len(back.Entries["c"]) != 1 {
		return nil, errors.New("helmhosted: the chart metadata does not survive the index")
	}
	// The entry must read back as itself. A scalar whose type changes on
	// re-read (a string ".inf"/".nan" that goccy emits unquoted and a YAML
	// reader resolves to a float) parses here but breaks Helm's own loader
	// (sigs.k8s.io/yaml -> json.Marshal fails on ±Inf). Checking round-trip
	// equality catches that, and any future encoder gap, without a rule per
	// scalar kind.
	if !reflect.DeepEqual(back.Entries["c"][0], entry) {
		return nil, errors.New("helmhosted: the chart metadata does not survive the index")
	}
	return entry, nil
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
	return tombstones.CanonicalVersion(ecosystem.Helm, version)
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
