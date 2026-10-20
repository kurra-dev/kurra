package helmhosted_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/helmhosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
)

// subjectManifest is the chart's ordinary manifest with a subject descriptor
// added: a chart dressed as a referrer.
func subjectManifest(c chart) []byte {
	m := map[string]any{
		"schemaVersion": 2,
		"config":        map[string]any{"mediaType": helmhosted.MediaTypeConfig, "digest": sum(c.config), "size": len(c.config)},
		"layers":        []map[string]any{{"mediaType": helmhosted.MediaTypeChart, "digest": sum(c.archive), "size": len(c.archive)}},
		"subject":       map[string]any{"mediaType": ociregistry.MediaTypeOCIManifest, "digest": sum([]byte("some other manifest")), "size": 100},
	}
	b, _ := json.Marshal(m)
	return b
}

// putBlobs uploads each blob to repo, monolithically.
func (s *stack) putBlobs(t *testing.T, host, repo string, blobs ...[]byte) {
	t.Helper()
	for _, blob := range blobs {
		start := s.do(host, http.MethodPost, "/v2/"+repo+"/blobs/uploads/", "member", nil)
		if put := s.do(host, http.MethodPut, start.Header().Get("Location")+"?digest="+sum(blob), "member", blob); put.Code != http.StatusCreated {
			t.Fatalf("blob upload = %d %s", put.Code, put.Body)
		}
	}
}

// A chart is never a referrer: a manifest that carries the Helm media types and
// a subject is refused whether it is pushed by digest or under the version tag,
// so it cannot skip the chart binding, tombstone, immutability and provenance
// rules or be listed as an attachment of another manifest.
func TestHelm_AChartShapedManifestWithASubjectIsRefused(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	s.putBlobs(t, s.regA.Hostname, "mychart", c.config, c.archive)

	m := subjectManifest(c)
	wantOCIError(t, s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/"+sum(m), "member", m, "Content-Type", ociregistry.MediaTypeOCIManifest),
		http.StatusBadRequest, "MANIFEST_INVALID", "cannot be a referrer")
	wantOCIError(t, s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/1.0.0", "member", m, "Content-Type", ociregistry.MediaTypeOCIManifest),
		http.StatusBadRequest, "MANIFEST_INVALID", "must be pushed by digest")

	if got, _ := s.indexVersions(s.regA, "member"); len(got) != 0 {
		t.Fatalf("a subject manifest left a listed version: %v", got)
	}
	rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/"+sum(m), "member", nil, "Accept", ociregistry.MediaTypeOCIManifest)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("a refused manifest is served by digest: %d", rec.Code)
	}
}
