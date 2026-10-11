package npmhosted_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/npmhosted"
)

// ingestCall is one IngestProvenance invocation.
type ingestCall struct {
	tenantID, ecosystem, name, digest string
	evidence                          []byte
}

// fakeProvenanceIngester records what a publish hands to the provenance
// ingester; the real Sigstore verifier is exercised where it lives.
type fakeProvenanceIngester struct {
	mu    sync.Mutex
	calls []ingestCall
	err   error
}

func (f *fakeProvenanceIngester) IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest string, evidence []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, ingestCall{tenantID, ecosystem, name, digest, evidence})
	return f.err
}

// publishBodyWithBundle builds the shape a genuine `npm publish
// --provenance` sends: two _attachments (the tarball, and a
// "<name>-<version>.sigstore" bundle), the latter's `data` a plain (not
// base64) JSON string, as libnpmpublish writes it. Both fixtures are real:
// testdata/sigstore-5.0.0.tgz is the npm tarball for "sigstore@5.0.0" and
// testdata/sigstore-5.0.0-slsa-bundle.json its SLSA provenance
// attestation, whose subject digest matches the tarball's sha512.
func publishBodyWithBundle(t *testing.T) []byte {
	t.Helper()
	tarball, err := os.ReadFile("testdata/sigstore-5.0.0.tgz")
	if err != nil {
		t.Fatalf("read tarball fixture: %v", err)
	}
	bundle, err := os.ReadFile("testdata/sigstore-5.0.0-slsa-bundle.json")
	if err != nil {
		t.Fatalf("read bundle fixture: %v", err)
	}
	body, err := json.Marshal(map[string]any{
		"name":      "sigstore",
		"dist-tags": map[string]string{"latest": "5.0.0"},
		"versions": map[string]any{
			"5.0.0": map[string]any{"name": "sigstore", "version": "5.0.0"},
		},
		"_attachments": map[string]any{
			"sigstore-5.0.0.tgz": map[string]any{
				"content_type": "application/octet-stream",
				"data":         base64.StdEncoding.EncodeToString(tarball),
			},
			"sigstore-5.0.0.sigstore": map[string]any{
				"content_type": "application/vnd.dev.sigstore.bundle.v0.3+json",
				"data":         string(bundle),
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal publish body: %v", err)
	}
	return body
}

const sigstoreTarballSHA512 = "sha512:849a897e81bf7b8a8541a6ae40bd3473a27a16b1cb0462ad905bd6dc96d34881053a12eb4a375233f81677fc9439f628fe0b0445e8535c60b5559597fbd5f80e"

// TestNpmPublish_ProvenanceBundle_HandedToIngester checks that a bundle
// attachment is passed to the ingester unmodified, keyed by the stored
// tarball's sha512, and that the publish still succeeds.
func TestNpmPublish_ProvenanceBundle_HandedToIngester(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	ing := &fakeProvenanceIngester{}
	deps.NpmHosted.(*npmhosted.Handler).Provenance = ing
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/sigstore", "kurra_test", publishBodyWithBundle(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if len(ing.calls) != 1 {
		t.Fatalf("ingester calls = %d, want 1", len(ing.calls))
	}
	call := ing.calls[0]
	if call.tenantID != "t1" || call.ecosystem != "npm-published" || call.name != "sigstore" || call.digest != sigstoreTarballSHA512 {
		t.Fatalf("unexpected ingest call: %+v", call)
	}
	bundle, _ := os.ReadFile("testdata/sigstore-5.0.0-slsa-bundle.json")
	if string(call.evidence) != string(bundle) {
		t.Fatal("the bundle was altered before reaching the ingester")
	}
}

// A failing ingester (for example a malformed bundle) never fails an
// otherwise valid publish.
func TestNpmPublish_ProvenanceIngestFailure_DoesNotFailPublish(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	deps.NpmHosted.(*npmhosted.Handler).Provenance = &fakeProvenanceIngester{err: errors.New("malformed evidence")}
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/sigstore", "kurra_test", publishBodyWithBundle(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// With no ingester wired a bundle attachment is skipped and the publish
// still succeeds.
func TestNpmPublish_ProvenanceBundle_NoIngesterStillPublishes(t *testing.T) {
	deps, packages := newNpmPublishTestDeps(t)
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/sigstore", "kurra_test", publishBodyWithBundle(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if _, err := packages.GetVersion(t.Context(), "t1", hostedID, "sigstore", "5.0.0"); err != nil {
		t.Fatalf("version was not stored: %v", err)
	}
}

// A tarball-only publish still works with an ingester wired, and never
// calls it.
func TestNpmPublish_TarballOnly_StillWorks_WithProvenanceWired(t *testing.T) {
	deps, _ := newNpmPublishTestDeps(t)
	ing := &fakeProvenanceIngester{}
	deps.NpmHosted.(*npmhosted.Handler).Provenance = ing
	router := api.NewRouter(deps)

	rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", "1.0.0", "tarball-bytes"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(ing.calls) != 0 {
		t.Fatalf("ingester called %d times for a tarball-only publish", len(ing.calls))
	}
}
