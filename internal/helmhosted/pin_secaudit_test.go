package helmhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/ociregistry"
)

// secaudit probe: a referrer whose layer is the chart archive's own blob keeps
// the archive readable by digest after the version is removed.
func TestSecaudit_ReferrerPinsRemovedChartArchive(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	chartDigest := sum(c.manifest(created1))

	ref := referrerManifest(chartDigest, c.archive, cosignSigType)
	if rec := s.putManifest(sum(ref), ref, ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("referrer pinning the archive = %d %s", rec.Code, rec.Body)
	}

	path := "/registries/" + s.regA.ID + "/helm-charts"
	if rec := s.api(http.MethodPost, path+"/remove", "admin", map[string]any{"name": "mychart", "version": "1.0.0"}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	t.Logf("chart manifest by digest after removal = %d", s.manifestStatus(http.MethodGet, chartDigest))
	blob := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/blobs/"+sum(c.archive), "member", nil)
	t.Logf("archive blob by digest after removal = %d (len %d)", blob.Code, blob.Body.Len())
	refGet := s.manifestStatus(http.MethodGet, sum(ref))
	t.Logf("referrer manifest by digest after removal = %d", refGet)
	t.Logf("referrers of the removed chart: %v", s.referrers(t, chartDigest))
	if blob.Code == http.StatusOK {
		t.Errorf("removed chart archive still served by digest through a pinning referrer")
	}
}
