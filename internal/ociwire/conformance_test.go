package ociwire_test

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/memory"
	"github.com/kurra-dev/kurra/internal/ociregistry/pgtest"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	"github.com/kurra-dev/kurra/internal/ociwire"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	s3store "github.com/kurra-dev/kurra/internal/storage/s3"
)

// conformanceEngine returns the engine to serve: over in-memory stores, or,
// with OCI_CONFORMANCE_LIVE set, over a fresh registry in PostgreSQL and an
// S3-compatible bucket (KURRA_TEST_DATABASE_URL and KURRA_TEST_S3_*). The
// live registry's rows and objects are removed when the test ends.
func conformanceEngine(t *testing.T) *ociregistry.Engine {
	t.Helper()
	cfg := ociregistry.Config{TenantID: uuid.NewString(), RegistryID: uuid.NewString(), Meta: memory.New()}
	var bucket storage.Store = memstore.New()
	if os.Getenv("OCI_CONFORMANCE_LIVE") != "" {
		endpoint := os.Getenv("KURRA_TEST_S3_ENDPOINT")
		if endpoint == "" {
			t.Skip("KURRA_TEST_S3_ENDPOINT not set")
		}
		f := pgtest.New(t)
		s3, err := s3store.New(context.Background(), s3store.Config{
			Bucket: os.Getenv("KURRA_TEST_S3_BUCKET"), Region: os.Getenv("KURRA_TEST_S3_REGION"), Endpoint: endpoint, ForcePathStyle: true,
			AccessKeyID: os.Getenv("KURRA_TEST_S3_ACCESS_KEY_ID"), SecretAccessKey: os.Getenv("KURRA_TEST_S3_SECRET_ACCESS_KEY"),
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := s3.DeletePrefix(context.Background(), f.A.RegistryID+"/"); err != nil {
				t.Errorf("cleanup: %v", err)
			}
		})
		bucket = s3
		cfg.TenantID, cfg.RegistryID, cfg.Meta = f.A.TenantID, f.A.RegistryID, ocipg.New(f.DB)
	}
	cfg.Blobs = ociregistry.NewBlobStore(bucket)
	eng, err := ociregistry.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return eng
}

// TestServeForConformance serves the handler on OCI_CONFORMANCE_LISTEN until
// interrupted, so the OCI conformance suite can run against it (see the
// test-conformance-oci-hosted make targets). It skips when the variable is
// unset.
func TestServeForConformance(t *testing.T) {
	addr := os.Getenv("OCI_CONFORMANCE_LISTEN")
	if addr == "" {
		t.Skip("OCI_CONFORMANCE_LISTEN not set")
	}
	eng := conformanceEngine(t)
	h := ociwire.NewHandler(ociwire.Options{Engine: func(*http.Request) (*ociregistry.Engine, error) { return eng, nil }})
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	t.Logf("serving on %s", strings.TrimSpace(ln.Addr().String()))
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
}
