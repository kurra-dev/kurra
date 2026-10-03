package helmhosted_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/helmhosted"
)

func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseArchiveReadsChartYAML(t *testing.T) {
	a := archive(t, map[string]string{
		"mychart/Chart.yaml":  "name: mychart\nversion: 0.1.0\nappVersion: 1.2.3\nkeywords:\n  - test\n",
		"mychart/values.yaml": "replicas: 1\n",
	})
	md, err := helmhosted.ParseArchive(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	if md.Name != "mychart" || md.Version != "0.1.0" {
		t.Fatalf("metadata = %+v", md)
	}
	if kw, ok := md.Raw["keywords"].([]any); !ok || len(kw) != 1 || kw[0] != "test" {
		t.Fatalf("keywords were not kept: %+v", md.Raw["keywords"])
	}
	// What is read from the archive is what gets stored as the chart config.
	if _, err := json.Marshal(md.Raw); err != nil {
		t.Fatalf("the metadata cannot be stored as JSON: %v", err)
	}
}

func TestParseArchiveRefusesWhatIsNotAChart(t *testing.T) {
	for name, a := range map[string][]byte{
		"no Chart.yaml":              archive(t, map[string]string{"mychart/values.yaml": "a: b\n"}),
		"Chart.yaml without a name":  archive(t, map[string]string{"mychart/Chart.yaml": "version: 1.0.0\n"}),
		"Chart.yaml without version": archive(t, map[string]string{"mychart/Chart.yaml": "name: mychart\n"}),
		"not gzip":                   []byte("not an archive"),
	} {
		if _, err := helmhosted.ParseArchive(bytes.NewReader(a)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Chart.yaml must sit directly below the one top-level directory.
	if _, err := helmhosted.ParseArchive(bytes.NewReader(archive(t, map[string]string{"Chart.yaml": "name: a\nversion: 1.0.0\n"}))); !errors.Is(err, helmhosted.ErrNoChartYAML) {
		t.Errorf("top-level Chart.yaml: %v", err)
	}
	if _, err := helmhosted.ParseArchive(bytes.NewReader(archive(t, map[string]string{"a/b/Chart.yaml": "name: a\nversion: 1.0.0\n"}))); !errors.Is(err, helmhosted.ErrNoChartYAML) {
		t.Errorf("nested Chart.yaml: %v", err)
	}
	huge := "name: a\nversion: 1.0.0\ndescription: " + strings.Repeat("x", helmhosted.MaxChartYAMLBytes) + "\n"
	if _, err := helmhosted.ParseArchive(bytes.NewReader(archive(t, map[string]string{"a/Chart.yaml": huge}))); err == nil {
		t.Error("an oversize Chart.yaml was read")
	}
}

func TestChartNamesAreOCIRepositoryNames(t *testing.T) {
	for name, want := range map[string]bool{
		"my-chart": true, "my.chart": true, "my_chart": true, "chart2": true,
		"MyChart": false, "my_chart.": false, "-chart": false, "team/chart": false, "": false, "a b": false,
	} {
		if got := helmhosted.ValidChartName(name); got != want {
			t.Errorf("ValidChartName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestVersionKeysAndTags(t *testing.T) {
	// Build metadata does not make another release; Helm writes the plus of a
	// version as an underscore in the tag.
	a, err1 := helmhosted.VersionKey("1.2.3+build.7")
	b, err2 := helmhosted.VersionKey("1.2.3")
	if err1 != nil || err2 != nil || a != b {
		t.Fatalf("keys %q %q, errors %v %v", a, b, err1, err2)
	}
	if k, _ := helmhosted.VersionKey("1.0.0-rc.1"); k != "1.0.0-rc.1" {
		t.Fatalf("pre-release key = %q", k)
	}
	for _, bad := range []string{"", "1.0", "v1", "latest", "1.0.0.0"} {
		if _, err := helmhosted.VersionKey(bad); err == nil {
			t.Errorf("VersionKey(%q) accepted", bad)
		}
	}
	if got := helmhosted.TagFor("1.2.3+build.7"); got != "1.2.3_build.7" {
		t.Fatalf("TagFor = %q", got)
	}
}

func TestBuiltManifestIsStableAndPutsProvenanceFirst(t *testing.T) {
	a := helmhosted.BuildManifest("mychart", "1.0.0", "sha256:c0", 10, "sha256:c1", 20, "sha256:c2", 30)
	b := helmhosted.BuildManifest("mychart", "1.0.0", "sha256:c0", 10, "sha256:c1", 20, "sha256:c2", 30)
	if !bytes.Equal(a, b) {
		t.Fatal("the same chart gives different manifests")
	}
	var m struct {
		Config struct{ MediaType string }
		Layers []struct{ MediaType string }
	}
	if err := json.Unmarshal(a, &m); err != nil {
		t.Fatal(err)
	}
	if m.Config.MediaType != helmhosted.MediaTypeConfig || len(m.Layers) != 2 || m.Layers[0].MediaType != helmhosted.MediaTypeProv || m.Layers[1].MediaType != helmhosted.MediaTypeChart {
		t.Fatalf("manifest = %s", a)
	}
	var plain struct{ Layers []struct{ MediaType string } }
	if err := json.Unmarshal(helmhosted.BuildManifest("mychart", "1.0.0", "sha256:c0", 10, "sha256:c1", 20, "", 0), &plain); err != nil || len(plain.Layers) != 1 {
		t.Fatalf("without provenance: %v %+v", err, plain)
	}
}
