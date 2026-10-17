package fixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestOCIChartIsAHelmArtifact(t *testing.T) {
	b, ok := OCIBuiltFor("conf-t1/hsimple")
	if !ok {
		t.Fatal("the default set has no chart conf/hsimple")
	}

	var m struct {
		Config struct {
			MediaType string `json:"mediaType"`
		} `json:"config"`
		Layers []struct {
			MediaType string `json:"mediaType"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(b.Manifest, &m); err != nil {
		t.Fatal(err)
	}
	if m.Config.MediaType != "application/vnd.cncf.helm.config.v1+json" || len(m.Layers) != 1 ||
		m.Layers[0].MediaType != "application/vnd.cncf.helm.chart.content.v1.tar+gzip" {
		t.Fatalf("manifest = %s", b.Manifest)
	}

	// The layer is the chart archive, and its Chart.yaml holds the marker.
	zr, err := gzip.NewReader(bytes.NewReader(b.Layer))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	h, err := tr.Next()
	if err != nil || h.Name != "hsimple/Chart.yaml" {
		t.Fatalf("first entry = %v, %v", h, err)
	}
	body, _ := io.ReadAll(tr)
	if !strings.Contains(string(body), "name: hsimple") || !strings.Contains(string(body), OCIMarker("conf-t1/hsimple")) {
		t.Fatalf("Chart.yaml = %q", body)
	}
	if !strings.Contains(string(b.Config), `"name":"hsimple"`) {
		t.Fatalf("config = %s", b.Config)
	}

	// An image of the same set is still an image.
	img, _ := OCIBuiltFor("conf/simple")
	if !bytes.Contains(img.Manifest, []byte("application/vnd.oci.image.layer.v1.tar+gzip")) {
		t.Fatalf("image manifest = %s", img.Manifest)
	}
}
