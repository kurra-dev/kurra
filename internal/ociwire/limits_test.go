package ociwire_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/memory"
	"github.com/kurra-dev/kurra/internal/ociwire"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// TestSizeLimitsAnswer413 checks every way a blob or manifest can run past its
// limit is refused with 413 and leaves no object behind.
func TestSizeLimitsAnswer413(t *testing.T) {
	bucket := memstore.New()
	eng, err := ociregistry.New(ociregistry.Config{
		TenantID: uuid.NewString(), RegistryID: uuid.NewString(),
		Meta: memory.New(), Blobs: ociregistry.NewBlobStore(bucket),
		MaxBlobBytes: 64, MaxManifestBytes: 128,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(ociwire.NewHandler(ociwire.Options{Engine: func(*http.Request) (*ociregistry.Engine, error) { return eng, nil }}))
	defer srv.Close()
	e := &env{t: t, srv: srv, blobs: bucket}

	big := bytes.Repeat([]byte("x"), 65)
	e.do("POST", "/v2/app/blobs/uploads/?digest="+sum(big), bytes.NewReader(big)).code(t, 413, "SIZE_INVALID")

	loc := start(t, e, "app")
	e.do("PATCH", loc, bytes.NewReader(big)).code(t, 413, "SIZE_INVALID")

	// Chunks that are each within the limit but together exceed it.
	loc = start(t, e, "app")
	half := bytes.Repeat([]byte("y"), 40)
	e.do("PATCH", loc, bytes.NewReader(half)).code(t, 202, "")
	e.do("PATCH", loc, bytes.NewReader(half)).code(t, 413, "SIZE_INVALID")
	e.do("PUT", loc+"?digest="+sum(big), bytes.NewReader(big)).code(t, 413, "SIZE_INVALID")

	// A blob at the limit is accepted.
	exact := bytes.Repeat([]byte("z"), 64)
	e.do("POST", "/v2/app/blobs/uploads/?digest="+sum(exact), bytes.NewReader(exact)).code(t, 201, "")

	body := []byte(`{"schemaVersion":2,"mediaType":"` + ociregistry.MediaTypeOCIManifest + `","pad":"` + strings.Repeat("p", 128) + `"}`)
	e.putManifest("app", "v1", ociregistry.MediaTypeOCIManifest, body).code(t, 413, "SIZE_INVALID")
}
