package fixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"strings"
	"time"
)

// OCILayout is the image b as a gzipped tar of an OCI image layout, with its
// manifest tagged tag: the form skopeo reads as oci:<dir>:<tag> once unpacked.
// A scenario sends it to a client container to push an image from.
func OCILayout(b OCIBuilt, tag string) []byte {
	index, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"manifests": []any{map[string]any{
			"mediaType":   "application/vnd.oci.image.manifest.v1+json",
			"digest":      b.ManifestDigest,
			"size":        len(b.Manifest),
			"annotations": map[string]string{"org.opencontainers.image.ref.name": tag},
		}},
	})
	blob := func(digest string) string { return "blobs/sha256/" + strings.TrimPrefix(digest, "sha256:") }

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		body []byte
	}{
		{"oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`)},
		{"index.json", index},
		{blob(b.ConfigDigest), b.Config},
		{blob(b.LayerDigest), b.Layer},
		{blob(b.ManifestDigest), b.Manifest},
	} {
		_ = tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body)), ModTime: time.Unix(1577836800, 0)})
		_, _ = tw.Write(f.body)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}
