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

func TestOCILayoutHoldsTheImage(t *testing.T) {
	b := OCIBuildMarked(OCIImage{Repo: "ns/app"}, "conformance-published:ns/app")
	files := map[string][]byte{}
	gz, err := gzip.NewReader(bytes.NewReader(OCILayout(b, "1.0.0")))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		files[h.Name], _ = io.ReadAll(tr)
	}

	for _, name := range []string{"oci-layout", "index.json",
		"blobs/sha256/" + strings.TrimPrefix(b.ConfigDigest, "sha256:"),
		"blobs/sha256/" + strings.TrimPrefix(b.LayerDigest, "sha256:"),
		"blobs/sha256/" + strings.TrimPrefix(b.ManifestDigest, "sha256:")} {
		if _, ok := files[name]; !ok {
			t.Errorf("layout has no %s", name)
		}
	}
	var index struct {
		Manifests []struct {
			Digest      string            `json:"digest"`
			Annotations map[string]string `json:"annotations"`
		} `json:"manifests"`
	}
	if err := json.Unmarshal(files["index.json"], &index); err != nil || len(index.Manifests) != 1 {
		t.Fatalf("index.json = %s, %v", files["index.json"], err)
	}
	if m := index.Manifests[0]; m.Digest != b.ManifestDigest || m.Annotations["org.opencontainers.image.ref.name"] != "1.0.0" {
		t.Fatalf("index entry = %+v", m)
	}

	// The layer holds the marker it was built with.
	lz, _ := gzip.NewReader(bytes.NewReader(b.Layer))
	lr := tar.NewReader(lz)
	h, err := lr.Next()
	if err != nil || h.Name != "marker.txt" {
		t.Fatalf("layer entry = %v, %v", h, err)
	}
	if body, _ := io.ReadAll(lr); string(body) != "conformance-published:ns/app" {
		t.Fatalf("marker = %q", body)
	}
}
