package ociwire_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"testing"
	"time"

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

// TestRemovalAndCollectionOnS3 removes an image, purges it and collects the
// garbage over PostgreSQL metadata and a live bucket: the manifest object goes
// with the purge, the layers once their grace period has passed.
func TestRemovalAndCollectionOnS3(t *testing.T) {
	endpoint := os.Getenv("KURRA_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("KURRA_TEST_S3_ENDPOINT not set")
	}
	f := pgtest.New(t)
	ctx := context.Background()
	bucket, err := s3store.New(ctx, s3store.Config{
		Bucket: os.Getenv("KURRA_TEST_S3_BUCKET"), Region: os.Getenv("KURRA_TEST_S3_REGION"), Endpoint: endpoint, ForcePathStyle: true,
		AccessKeyID: os.Getenv("KURRA_TEST_S3_ACCESS_KEY_ID"), SecretAccessKey: os.Getenv("KURRA_TEST_S3_SECRET_ACCESS_KEY"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := bucket.DeletePrefix(context.Background(), f.A.RegistryID+"/"); err != nil {
			t.Errorf("cleanup: %v", err)
		}
	})
	now := time.Now().UTC()
	engine := func() *ociregistry.Engine {
		e, err := ociregistry.New(ociregistry.Config{
			TenantID: f.A.TenantID, RegistryID: f.A.RegistryID, Meta: ocipg.New(f.DB), Blobs: ociregistry.NewBlobStore(bucket),
			Now: func() time.Time { return now },
		})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	count := func() int {
		page, err := bucket.ListPrefix(ctx, f.A.RegistryID+"/", "", 100)
		if err != nil {
			t.Fatal(err)
		}
		return len(page.Objects)
	}

	e := engine()
	cfg, layer := []byte(`{"os":"linux"}`), []byte("layer on s3")
	for _, d := range [][]byte{cfg, layer} {
		if _, err := e.PutBlob(ctx, "app", sum(d), bytes.NewReader(d)); err != nil {
			t.Fatal(err)
		}
	}
	m := []byte(fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":%q,"size":%d},"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar","digest":%q,"size":%d}]}`,
		ociregistry.MediaTypeOCIManifest, sum(cfg), len(cfg), sum(layer), len(layer)))
	if _, err := e.PutManifest(ctx, "app", "v1", "", m); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 3 {
		t.Fatalf("%d objects after the push, want 3", n)
	}

	if _, err := e.RemoveManifests(ctx, "app", "v1", "user-1", "test"); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 3 {
		t.Fatalf("%d objects after the removal, want all 3 kept for a restore", n)
	}
	if _, err := e.PurgeManifests(ctx, "app", ""); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 2 {
		t.Fatalf("%d objects after the purge, want the 2 blobs", n)
	}

	// The layers go once nothing names them and their grace period has passed.
	if res, err := engine().CollectGarbage(ctx, ociregistry.GCOptions{RetentionDays: 30}); err != nil || res.Objects != 0 {
		t.Fatalf("collection inside the grace period = %+v, %v", res, err)
	}
	now = now.Add(48 * time.Hour)
	res, err := engine().CollectGarbage(ctx, ociregistry.GCOptions{RetentionDays: 30})
	if err != nil || res.Blobs != 2 || res.Objects != 2 {
		t.Fatalf("collection after the grace period = %+v, %v", res, err)
	}
	if n := count(); n != 0 {
		t.Fatalf("%d objects left after collection, want none", n)
	}
}
