package helmhosted_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/signature"
)

const catalogEcosystem = "helm-published"

// catalogRow returns the chart version's catalog row, if it has one.
func (s *stack) catalogRow(name, version string) (catalog.Record, bool) {
	s.t.Helper()
	rec, err := s.catalog.Get(context.Background(), s.tenantID, catalogEcosystem, name, version, name+"-"+version+".tgz")
	if err != nil {
		return catalog.Record{}, false
	}
	return rec, true
}

// A published chart is listed in the catalog under its chart name and version,
// whether it came by `helm push` or by upload.
func TestCatalog_APublishedChartIsListed(t *testing.T) {
	s := newStack(t)
	pushed := newChart(t, "pushed", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "pushed", pushed, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	uploaded := newChart(t, "uploaded", "2.0.0", "a")
	if rec := s.adminUpload(s.regA, "admin", uploaded.archive, nil); rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}

	for name, c := range map[string]chart{"pushed": pushed, "uploaded": uploaded} {
		row, ok := s.catalogRow(name, c.version)
		if !ok {
			t.Fatalf("%s has no catalog row", name)
		}
		if row.SHA256 != sum(c.archive)[len("sha256:"):] || row.SizeBytes != int64(len(c.archive)) {
			t.Fatalf("%s row = %+v, want the archive's digest and size", name, row)
		}
		if row.RegistryID != "" {
			t.Fatalf("%s row names a mirror: %q", name, row.RegistryID)
		}
	}
}

// What checking the provenance file found is kept with the row, which is where
// package detail reads it.
func TestCatalog_TheRowKeepsTheProvenanceVerdict(t *testing.T) {
	s := newStack(t)
	signer := newSigner(t)
	fingerprint := s.register(s.regA, signer)

	for _, tc := range []struct {
		name  string
		c     chart
		state signature.State
		key   string
	}{
		{"signed", signed(t, signer, newChart(t, "signed", "1.0.0", "a")), signature.StateVerified, fingerprint},
		{"plain", newChart(t, "plain", "1.0.0", "a"), signature.StateUnsigned, ""},
	} {
		if rec := s.push(s.regA.Hostname, "member", tc.name, tc.c, created1); rec.Code != http.StatusCreated {
			t.Fatalf("%s push = %d %s", tc.name, rec.Code, rec.Body)
		}
		row, ok := s.catalogRow(tc.name, "1.0.0")
		if !ok {
			t.Fatalf("%s has no catalog row", tc.name)
		}
		got, found, err := s.gateway.HostedVerification(context.Background(), s.tenantID, row.StorageKey)
		if err != nil || !found || got.State != tc.state || got.KeyID != tc.key {
			t.Fatalf("%s verdict = %+v, %v, %v; want %s by %q", tc.name, got, found, err, tc.state, tc.key)
		}
	}
}

// Pushing the chart again with its provenance file updates the verdict of the
// row it already has instead of adding another.
func TestCatalog_APushWithProvenanceUpdatesTheVerdict(t *testing.T) {
	s := newStack(t)
	signer := newSigner(t)
	fingerprint := s.register(s.regA, signer)
	plain := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", plain, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(s.regA.Hostname, "member", "mychart", signed(t, signer, plain), created2); rec.Code != http.StatusCreated {
		t.Fatalf("push with provenance = %d %s", rec.Code, rec.Body)
	}
	row, ok := s.catalogRow("mychart", "1.0.0")
	if !ok {
		t.Fatal("the chart has no catalog row")
	}
	got, found, err := s.gateway.HostedVerification(context.Background(), s.tenantID, row.StorageKey)
	if err != nil || !found || got.State != signature.StateVerified || got.KeyID != fingerprint {
		t.Fatalf("verdict = %+v, %v, %v; want verified by %s", got, found, err, fingerprint)
	}
}

// A refused push leaves no row, and a version that is removed is not listed
// until it is restored.
func TestCatalog_FollowsRemovalAndRestore(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	path := "/registries/" + s.regA.ID + "/helm-charts"
	body := map[string]any{"name": "mychart", "version": "1.0.0"}

	if rec := s.api(http.MethodPost, path+"/remove", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if _, ok := s.catalogRow("mychart", "1.0.0"); ok {
		t.Fatal("a removed chart is still listed")
	}
	if rec := s.api(http.MethodPost, path+"/restore", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	if _, ok := s.catalogRow("mychart", "1.0.0"); !ok {
		t.Fatal("a restored chart is not listed")
	}
}

// The ChartMuseum DELETE and the registry's own DELETE remove the version as
// an administrator does, and the row goes with it.
func TestCatalog_OtherRemovalsDropTheRow(t *testing.T) {
	s := newStack(t)
	viaMuseum := newChart(t, "museum", "1.0.0", "a")
	viaRegistry := newChart(t, "registry", "1.0.0", "a")
	for name, c := range map[string]chart{"museum": viaMuseum, "registry": viaRegistry} {
		if rec := s.push(s.regA.Hostname, "member", name, c, created1); rec.Code != http.StatusCreated {
			t.Fatalf("%s push = %d %s", name, rec.Code, rec.Body)
		}
	}

	if rec := s.classic(http.MethodDelete, "/helm/"+s.regA.Slug+"/api/charts/museum/1.0.0", "admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("ChartMuseum delete = %d %s", rec.Code, rec.Body)
	}
	if _, ok := s.catalogRow("museum", "1.0.0"); ok {
		t.Fatal("a chart removed with a ChartMuseum DELETE is still listed")
	}

	if rec := s.do(s.regA.Hostname, http.MethodDelete, "/v2/registry/manifests/1.0.0", "admin", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("registry delete = %d %s", rec.Code, rec.Body)
	}
	if _, ok := s.catalogRow("registry", "1.0.0"); ok {
		t.Fatal("a chart removed with a registry DELETE is still listed")
	}
}
