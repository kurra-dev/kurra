package pypihosted_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// ingestCall is one IngestProvenance invocation.
type ingestCall struct {
	tenantID, ecosystem, name, digest string
	evidence                          []byte
	publishers                        []string
	subjectName                       string
}

// fakeProvenanceIngester records what an upload hands to the provenance
// ingester; the real Sigstore verifier is exercised in
// provenance_enterprise_test.go.
type fakeProvenanceIngester struct {
	mu    sync.Mutex
	calls []ingestCall
	err   error
	// unverified makes every bundle fail verification.
	unverified bool
}

func (f *fakeProvenanceIngester) IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest, subjectName string, evidence []byte, publishers []string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, ingestCall{tenantID, ecosystem, name, digest, evidence, publishers, subjectName})
	return f.err == nil && !f.unverified, f.err
}

// uploadPip25 uploads the real pip 25.2 wheel with its real PEP 740
// attestations field — the shape a real `twine upload` under GitHub trusted
// publishing sends (a JSON array of Attestation objects, not the
// "attestation_bundles"/"publisher" envelope PyPI's own read-side integrity
// API uses). Both fixtures are live-fetched artifacts, not fabricated: the
// wheel is what PyPI serves for pip 25.2 and the field is the array its
// integrity API returned for it; the wheel's sha256 matches the
// attestation's in-toto subject digest.
func uploadPip25(t *testing.T, router http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	wheel, err := os.ReadFile(filepath.Join("testdata", "pip-25.2-py3-none-any.whl"))
	if err != nil {
		t.Fatalf("read wheel fixture: %v", err)
	}
	attestations, err := os.ReadFile(filepath.Join("testdata", "pip-25.2-attestations-field.json"))
	if err != nil {
		t.Fatalf("read attestations fixture: %v", err)
	}
	return upload(t, router, uploadSpec{
		name: "pip", version: "25.2", filetype: "bdist_wheel", content: wheel,
		extra: map[string][]string{"attestations": {string(attestations)}},
	})
}

// A PEP 740 attestations field is re-shaped into a Sigstore bundle and
// handed to the ingester with the stored file's sha256 as the subject.
func TestUpload_PEP740Attestation_HandedToIngester(t *testing.T) {
	e := newEnv(t)
	ing := &fakeProvenanceIngester{}
	e.handler.Provenance = ing

	if rec := uploadPip25(t, e.router()); rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if len(ing.calls) != 1 {
		t.Fatalf("ingest calls = %d, want 1", len(ing.calls))
	}
	call := ing.calls[0]
	if call.tenantID != "t1" || call.ecosystem != "pypi-published" || call.name != "pip" {
		t.Errorf("call = tenant %q ecosystem %q name %q, want t1 pypi-published pip", call.tenantID, call.ecosystem, call.name)
	}
	if want := "sha256:6d67a2b4e7f14d8b31b8b52648866fa717f45a1eb70e83002f4331d07e953717"; call.digest != want {
		t.Errorf("digest = %q, want %q", call.digest, want)
	}
	if want := "pip-25.2-py3-none-any.whl"; call.subjectName != want {
		t.Errorf("subject name = %q, want the distribution filename %q", call.subjectName, want)
	}
	var bundle struct {
		MediaType string `json:"mediaType"`
	}
	if err := json.Unmarshal(call.evidence, &bundle); err != nil {
		t.Fatalf("evidence is not JSON: %v", err)
	}
	if bundle.MediaType != "application/vnd.dev.sigstore.bundle.v0.3+json" {
		t.Errorf("evidence mediaType = %q, want a Sigstore bundle", bundle.MediaType)
	}
}

// An ingester failure is logged, never surfaced: the upload stays durable.
func TestUpload_IngesterError_DoesNotFailUpload(t *testing.T) {
	e := newEnv(t)
	e.handler.Provenance = &fakeProvenanceIngester{err: errors.New("verifier down")}
	router := e.router()

	if rec := uploadPip25(t, router); rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := get(router, "/pypi/main/files/pip/pip-25.2-py3-none-any.whl", "kurra_test"); rec.Code != http.StatusOK {
		t.Fatalf("file GET status = %d, want 200", rec.Code)
	}
}

// Most uploads carry no attestations field; the ingester is not called.
func TestUpload_NoAttestations_StillWorks_WithProvenanceWired(t *testing.T) {
	e := newEnv(t)
	ing := &fakeProvenanceIngester{}
	e.handler.Provenance = ing

	mustUpload(t, e.router(), uploadSpec{content: []byte("file-bytes")})
	if len(ing.calls) != 0 {
		t.Fatalf("ingest calls = %d, want 0", len(ing.calls))
	}
}

// An identical re-upload is a successful no-op and does not ingest again.
func TestUpload_IdenticalReupload_DoesNotIngestAgain(t *testing.T) {
	e := newEnv(t)
	ing := &fakeProvenanceIngester{}
	e.handler.Provenance = ing
	router := e.router()

	uploadPip25(t, router)
	if rec := uploadPip25(t, router); rec.Code != http.StatusOK {
		t.Fatalf("second upload status = %d", rec.Code)
	}
	if len(ing.calls) != 1 {
		t.Fatalf("ingest calls = %d, want 1", len(ing.calls))
	}
}
