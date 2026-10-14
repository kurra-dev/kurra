//go:build enterprise

package pypihosted_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/enterprise/provenancetest"
)

// The real Sigstore verifier accepts the re-shaped bundle of a genuine
// PEP 740 attestation for pip 25.2 uploaded to hosted PyPI.
func TestPyPIUpload_RealPEP740Attestation_VerifiedEndToEnd(t *testing.T) {
	e := newEnv(t)
	store := &provenancetest.Store{}
	e.handler.Provenance = provenancetest.NewPyPIIngester(store)
	router := e.router()

	if rec := uploadPip25(t, router); rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}

	stmt, found, err := store.Get(context.Background(), "t1", provenancetest.Subject{
		Ecosystem: "pypi-published",
		Name:      "pip",
		Digest:    "sha256:6d67a2b4e7f14d8b31b8b52648866fa717f45a1eb70e83002f4331d07e953717",
	})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !found {
		t.Fatal("expected a provenance Statement to have been recorded during upload")
	}
	if stmt.Status != provenancetest.StatusVerified {
		t.Fatalf("Status = %q, want verified (error: %s)", stmt.Status, stmt.Error)
	}
	if stmt.Builder.ID != "https://token.actions.githubusercontent.com" {
		t.Errorf("Builder.ID = %q, want the GitHub Actions OIDC issuer", stmt.Builder.ID)
	}
	if stmt.Builder.SourceRepository != "https://github.com/pypa/pip" {
		t.Errorf("Builder.SourceRepository = %q, want the real pip repo", stmt.Builder.SourceRepository)
	}
}

// With the real Sigstore verifier a require-valid registry accepts the genuine
// attestation for the file it was made for, serves it back, and refuses the
// same attestation on a different file: the bundle verifies only against its
// own subject digest. The policy shows the bundle verifies, not who published.
func TestPyPIUpload_RequireValid_RealVerifier(t *testing.T) {
	e := newEnv(t)
	setAttestationPolicy(e, "require-valid")
	e.handler.Provenance = provenancetest.NewPyPIIngester(&provenancetest.Store{})
	router := e.router()
	wheel, field := pip25Fixtures(t)

	if rec := uploadPip25With(t, router, field); rec.Code != http.StatusOK {
		t.Fatalf("genuine attestation: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := get(router, pip25Path, "kurra_test"); rec.Code != http.StatusOK {
		t.Fatalf("provenance: status = %d", rec.Code)
	}

	// The same wheel with a trailing byte is another file: a registry of its
	// own so the filename is free.
	other := newEnv(t)
	setAttestationPolicy(other, "require-valid")
	other.handler.Provenance = e.handler.Provenance
	rec := upload(t, other.router(), uploadSpec{
		name: "pip", version: "25.2", filetype: "bdist_wheel", content: append(append([]byte(nil), wheel...), 0),
		extra: map[string][]string{"attestations": {field}},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "did not verify") {
		t.Fatalf("an attestation for another file: status = %d, body = %s, want 400 did not verify", rec.Code, rec.Body.String())
	}
	if rec := get(other.router(), "/pypi/main/simple/pip/", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("the refused file was published: status = %d", rec.Code)
	}
}
