package ociwire_test

import (
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/memory"
	"github.com/kurra-dev/kurra/internal/ociwire"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// TestServeForConformance serves the handler over in-memory stores on
// OCI_CONFORMANCE_LISTEN until interrupted, so the OCI conformance suite can
// run against it (see the test-conformance-oci-hosted make target). It skips
// when the variable is unset.
func TestServeForConformance(t *testing.T) {
	addr := os.Getenv("OCI_CONFORMANCE_LISTEN")
	if addr == "" {
		t.Skip("OCI_CONFORMANCE_LISTEN not set")
	}
	eng, err := ociregistry.New(ociregistry.Config{
		TenantID: uuid.NewString(), RegistryID: uuid.NewString(),
		Meta: memory.New(), Blobs: ociregistry.NewBlobStore(memstore.New()),
	})
	if err != nil {
		t.Fatal(err)
	}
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
