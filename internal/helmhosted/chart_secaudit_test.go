package helmhosted

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

// TestSecauditDuplicateChartYAMLDifferential builds a chart archive with two
// Chart.yaml entries. ParseArchive returns the first; Helm's archive loader
// strips the first path element of every entry and unmarshals each Chart.yaml
// it meets into the same metadata, so the later one wins.
func TestSecauditDuplicateChartYAMLDifferential(t *testing.T) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, e := range []struct{ name, body string }{
		{"acme/Chart.yaml", "apiVersion: v2\nname: acme\nversion: 1.0.0\n"},
		{"other/Chart.yaml", "apiVersion: v2\nname: other\nversion: 9.0.0\n"},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}

	md, err := ParseArchive(&buf)
	if err == nil {
		// Red until ParseArchive refuses an archive with more than one
		// Chart.yaml at depth one.
		t.Errorf("ParseArchive accepted two Chart.yaml entries and read %s %s", md.Name, md.Version)
	}
}
