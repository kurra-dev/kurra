package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
)

func serveTerraformVersions(t *testing.T, handler http.HandlerFunc, limit int64) *httptest.ResponseRecorder {
	t.Helper()
	upstream := httptest.NewServer(handler)
	defer upstream.Close()

	origUpstream, origLimit := terraformProvidersUpstream, terraformMetadataMaxBytes
	terraformProvidersUpstream, terraformMetadataMaxBytes = upstream.URL, limit
	defer func() { terraformProvidersUpstream, terraformMetadataMaxBytes = origUpstream, origLimit }()

	rec := httptest.NewRecorder()
	c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/terraform/providers/v1/hashicorp/random/versions", nil))
	c.Params = gin.Params{{Key: "namespace", Value: "hashicorp"}, {Key: "type", Value: "random"}}
	terraformProviderVersionsHandler(c)
	c.Writer.WriteHeaderNow()
	return rec
}

// TestTerraformProxyJSON_OversizeMetadataIs502 covers UP-TF-02: an endless
// upstream body is cut off near the cap and answered with 502.
func TestTerraformProxyJSON_OversizeMetadataIs502(t *testing.T) {
	const limit = 4096
	var written atomic.Int64
	rec := serveTerraformVersions(t, func(w http.ResponseWriter, r *http.Request) {
		chunk := []byte(strings.Repeat("x", 1024))
		for r.Context().Err() == nil {
			n, err := w.Write(chunk)
			written.Add(int64(n))
			if err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	}, limit)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body: %.200s)", rec.Code, rec.Body.String())
	}
	// Socket buffers let the server run ahead of the reader; an unbounded read would never stop.
	if got := written.Load(); got > 16<<20 {
		t.Fatalf("upstream wrote %d bytes before the client stopped reading, want a stop near the %d byte cap", got, limit)
	}
}

func TestTerraformProxyJSON_AtLimitMetadataStillServed(t *testing.T) {
	const limit = 4096
	prefix, suffix := `{"versions":[],"pad":"`, `"}`
	doc := prefix + strings.Repeat("a", limit-len(prefix)-len(suffix)) + suffix
	rec := serveTerraformVersions(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(doc))
	}, limit)

	if rec.Code != http.StatusOK || rec.Body.Len() != limit {
		t.Fatalf("status = %d, len = %d, want 200 and %d bytes", rec.Code, rec.Body.Len(), limit)
	}
}
