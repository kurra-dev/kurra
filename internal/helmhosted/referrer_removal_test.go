package helmhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/ociregistry"
)

// A referrer whose layer is the chart archive's own blob must not keep the
// archive readable by digest once the version is removed: the removal takes
// the referrer with it, and restoring the version brings it back.
func TestReferrerOfRemovedChartIsRemovedAndRestored(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	chartDigest := sum(c.manifest(created1))

	ref := referrerManifest(chartDigest, c.archive, cosignSigType)
	if rec := s.putManifest(sum(ref), ref, ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("referrer naming the archive = %d %s", rec.Code, rec.Body)
	}

	path := "/registries/" + s.regA.ID + "/helm-charts"
	body := map[string]any{"name": "mychart", "version": "1.0.0"}
	if rec := s.api(http.MethodPost, path+"/remove", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	archiveURL := "/v2/mychart/blobs/" + sum(c.archive)
	if got := s.manifestStatus(http.MethodGet, chartDigest); got != http.StatusNotFound {
		t.Errorf("chart manifest by digest after removal = %d", got)
	}
	if rec := s.do(s.regA.Hostname, http.MethodGet, archiveURL, "member", nil); rec.Code == http.StatusOK {
		t.Errorf("removed chart archive still served by digest through a referrer")
	}
	if got := s.manifestStatus(http.MethodGet, sum(ref)); got != http.StatusNotFound {
		t.Errorf("referrer by digest after removal = %d", got)
	}
	if got := s.referrers(t, chartDigest); len(got) != 0 {
		t.Errorf("referrers of the removed chart = %v", got)
	}

	// Nothing can be attached to the removed chart.
	late := referrerManifest(chartDigest, []byte("late"), cosignSigType)
	if rec := s.putManifest(sum(late), late, ociregistry.MediaTypeOCIManifest); rec.Code == http.StatusCreated {
		t.Errorf("referrer pushed after the removal = %d", rec.Code)
	}

	if rec := s.api(http.MethodPost, path+"/restore", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	if got := s.manifestStatus(http.MethodGet, chartDigest); got != http.StatusOK {
		t.Errorf("chart manifest by digest after restore = %d", got)
	}
	if got := s.manifestStatus(http.MethodGet, sum(ref)); got != http.StatusOK {
		t.Errorf("referrer by digest after restore = %d", got)
	}
	if rec := s.do(s.regA.Hostname, http.MethodGet, archiveURL, "member", nil); rec.Code != http.StatusOK {
		t.Errorf("archive after restore = %d", rec.Code)
	}
	if got := s.referrers(t, chartDigest); len(got) != 1 {
		t.Errorf("referrers after restore = %v", got)
	}
}
