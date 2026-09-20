package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeProvenanceReader is a minimal ProvenanceReader for tests — keyed by
// ecosystem+name+digest, same shape convention as this package's other
// fake*Reader test doubles.
type fakeProvenanceReader struct {
	byKey map[string]ProvenanceStatement
}

func (f *fakeProvenanceReader) GetStatement(ctx context.Context, tenantID, ecosystem, name, digest string) (ProvenanceStatement, bool, error) {
	stmt, ok := f.byKey[ecosystem+"|"+name+"|"+digest]
	return stmt, ok, nil
}

func TestLookupArtifactHandler_SLSAProvenance(t *testing.T) {
	rec := catalog.Record{
		Ecosystem: "npm-published", Name: "@acme/widget", Version: "1.0.0", Path: "widget-1.0.0.tgz",
		SizeBytes: 2048, SHA256: "digest123",
	}

	newRequest := func(deps Deps, query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/lookup?"+query, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})
		lookupArtifactHandler(deps)(c)
		return w
	}

	t.Run("reports a verified SLSA statement when Provenance has one for this digest", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{
			"npm-published/@acme/widget/1.0.0/widget-1.0.0.tgz": rec,
		}}
		verifiedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		prov := &fakeProvenanceReader{byKey: map[string]ProvenanceStatement{
			"npm-published|@acme/widget|digest123": {
				Status:           "verified",
				PredicateType:    "https://slsa.dev/provenance/v1",
				BuilderID:        "https://token.actions.githubusercontent.com",
				SourceRepository: "https://github.com/acme/widget",
				SourceRef:        "refs/heads/main",
				WorkflowRef:      "https://github.com/acme/widget/.github/workflows/release.yml@refs/heads/main",
				TrustRoot:        "sigstore_public_good",
				VerifiedAt:       verifiedAt,
			},
		}}
		w := newRequest(Deps{Catalog: reader, Provenance: prov}, "ecosystem=npm-published&name=@acme/widget&version=1.0.0&path=widget-1.0.0.tgz")

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Attestations.Kind != attestationKindSLSAProvenance {
			t.Fatalf("Kind = %q, want %q", body.Attestations.Kind, attestationKindSLSAProvenance)
		}
		if body.Attestations.Status != "verified" {
			t.Fatalf("Status = %q, want verified", body.Attestations.Status)
		}
		if body.Attestations.SLSA == nil {
			t.Fatal("SLSA detail is nil, want populated")
		}
		if body.Attestations.SLSA.SourceRepository != "https://github.com/acme/widget" {
			t.Errorf("SourceRepository = %q, want the fake repo", body.Attestations.SLSA.SourceRepository)
		}
		if body.Attestations.VerifiedAt == nil || !body.Attestations.VerifiedAt.Equal(verifiedAt) {
			t.Errorf("VerifiedAt = %v, want %v", body.Attestations.VerifiedAt, verifiedAt)
		}
		if body.Attestations.SigningKey != nil {
			t.Error("SigningKey should be nil for an slsa_provenance result")
		}
	})

	t.Run("falls through to not_available when Provenance has nothing for this digest", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{
			"npm-published/@acme/widget/1.0.0/widget-1.0.0.tgz": rec,
		}}
		prov := &fakeProvenanceReader{byKey: map[string]ProvenanceStatement{}}
		w := newRequest(Deps{Catalog: reader, Provenance: prov}, "ecosystem=npm-published&name=@acme/widget&version=1.0.0&path=widget-1.0.0.tgz")

		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Attestations.Kind != attestationKindNotAvailable || body.Attestations.Status != "not_available" {
			t.Fatalf("Attestations = %+v, want not_available", body.Attestations)
		}
	})

	t.Run("nil Provenance (OSS build) stays not_available, same as before this feature existed", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{
			"npm-published/@acme/widget/1.0.0/widget-1.0.0.tgz": rec,
		}}
		w := newRequest(Deps{Catalog: reader}, "ecosystem=npm-published&name=@acme/widget&version=1.0.0&path=widget-1.0.0.tgz")

		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Attestations.Status != "not_available" {
			t.Fatalf("Status = %q, want not_available", body.Attestations.Status)
		}
	})
}
