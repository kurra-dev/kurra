package pypihosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/pypihosted"
)

// ingestCall is one IngestProvenance invocation.
type ingestCall struct {
	tenantID, ecosystem, name, digest string
	evidence                          []byte
}

// fakeProvenanceIngester records what an upload hands to the provenance
// ingester; the real Sigstore verifier is exercised in
// provenance_enterprise_test.go.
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

// buildUploadBodyWithAttestations is buildUploadBody plus a real PEP 740
// "attestations" form field — the shape a real `twine upload` under
// GitHub trusted publishing actually sends (a JSON array of Attestation
// objects, not the "attestation_bundles"/"publisher" envelope PyPI's own
// read-side integrity API uses).
func buildUploadBodyWithAttestations(t *testing.T, name, version string, content, attestationsField []byte) (body *bytes.Buffer, contentType string) {
	t.Helper()
	body = &bytes.Buffer{}
	mw := multipart.NewWriter(body)

	fields := map[string]string{
		":action":          "file_upload",
		"protocol_version": "1",
		"name":             name,
		"version":          version,
		"filetype":         "bdist_wheel",
		"pyversion":        "py3",
		"attestations":     string(attestationsField),
	}
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("write field %s: %v", k, err)
		}
	}

	part, err := mw.CreateFormFile("content", name+"-"+version+"-py3-none-any.whl")
	if err != nil {
		t.Fatalf("create content field: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write content: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return body, mw.FormDataContentType()
}

// uploadPip25 uploads the real pip 25.2 wheel with its real PEP 740
// attestations field. Both fixtures are live-fetched artifacts, not
// fabricated: the wheel is what PyPI serves for pip 25.2 and the field is
// the array its integrity API returned for it; the wheel's sha256 matches
// the attestation's in-toto subject digest.
func uploadPip25(t *testing.T, router http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	wheel, err := os.ReadFile("testdata/pip-25.2-py3-none-any.whl")
	if err != nil {
		t.Fatalf("read wheel fixture: %v", err)
	}
	attestationsField, err := os.ReadFile("testdata/pip-25.2-attestations-field.json")
	if err != nil {
		t.Fatalf("read attestations fixture: %v", err)
	}
	body, contentType := buildUploadBodyWithAttestations(t, "pip", "25.2", wheel, attestationsField)
	req := httptest.NewRequest(http.MethodPost, "/pypi/legacy/", body)
	req.Header.Set("Content-Type", contentType)
	req.SetBasicAuth("__token__", "cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// A PEP 740 attestations field is re-shaped into a Sigstore bundle and
// handed to the ingester with the stored file's sha256 as the subject.
func TestPyPIUpload_PEP740Attestation_HandedToIngester(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	ing := &fakeProvenanceIngester{}
	deps.PyPIHosted.(*pypihosted.Handler).Provenance = ing
	router := api.NewRouter(deps)

	if rec := uploadPip25(t, router); rec.Code != http.StatusOK {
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
func TestPyPIUpload_IngesterError_DoesNotFailUpload(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	deps.PyPIHosted.(*pypihosted.Handler).Provenance = &fakeProvenanceIngester{err: errors.New("verifier down")}
	router := api.NewRouter(deps)

	if rec := uploadPip25(t, router); rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doPyPIRequest(router, http.MethodGet, "/pypi/files/pip/pip-25.2-py3-none-any.whl", "cg_test"); rec.Code != http.StatusOK {
		t.Fatalf("file GET status = %d, want 200", rec.Code)
	}
}

// Most uploads carry no attestations field; the ingester is not called.
func TestPyPIUpload_NoAttestations_StillWorks_WithProvenanceWired(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	ing := &fakeProvenanceIngester{}
	deps.PyPIHosted.(*pypihosted.Handler).Provenance = ing
	router := api.NewRouter(deps)

	rec := doUploadRequest(t, router, "cg_test", "my-package", "1.0.0", "file-bytes")
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(ing.calls) != 0 {
		t.Fatalf("ingest calls = %d, want 0", len(ing.calls))
	}
}
