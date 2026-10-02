//go:build enterprise

package pypihosted_test

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/enterprise/provenance"
	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/pypihosted"
)

// memProvenanceStore is a minimal in-memory provenance.Store; the
// Postgres-backed one has its own suite.
type memProvenanceStore struct {
	mu    sync.Mutex
	byKey map[string]provenance.Statement
}

func (s *memProvenanceStore) Record(ctx context.Context, tenantID string, stmt provenance.Statement, rawEvidence []byte) (provenance.Statement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byKey == nil {
		s.byKey = map[string]provenance.Statement{}
	}
	stmt.TenantID = tenantID
	s.byKey[tenantID+"|"+stmt.Subject.Ecosystem+"|"+stmt.Subject.Name+"|"+stmt.Subject.Digest] = stmt
	return stmt, nil
}

func (s *memProvenanceStore) Get(ctx context.Context, tenantID string, subj provenance.Subject) (provenance.Statement, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stmt, ok := s.byKey[tenantID+"|"+subj.Ecosystem+"|"+subj.Name+"|"+subj.Digest]
	return stmt, ok, nil
}

func (s *memProvenanceStore) List(ctx context.Context, tenantID string, filter provenance.ListFilter) (provenance.ListPage, error) {
	return provenance.ListPage{}, nil
}

func (s *memProvenanceStore) GetEvidence(ctx context.Context, tenantID, statementID string) ([]byte, error) {
	return nil, provenance.ErrNotFound
}

type emptySettings struct{}

func (emptySettings) EffectiveSettings(ctx context.Context, tenantID string) (map[string]any, error) {
	return map[string]any{}, nil
}

// realIngester adapts the Sigstore ingester to pypihosted.ProvenanceIngester
// the way cmd/kurra's enterprise build does.
type realIngester struct{ ing *provenance.Ingester }

func (r realIngester) IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest string, evidence []byte) error {
	_, err := r.ing.Ingest(ctx, tenantID, provenance.Subject{Ecosystem: ecosystem, Name: name, Digest: digest}, evidence)
	return err
}

// The real Sigstore verifier accepts the re-shaped bundle of a genuine
// PEP 740 attestation for pip 25.2 uploaded to hosted PyPI.
func TestPyPIUpload_RealPEP740Attestation_VerifiedEndToEnd(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	store := &memProvenanceStore{}
	deps.PyPIHosted.(*pypihosted.Handler).Provenance = realIngester{ing: &provenance.Ingester{
		Store:    store,
		Verifier: provenance.SigstoreVerifier{},
		Settings: emptySettings{},
	}}
	router := api.NewRouter(deps)

	if rec := uploadPip25(t, router); rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}

	stmt, found, err := store.Get(context.Background(), "t1", provenance.Subject{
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
	if stmt.Status != provenance.StatusVerified {
		t.Fatalf("Status = %q, want verified (error: %s)", stmt.Status, stmt.Error)
	}
	if stmt.Builder.ID != "https://token.actions.githubusercontent.com" {
		t.Errorf("Builder.ID = %q, want the GitHub Actions OIDC issuer", stmt.Builder.ID)
	}
	if stmt.Builder.SourceRepository != "https://github.com/pypa/pip" {
		t.Errorf("Builder.SourceRepository = %q, want the real pip repo", stmt.Builder.SourceRepository)
	}
}
