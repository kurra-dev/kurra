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

// sriDigest/hexDigest are the same underlying sha512 sum (of the literal
// bytes "digest123"), just in the two encodings sriToSHA512Digest bridges
// — SRI (what a catalog.Record's own SRI field always carries) and the
// "sha512:<hex>" form enterprise/npmpublish's real provenance ingestion
// keys Subject.Digest by. Computed once via `openssl dgst -sha512`, not
// hand-typed, so a fixture bug here can't silently mask a real
// conversion bug in sriToSHA512Digest.
const (
	sriDigest = "sha512-lLi2ncX4PQRYn6i+Tjk6Ss8m8GOHfLHE8vg8MFkvVZzc2H6D0uoGu5S/Zx1c1StM3MaLuLMi4SNA25bMgEdAag=="
	hexDigest = "sha512:94b8b69dc5f83d04589fa8be4e393a4acf26f063877cb1c4f2f83c30592f559cdcd87e83d2ea06bb94bf671d5cd52b4cdcc68bb8b322e12340db96cc8047406a"
)

func TestLookupArtifactHandler_SLSAProvenance(t *testing.T) {
	rec := catalog.Record{
		Ecosystem: "npm-published", Name: "@acme/widget", Version: "1.0.0", Path: "widget-1.0.0.tgz",
		SizeBytes: 2048, SHA256: "6d67a2b4e7f14d8b31b8b52648866fa717f45a1eb70e83002f4331d07e953717", SRI: sriDigest,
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
			"npm-published|@acme/widget|" + hexDigest: {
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

	// PyPI/Maven's real evidence carries a sha256 subject digest, not
	// sha512 like npm — confirmed against a real PyPI attestation and a
	// real Maven .sigstore.json (see the SLSA attestation design).
	// This exercises candidateDigests' sha256-direct match, the first
	// candidate tried, rather than npm's sha512-from-sri fallback above.
	t.Run("reports a verified SLSA statement keyed by the record's own sha256 (PyPI/Maven-shaped)", func(t *testing.T) {
		pypiRec := catalog.Record{
			Ecosystem: "pypi-published", Name: "acme-widget", Version: "1.0.0", Path: "acme_widget-1.0.0-py3-none-any.whl",
			SizeBytes: 4096, SHA256: "6d67a2b4e7f14d8b31b8b52648866fa717f45a1eb70e83002f4331d07e953717",
		}
		reader := &fakeCatalogReader{records: map[string]catalog.Record{
			"pypi-published/acme-widget/1.0.0/acme_widget-1.0.0-py3-none-any.whl": pypiRec,
		}}
		prov := &fakeProvenanceReader{byKey: map[string]ProvenanceStatement{
			"pypi-published|acme-widget|sha256:6d67a2b4e7f14d8b31b8b52648866fa717f45a1eb70e83002f4331d07e953717": {
				Status:           "verified",
				PredicateType:    "https://docs.pypi.org/attestations/publish/v1",
				BuilderID:        "https://token.actions.githubusercontent.com",
				SourceRepository: "https://github.com/acme/widget",
				TrustRoot:        "sigstore_public_good",
			},
		}}
		w := newRequest(Deps{Catalog: reader, Provenance: prov}, "ecosystem=pypi-published&name=acme-widget&version=1.0.0&path=acme_widget-1.0.0-py3-none-any.whl")

		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Attestations.Kind != attestationKindSLSAProvenance || body.Attestations.Status != "verified" {
			t.Fatalf("Attestations = %+v, want a verified slsa_provenance result", body.Attestations)
		}
	})
}

func TestCandidateDigests(t *testing.T) {
	t.Run("sha256 first, then sha512-from-sri, in that order", func(t *testing.T) {
		got := candidateDigests("deadbeef", sriDigest)
		want := []string{"sha256:deadbeef", hexDigest}
		if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
			t.Fatalf("candidateDigests = %v, want %v", got, want)
		}
	})

	t.Run("sha256 only when sri is absent (PyPI/Maven have no sri today)", func(t *testing.T) {
		got := candidateDigests("deadbeef", "")
		if len(got) != 1 || got[0] != "sha256:deadbeef" {
			t.Fatalf("candidateDigests = %v, want [sha256:deadbeef]", got)
		}
	})

	t.Run("empty when neither checksum is available", func(t *testing.T) {
		got := candidateDigests("", "")
		if len(got) != 0 {
			t.Fatalf("candidateDigests = %v, want empty", got)
		}
	})
}

func TestSriToSHA512Digest(t *testing.T) {
	t.Run("converts a real sri value to the sha512:<hex> form Subject.Digest uses", func(t *testing.T) {
		digest, ok := sriToSHA512Digest(sriDigest)
		if !ok {
			t.Fatal("ok = false, want true")
		}
		if digest != hexDigest {
			t.Errorf("digest = %q, want %q", digest, hexDigest)
		}
	})

	t.Run("rejects a sha256-flavored sri — sri is always sha512-encoded regardless of ecosystem", func(t *testing.T) {
		_, ok := sriToSHA512Digest("sha256-deadbeef")
		if ok {
			t.Error("ok = true, want false for a non-sha512 sri")
		}
	})

	t.Run("rejects malformed base64 rather than panicking", func(t *testing.T) {
		_, ok := sriToSHA512Digest("sha512-not valid base64!!")
		if ok {
			t.Error("ok = true, want false for unparseable base64")
		}
	})

	t.Run("rejects an empty sri (no checksum computed for this record yet)", func(t *testing.T) {
		_, ok := sriToSHA512Digest("")
		if ok {
			t.Error("ok = true, want false for an empty sri")
		}
	})
}
