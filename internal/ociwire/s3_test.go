package ociwire_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/pgtest"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	s3store "github.com/kurra-dev/kurra/internal/storage/s3"
)

// TestPushPullOnS3 pushes and pulls an image through PostgreSQL metadata and a
// live S3-compatible bucket. It skips without KURRA_TEST_DATABASE_URL and
// KURRA_TEST_S3_ENDPOINT.
func TestPushPullOnS3(t *testing.T) {
	endpoint := os.Getenv("KURRA_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("KURRA_TEST_S3_ENDPOINT not set")
	}
	f := pgtest.New(t)
	bucket, err := s3store.New(context.Background(), s3store.Config{
		Bucket: os.Getenv("KURRA_TEST_S3_BUCKET"), Region: os.Getenv("KURRA_TEST_S3_REGION"), Endpoint: endpoint, ForcePathStyle: true,
		AccessKeyID: os.Getenv("KURRA_TEST_S3_ACCESS_KEY_ID"), SecretAccessKey: os.Getenv("KURRA_TEST_S3_SECRET_ACCESS_KEY"),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Everything the test writes lives under the two fresh registries' prefixes.
	t.Cleanup(func() {
		for _, s := range []ociregistry.Scope{f.A, f.B} {
			if _, err := bucket.DeletePrefix(context.Background(), s.RegistryID+"/"); err != nil {
				t.Errorf("cleanup: %v", err)
			}
		}
	})
	e := newEnvOn(t, ocipg.New(f.DB), f.A, f.B, bucket)

	// A layer pushed in three chunks, a monolithic config, then the manifest.
	layer := bytes.Repeat([]byte("kurra-layer-"), 300_000) // 3.6 MB
	third := len(layer) / 3
	loc := start(t, e, "app")
	for i, p := range [][]byte{layer[:third], layer[third : 2*third], layer[2*third:]} {
		off := third * i
		e.do("PATCH", loc, bytes.NewReader(p), "Content-Range", fmt.Sprintf("%d-%d", off, off+len(p)-1)).code(t, 202, "")
	}
	e.do("PUT", loc+"?digest="+sum(layer), nil).code(t, 201, "")
	cfg := []byte(`{"os":"linux"}`)
	cd := e.pushBlob("app", cfg)
	m := []byte(fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":%q,"size":%d},"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar","digest":%q,"size":%d}]}`,
		ociregistry.MediaTypeOCIManifest, cd, len(cfg), sum(layer), len(layer)))
	e.putManifest("app", "v1", ociregistry.MediaTypeOCIManifest, m).code(t, 201, "")

	g := e.do("GET", "/v2/app/blobs/"+sum(layer), nil)
	g.code(t, 200, "")
	if !bytes.Equal(g.body, layer) {
		t.Fatal("pulled layer differs from the pushed one")
	}
	r := e.do("GET", "/v2/app/blobs/"+sum(layer), nil, "Range", "bytes=1000-1999")
	r.code(t, 206, "")
	if !bytes.Equal(r.body, layer[1000:2000]) {
		t.Fatal("ranged pull differs")
	}
	if got := e.do("GET", "/v2/app/manifests/v1", nil); !bytes.Equal(got.body, m) {
		t.Fatalf("pulled manifest differs")
	}

	// The only objects are the layer, the config and the manifest.
	n := 0
	page, err := bucket.ListPrefix(context.Background(), f.A.RegistryID+"/", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for range page.Objects {
		n++
	}
	if n != 3 {
		t.Fatalf("%d objects under the registry prefix, want 3: %v", n, page.Objects)
	}
	e.do("HEAD", "/v2/app/blobs/"+sum(layer), nil, "X-Registry", "b").code(t, 404, "")
}
