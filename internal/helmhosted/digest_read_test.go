package helmhosted_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/helmhosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
)

func (s *stack) manifestStatus(method, ref string) int {
	s.t.Helper()
	return s.do(s.regA.Hostname, method, "/v2/mychart/manifests/"+ref, "member", nil, "Accept", ociregistry.MediaTypeOCIManifest).Code
}

// A chart pushed by digest and never tagged is not published, so it is not
// served by digest to a reader. A token that may push reads it back for a
// short while, as Helm 4 does between its digest push and its tag.
func TestHelm_AnUnpublishedChartManifestIsNotServedByDigest(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	s.putBlobs(t, s.regA.Hostname, "mychart", c.config, c.archive)
	m := c.manifest(created1)
	if rec := s.putManifest(sum(m), m, ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("manifest by digest = %d %s", rec.Code, rec.Body)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		if got := s.do(s.regA.Hostname, method, "/v2/mychart/manifests/"+sum(m), "readonly", nil, "Accept", ociregistry.MediaTypeOCIManifest).Code; got != http.StatusNotFound {
			t.Fatalf("%s by a reader of an unpublished manifest by digest = %d", method, got)
		}
		if got := s.manifestStatus(method, sum(m)); got != http.StatusOK {
			t.Fatalf("%s by the pusher of a just-pushed manifest by digest = %d", method, got)
		}
	}

	// Past the window, the pusher no longer sees it either.
	old := sum([]byte("an old unpublished chart manifest"))
	scope := ociregistry.Scope{TenantID: s.tenantID, RegistryID: s.regA.ID}
	if _, err := s.meta.PutManifest(context.Background(), scope, "mychart", ociregistry.Manifest{
		Digest: old, MediaType: ociregistry.MediaTypeOCIManifest, Size: 10, StorageKey: "old/" + old,
		CreatedAt: time.Now().Add(-time.Hour),
	}, ""); err != nil {
		t.Fatalf("store the manifest: %v", err)
	}
	if got := s.manifestStatus(http.MethodGet, old); got != http.StatusNotFound {
		t.Fatalf("GET by the pusher of an old unpublished manifest = %d", got)
	}

	if rec := s.putManifest("1.0.0", m, ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("tagging = %d %s", rec.Code, rec.Body)
	}
	for _, ref := range []string{sum(m), "1.0.0"} {
		if got := s.manifestStatus(http.MethodGet, ref); got != http.StatusOK {
			t.Fatalf("GET %s of a published manifest = %d", ref, got)
		}
	}
}

// Another manifest of a removed version, pushed by digest beside it, goes with
// the version: removal cannot be undone by pulling the sibling.
func TestHelm_ARemovedVersionTakesItsSiblingDigestPushesWithIt(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	sibling := c.manifest(created2)
	if rec := s.putManifest(sum(sibling), sibling, ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("sibling by digest = %d %s", rec.Code, rec.Body)
	}

	path := "/registries/" + s.regA.ID + "/helm-charts"
	if rec := s.api(http.MethodPost, path+"/remove", "admin", map[string]any{"name": "mychart", "version": "1.0.0"}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, ref := range []string{sum(c.manifest(created1)), sum(sibling)} {
			if got := s.manifestStatus(method, ref); got != http.StatusNotFound {
				t.Fatalf("%s %s after the removal = %d", method, ref, got)
			}
		}
	}

	// An administrator can still delete the hidden manifest by digest.
	if rec := s.do(s.regA.Hostname, http.MethodDelete, "/v2/mychart/manifests/"+sum(sibling), "admin", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("delete of the hidden manifest = %d %s", rec.Code, rec.Body)
	}
	// Nothing names the archive now.
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/blobs/"+sum(c.archive), "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("archive blob after both manifests were removed = %d", rec.Code)
	}
}

// A stored manifest that carries a subject and declares itself Helm content is
// neither served nor listed as a referrer.
func TestHelm_AStoredChartShapedReferrerIsHidden(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	subject := sum(c.manifest(created1))

	// Stored through the metadata store, as a row from before the gate refused it.
	legacy := sum([]byte("a stored chart-shaped referrer"))
	scope := ociregistry.Scope{TenantID: s.tenantID, RegistryID: s.regA.ID}
	_, err := s.meta.PutManifest(context.Background(), scope, "mychart", ociregistry.Manifest{
		Digest: legacy, MediaType: ociregistry.MediaTypeOCIManifest, Size: 10, StorageKey: "legacy/" + legacy,
		ArtifactType: helmhosted.MediaTypeConfig, SubjectDigest: subject, CreatedAt: time.Now(),
	}, "")
	if err != nil {
		t.Fatalf("store the manifest: %v", err)
	}
	if got := s.manifestStatus(http.MethodGet, legacy); got != http.StatusNotFound {
		t.Fatalf("GET of a chart-shaped referrer = %d", got)
	}
	if got := s.referrers(t, subject); len(got) != 0 {
		t.Fatalf("referrers = %v", got)
	}
}
