package helmhosted_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/helmhosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
)

// subjectManifest is the chart's ordinary manifest with a subject descriptor
// added, as a referrer carries. A referrer is pushed by digest; pushing one
// under a tag is the Finding 4 attack — it occupies a chart version tag while
// the gate's early return for a subject skips every chart rule.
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

// A manifest that carries a subject must not be accepted under a version tag:
// a referrer belongs at a digest, and a tagged subject manifest would skip the
// chart binding, tombstone, immutability and provenance rules and leave a
// version served by `helm pull oci://` that index.yaml never lists and admin
// removal cannot take down. Regression guard for
// the 2026-10-18 security audit Finding 4.
func TestHelm_ASubjectManifestUnderATagIsRefused(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")

	for _, blob := range [][]byte{c.config, c.archive} {
		start := s.do(s.regA.Hostname, http.MethodPost, "/v2/mychart/blobs/uploads/", "member", nil)
		if put := s.do(s.regA.Hostname, http.MethodPut, start.Header().Get("Location")+"?digest="+sum(blob), "member", blob); put.Code != http.StatusCreated {
			t.Fatalf("blob upload = %d %s", put.Code, put.Body)
		}
	}

	m := subjectManifest(c)
	// By digest a referrer is fine.
	if rec := s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/"+sum(m), "member", m, "Content-Type", ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("referrer by digest = %d %s", rec.Code, rec.Body)
	}
	// Under the version tag it must be refused, not waved through.
	rec := s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/1.0.0", "member", m, "Content-Type", ociregistry.MediaTypeOCIManifest)
	if rec.Code == http.StatusCreated {
		t.Fatalf("a subject manifest was accepted under the tag 1.0.0, skipping the chart rules")
	}
	if got, _ := s.indexVersions(s.regA, "member"); len(got) != 0 {
		t.Fatalf("a tagged subject manifest left a listed version: %v", got)
	}
}
