package helmchart

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

// buildChartArchive builds a minimal gzipped tar with the given files
// (path -> content), the same shape `helm package` produces.
func buildChartArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("WriteHeader(%s): %v", name, err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("Write(%s): %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	return buf.Bytes()
}

func TestParseArchive_ExtractsChartYAML(t *testing.T) {
	chartYAML := "name: mychart\nversion: 0.1.0\nappVersion: 1.2.3\ndescription: a test chart\nkeywords:\n  - test\n"
	archive := buildChartArchive(t, map[string]string{
		"mychart/Chart.yaml":  chartYAML,
		"mychart/values.yaml": "replicas: 1\n",
	})

	md, err := ParseArchive(bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("ParseArchive: %v", err)
	}
	if md.Name != "mychart" || md.Version != "0.1.0" || md.AppVersion != "1.2.3" || md.Description != "a test chart" {
		t.Fatalf("unexpected metadata: %+v", md)
	}
	kw, ok := md.Rest["keywords"].([]any)
	if !ok || len(kw) != 1 || kw[0] != "test" {
		t.Fatalf("expected keywords to survive in Rest, got %+v", md.Rest["keywords"])
	}
}

func TestParseArchive_MissingChartYAML(t *testing.T) {
	archive := buildChartArchive(t, map[string]string{"mychart/values.yaml": "replicas: 1\n"})

	if _, err := ParseArchive(bytes.NewReader(archive)); err != ErrNoChartYAML {
		t.Fatalf("got %v, want ErrNoChartYAML", err)
	}
}

func TestParseArchive_NotAGzipArchive(t *testing.T) {
	if _, err := ParseArchive(strings.NewReader("not a gzip archive")); err == nil {
		t.Fatal("expected an error for a non-gzip input")
	}
}

func TestParseArchive_MissingNameOrVersion(t *testing.T) {
	archive := buildChartArchive(t, map[string]string{"mychart/Chart.yaml": "description: no name or version\n"})

	if _, err := ParseArchive(bytes.NewReader(archive)); err == nil {
		t.Fatal("expected an error for a Chart.yaml missing name/version")
	}
}

func TestParseArchive_TopLevelChartYAMLIgnored(t *testing.T) {
	// A bare top-level Chart.yaml (no wrapping directory) isn't the shape
	// `helm package` produces — ParseArchive should not treat it as valid.
	archive := buildChartArchive(t, map[string]string{"Chart.yaml": "name: mychart\nversion: 0.1.0\n"})

	if _, err := ParseArchive(bytes.NewReader(archive)); err != ErrNoChartYAML {
		t.Fatalf("got %v, want ErrNoChartYAML", err)
	}
}
