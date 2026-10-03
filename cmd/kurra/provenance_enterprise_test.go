//go:build enterprise

package main

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/enterprise/provenance"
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

// The adapter the hosted npm handler publishes through verifies a real
// `npm publish --provenance` bundle: the fixtures are the actual npm
// tarball for sigstore@5.0.0 and its registry-served SLSA attestation,
// whose subject digest is the tarball's sha512.
func TestNpmProvenanceIngester_RealBundleVerified(t *testing.T) {
	bundle, err := os.ReadFile("../../internal/npmhosted/testdata/sigstore-5.0.0-slsa-bundle.json")
	if err != nil {
		t.Fatalf("read bundle fixture: %v", err)
	}
	store := &memProvenanceStore{}
	ing := npmProvenanceIngester(&provenance.Ingester{
		Store:    store,
		Verifier: provenance.SigstoreVerifier{},
		Settings: emptySettings{},
	})
	if ing == nil {
		t.Fatal("npmProvenanceIngester returned nil for a real ingester")
	}

	const digest = "sha512:849a897e81bf7b8a8541a6ae40bd3473a27a16b1cb0462ad905bd6dc96d34881053a12eb4a375233f81677fc9439f628fe0b0445e8535c60b5559597fbd5f80e"
	if err := ing.IngestProvenance(context.Background(), "t1", "npm-published", "sigstore", digest, bundle); err != nil {
		t.Fatalf("IngestProvenance: %v", err)
	}

	stmt, found, err := store.Get(context.Background(), "t1", provenance.Subject{Ecosystem: "npm-published", Name: "sigstore", Digest: digest})
	if err != nil || !found {
		t.Fatalf("expected a recorded Statement (found=%v, err=%v)", found, err)
	}
	if stmt.Status != provenance.StatusVerified {
		t.Fatalf("Status = %q, want verified (error: %s)", stmt.Status, stmt.Error)
	}
	if stmt.Builder.SourceRepository != "https://github.com/sigstore/sigstore-js" {
		t.Errorf("Builder.SourceRepository = %q, want the real sigstore-js repo", stmt.Builder.SourceRepository)
	}
}

// Anything that is not a real ingester yields no ingester, so hosted npm
// skips provenance recognition instead of failing.
func TestNpmProvenanceIngester_NilWhenNotWired(t *testing.T) {
	if npmProvenanceIngester(nil) != nil {
		t.Fatal("want nil for a nil ingester")
	}
	var typedNil *provenance.Ingester
	if npmProvenanceIngester(typedNil) != nil {
		t.Fatal("want nil for a typed-nil ingester")
	}
}

// The same holds for hosted Maven, and a real ingester is adapted.
func TestMavenProvenanceIngester(t *testing.T) {
	if mavenProvenanceIngester(nil) != nil {
		t.Fatal("want nil for a nil ingester")
	}
	var typedNil *provenance.Ingester
	if mavenProvenanceIngester(typedNil) != nil {
		t.Fatal("want nil for a typed-nil ingester")
	}
	if mavenProvenanceIngester(&provenance.Ingester{}) == nil {
		t.Fatal("want an adapter for a real ingester")
	}
}

// The same holds for hosted PyPI, and a real ingester is adapted.
func TestPyPIProvenanceIngester(t *testing.T) {
	if pypiProvenanceIngester(nil) != nil {
		t.Fatal("want nil for a nil ingester")
	}
	var typedNil *provenance.Ingester
	if pypiProvenanceIngester(typedNil) != nil {
		t.Fatal("want nil for a typed-nil ingester")
	}
	if pypiProvenanceIngester(&provenance.Ingester{}) == nil {
		t.Fatal("want an adapter for a real ingester")
	}
}

// The PyPI adapter reports the verification outcome: a failed verification is
// a successful call that says not verified, malformed evidence is not
// verified rather than an error, and a genuine bundle is verified.
func TestPyPIProvenanceIngester_ReportsOutcome(t *testing.T) {
	bundle, err := os.ReadFile("../../internal/npmhosted/testdata/sigstore-5.0.0-slsa-bundle.json")
	if err != nil {
		t.Fatalf("read bundle fixture: %v", err)
	}
	ing := pypiProvenanceIngester(&provenance.Ingester{
		Store:    &memProvenanceStore{},
		Verifier: provenance.SigstoreVerifier{},
		Settings: emptySettings{},
	})
	const digest = "sha512:849a897e81bf7b8a8541a6ae40bd3473a27a16b1cb0462ad905bd6dc96d34881053a12eb4a375233f81677fc9439f628fe0b0445e8535c60b5559597fbd5f80e"
	ctx := context.Background()

	if ok, err := ing.IngestProvenance(ctx, "t1", "pypi-published", "sigstore", digest, bundle); err != nil || !ok {
		t.Fatalf("genuine bundle: verified = %v, err = %v", ok, err)
	}
	wrong := "sha512:" + digest[len("sha512:"):len(digest)-1] + "0"
	if ok, err := ing.IngestProvenance(ctx, "t1", "pypi-published", "sigstore", wrong, bundle); err != nil || ok {
		t.Fatalf("bundle for another digest: verified = %v, err = %v, want not verified and no error", ok, err)
	}
	if ok, err := ing.IngestProvenance(ctx, "t1", "pypi-published", "sigstore", digest, []byte("not a bundle")); err != nil || ok {
		t.Fatalf("malformed evidence: verified = %v, err = %v, want not verified and no error", ok, err)
	}
}
