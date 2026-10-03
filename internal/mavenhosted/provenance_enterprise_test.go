//go:build enterprise

package mavenhosted_test

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/enterprise/provenance"
	"github.com/kurra-dev/kurra/internal/api"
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

// realIngester adapts the Sigstore ingester to mavenhosted.ProvenanceIngester
// the way cmd/kurra's enterprise build does.
type realIngester struct{ ing *provenance.Ingester }

func (r realIngester) IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest string, evidence []byte) error {
	_, err := r.ing.Ingest(ctx, tenantID, provenance.Subject{Ecosystem: ecosystem, Name: name, Digest: digest}, evidence)
	return err
}

func newRealIngester() (realIngester, *memProvenanceStore) {
	store := &memProvenanceStore{}
	return realIngester{ing: &provenance.Ingester{
		Store:    store,
		Verifier: provenance.SigstoreVerifier{},
		Settings: emptySettings{},
	}}, store
}

// realJarSHA256 is the fixture jar's own sha256, matching the digest
// algorithm the real .sigstore.json's messageDigest carries (SHA2_256), the
// subject-digest convention of Maven Central bundles.
const realJarSHA256 = "7f5eab041817d603f368e15267d9a1eab3e4a353f8bc18c78494bf0a31f64028"

func requireVerifiedSigstoreStatement(t *testing.T, store *memProvenanceStore) {
	t.Helper()
	stmt, found, err := store.Get(context.Background(), "t1", provenance.Subject{
		Ecosystem: "maven-published",
		Name:      sigstoreJarName,
		Digest:    "sha256:" + realJarSHA256,
	})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !found {
		t.Fatal("expected a provenance statement to have been recorded during deploy")
	}
	if stmt.Status != provenance.StatusVerified {
		t.Fatalf("Status = %q, want verified (error: %s)", stmt.Status, stmt.Error)
	}
	if stmt.Builder.SourceRepository != "https://github.com/sigstore/sigstore-java" {
		t.Errorf("Builder.SourceRepository = %q, want the sigstore-java repo", stmt.Builder.SourceRepository)
	}
}

// Both fixtures are real artifacts Maven Central serves for
// dev.sigstore:sigstore-maven-plugin:2.3.0: the jar's sha256 matches the
// bundle's messageDigest. The bundle is already a canonical Sigstore Bundle
// (a messageSignature/hashedrekord one), so the generic verifier accepts it
// with the builder identity taken from the Fulcio certificate.
func TestMavenDeploy_RealSigstoreSibling_ContentFirst_VerifiedEndToEnd(t *testing.T) {
	jar, bundle, _ := readSigstoreFixtures(t)
	deps, _ := newMavenHostedTestDeps(t, true)
	ing, store := newRealIngester()
	setMavenProvenance(t, deps, ing)
	router := api.NewRouter(deps)

	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath, "cg_test", jar); rec.Code != http.StatusCreated {
		t.Fatalf("deploy jar: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath+".sigstore.json", "cg_test", bundle); rec.Code != http.StatusCreated {
		t.Fatalf("deploy sibling: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	requireVerifiedSigstoreStatement(t, store)
}

// The same pair in the opposite order: the sibling is held until its jar
// arrives.
func TestMavenDeploy_RealSigstoreSibling_SiblingFirst_VerifiedEndToEnd(t *testing.T) {
	jar, bundle, _ := readSigstoreFixtures(t)
	deps, _ := newMavenHostedTestDeps(t, true)
	ing, store := newRealIngester()
	setMavenProvenance(t, deps, ing)
	router := api.NewRouter(deps)

	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath+".sigstore.json", "cg_test", bundle); rec.Code != http.StatusCreated {
		t.Fatalf("deploy sibling (pending): status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if _, found, _ := store.Get(context.Background(), "t1", provenance.Subject{
		Ecosystem: "maven-published", Name: sigstoreJarName, Digest: "sha256:" + realJarSHA256,
	}); found {
		t.Fatal("expected no statement yet: the sibling arrived before its content")
	}
	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath, "cg_test", jar); rec.Code != http.StatusCreated {
		t.Fatalf("deploy jar: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	requireVerifiedSigstoreStatement(t, store)
}
