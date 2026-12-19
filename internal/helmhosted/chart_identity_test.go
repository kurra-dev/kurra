package helmhosted

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type chartEntry struct {
	name, body string
	typeflag   byte
}

func chartArchive(t *testing.T, entries ...chartEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: e.typeflag}
		if e.typeflag == tar.TypeXGlobalHeader {
			hdr = &tar.Header{Typeflag: e.typeflag, PAXRecords: map[string]string{"comment": "abc"}}
		}
		if err := tw.WriteHeader(hdr); err != nil {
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
	return buf.Bytes()
}

const acmeChart = "apiVersion: v2\nname: acme\nversion: 1.0.0\n"

// The name and version kurra reads are the ones Helm will: a chart Helm could
// read another identity from is refused.
func TestParseArchiveRefusesAnAmbiguousIdentity(t *testing.T) {
	const other = "apiVersion: v2\nname: other\nversion: 9.0.0\n"
	chart := chartEntry{"acme/Chart.yaml", acmeChart, tar.TypeReg}
	yaml := func(s string) []chartEntry { return []chartEntry{{"acme/Chart.yaml", s, tar.TypeReg}} }
	for name, entries := range map[string][]chartEntry{
		"backslash":       {chart, {`acme\Chart.yaml`, other, tar.TypeReg}},
		"dot directory":   {chart, {"./Chart.yaml", other, tar.TypeReg}},
		"double slash":    {chart, {"acme//Chart.yaml", other, tar.TypeReg}},
		"parent":          {chart, {"../acme/Chart.yaml", other, tar.TypeReg}},
		"absolute":        {chart, {"/acme/Chart.yaml", other, tar.TypeReg}},
		"contiguous type": {chart, {"acme/Chart.yaml", other, tar.TypeCont}},
		"upper-case key":  yaml(acmeChart + "Version: 9.0.0\n"),
		"folded key":      yaml(acmeChart + "ver\u017fion: 9.0.0\n"),
		"merge key":       yaml(acmeChart + "<<: {version: 9.0.0}\n"),
	} {
		t.Run(name, func(t *testing.T) {
			if md, err := ParseArchive(bytes.NewReader(chartArchive(t, entries...))); err == nil {
				t.Errorf("accepted, as %s %s", md.Name, md.Version)
			}
		})
	}
}

// The chart config a client pushes is read by Helm as Chart.yaml is.
func TestParseConfigRefusesAFoldedKey(t *testing.T) {
	if _, err := parseConfig([]byte(`{"name":"acme","version":"1.0.0"}`)); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"Version", "ver\u017fion", "NAME"} {
		if md, err := parseConfig([]byte(`{"name":"acme","version":"1.0.0","` + key + `":"9.0.0"}`)); err == nil {
			t.Errorf("%q: accepted, as %s %s", key, md.Name, md.Version)
		}
	}
}

// What packaging tools write is still read: directories, a git archive's global
// header, subcharts, unknown keys and anchors.
func TestParseArchiveReadsOrdinaryArchives(t *testing.T) {
	md, err := ParseArchive(bytes.NewReader(chartArchive(t,
		chartEntry{typeflag: tar.TypeXGlobalHeader},
		chartEntry{"acme/", "", tar.TypeDir},
		chartEntry{"acme/Chart.yaml", "x-version: &v 1.0.0\nname: acme\nversion: *v\nappVersion: \"2\"\n", tar.TypeReg},
		chartEntry{"acme/charts/", "", tar.TypeDir},
		chartEntry{"acme/charts/dep/Chart.yaml", "name: dep\nversion: 3.0.0\n", tar.TypeReg},
		chartEntry{"acme/templates/..data.yaml", "", tar.TypeReg},
	)))
	if err != nil || md.Name != "acme" || md.Version != "1.0.0" {
		t.Fatalf("read %s %s, %v", md.Name, md.Version, err)
	}
}

func TestParseArchiveReadsWhatHelmPackages(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed")
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"create", "acme"}, {"package", "acme"}} {
		cmd := exec.Command(helm, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("helm %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	chart, err := os.ReadFile(filepath.Join(dir, "acme-0.1.0.tgz"))
	if err != nil {
		t.Fatal(err)
	}
	if md, err := ParseArchive(bytes.NewReader(chart)); err != nil || md.Name != "acme" || md.Version != "0.1.0" {
		t.Fatalf("read %s %s, %v", md.Name, md.Version, err)
	}
}

// A chart stored before its keys were held to their spelling is still listed.
func TestIndexEntryOfListsAStoredChartWithAFoldedKey(t *testing.T) {
	if _, err := indexEntryOf(map[string]any{"name": "acme", "version": "1.0.0", "Home": "https://example.test"}); err != nil {
		t.Fatal(err)
	}
}
