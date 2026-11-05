package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})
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
		w := newRequest(Deps{Catalog: reader, Provenance: prov}, "ecosystem=npm&hosted=true&name=@acme/widget&version=1.0.0&path=widget-1.0.0.tgz")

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
		w := newRequest(Deps{Catalog: reader, Provenance: prov}, "ecosystem=npm&hosted=true&name=@acme/widget&version=1.0.0&path=widget-1.0.0.tgz")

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
		w := newRequest(Deps{Catalog: reader}, "ecosystem=npm&hosted=true&name=@acme/widget&version=1.0.0&path=widget-1.0.0.tgz")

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
		w := newRequest(Deps{Catalog: reader, Provenance: prov}, "ecosystem=pypi&hosted=true&name=acme-widget&version=1.0.0&path=acme_widget-1.0.0-py3-none-any.whl")

		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Attestations.Kind != attestationKindSLSAProvenance || body.Attestations.Status != "verified" {
			t.Fatalf("Attestations = %+v, want a verified slsa_provenance result", body.Attestations)
		}
	})
}

// TestLookupArtifactHandler_HostedAttestations covers what detail returns for
// a hosted Maven or PyPI file whose bundle was recorded: the verified builder,
// and for a failed bundle the reason and what the bundle claimed, never in the
// verified slsa field.
func TestLookupArtifactHandler_HostedAttestations(t *testing.T) {
	const sum = "6d67a2b4e7f14d8b31b8b52648866fa717f45a1eb70e83002f4331d07e953717"
	mavenRec := catalog.Record{
		Ecosystem: "maven-published", Name: "com.acme:widget", Version: "1.0.0", Path: "com/acme/widget/1.0.0/widget-1.0.0.jar",
		SizeBytes: 4096, SHA256: sum,
	}
	pypiRec := catalog.Record{
		Ecosystem: "pypi-published", Name: "acme-widget", Version: "1.0.0", Path: "acme_widget-1.0.0-py3-none-any.whl",
		SizeBytes: 4096, SHA256: sum,
	}
	checkedAt := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

	lookup := func(t *testing.T, rec catalog.Record, stmt ProvenanceStatement) attestationStatus {
		t.Helper()
		reader := &fakeCatalogReader{records: map[string]catalog.Record{
			rec.Ecosystem + "/" + rec.Name + "/" + rec.Version + "/" + rec.Path: rec,
		}}
		prov := &fakeProvenanceReader{byKey: map[string]ProvenanceStatement{
			rec.Ecosystem + "|" + rec.Name + "|sha256:" + sum: stmt,
		}}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		eco, _ := catalog.SplitEcosystem(rec.Ecosystem)
		q := url.Values{"ecosystem": {eco}, "hosted": {"true"}, "name": {rec.Name}, "version": {rec.Version}, "path": {rec.Path}}
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/lookup?"+q.Encode(), nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})
		lookupArtifactHandler(Deps{Catalog: reader, Provenance: prov})(c)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		return body.Attestations
	}

	t.Run("a hosted Maven file reports its verified builder", func(t *testing.T) {
		got := lookup(t, mavenRec, ProvenanceStatement{
			Status: "verified", PredicateType: "https://slsa.dev/provenance/v1",
			BuilderID: "https://token.actions.githubusercontent.com", SourceRepository: "https://github.com/acme/widget",
			TrustRoot: "sigstore_public_good", VerifiedAt: checkedAt,
		})
		if got.Kind != attestationKindSLSAProvenance || got.Status != "verified" {
			t.Fatalf("Attestations = %+v, want a verified slsa_provenance result", got)
		}
		if got.SLSA == nil || got.SLSA.SourceRepository != "https://github.com/acme/widget" {
			t.Errorf("SLSA = %+v, want the builder's repository", got.SLSA)
		}
		if got.Claimed != nil {
			t.Errorf("Claimed = %+v, want none for a verified statement", got.Claimed)
		}
	})

	for _, rec := range []catalog.Record{mavenRec, pypiRec} {
		t.Run(rec.Ecosystem+": a failed bundle reports the reason and what it claimed", func(t *testing.T) {
			got := lookup(t, rec, ProvenanceStatement{
				Status: "failed", Reason: "certificate chain is not trusted",
				BuilderID: "https://token.actions.githubusercontent.com", SourceRepository: "https://github.com/acme/widget",
				WorkflowRef: "https://github.com/acme/widget/.github/workflows/release.yml@refs/tags/v1.0.0",
				VerifiedAt:  checkedAt,
			})
			if got.Kind != attestationKindSLSAProvenance || got.Status != "failed" {
				t.Fatalf("Attestations = %+v, want a failed slsa_provenance result", got)
			}
			if got.Reason != "certificate chain is not trusted" {
				t.Errorf("Reason = %q, want the failure reason", got.Reason)
			}
			if got.SLSA != nil {
				t.Errorf("SLSA = %+v, want none: a failed bundle's identity is not verified", got.SLSA)
			}
			want := slsaClaimedIdentity{
				BuilderID:        "https://token.actions.githubusercontent.com",
				SourceRepository: "https://github.com/acme/widget",
				WorkflowRef:      "https://github.com/acme/widget/.github/workflows/release.yml@refs/tags/v1.0.0",
			}
			if got.Claimed == nil || *got.Claimed != want {
				t.Errorf("Claimed = %+v, want %+v", got.Claimed, want)
			}
		})
	}

	t.Run("a failed bundle that stated no identity has no claimed field", func(t *testing.T) {
		got := lookup(t, pypiRec, ProvenanceStatement{Status: "failed", Reason: "provenance: malformed bundle", VerifiedAt: checkedAt})
		if got.Status != "failed" || got.Reason == "" {
			t.Fatalf("Attestations = %+v, want a failed result with its reason", got)
		}
		if got.Claimed != nil {
			t.Errorf("Claimed = %+v, want none", got.Claimed)
		}
	})
}

// TestAttestationsForDetail_NotAvailableReason locks in notAvailableReason's
// dispatch: a fixed-upstream ecosystem with a known public registry gets
// that registry named, an ecosystem without one (a tenant-configured
// upstream, or anything else not in registryDisplayName) gets the
// generic-but-honest "this upstream" wording, a self-published ecosystem
// gets told it isn't proxied at all, and terraform's own sub-case
// messaging (terraformAttestationStatus's "wrong ecosystem" placeholder,
// here reached via platform=="" for ecosystem=="terraform" itself) is
// left untouched by the dispatcher-level override.
func TestAttestationsForDetail_NotAvailableReason(t *testing.T) {
	deps := Deps{} // Provenance and TerraformAttestations both nil — every path falls through to "not available"

	tests := []struct {
		name       string
		ecosystem  string
		wantKind   attestationKind
		wantReason string
	}{
		{
			name:       "npm names its real public registry",
			ecosystem:  "npm",
			wantKind:   attestationKindNotAvailable,
			wantReason: "npm's registry doesn't publish a per-package signature kurra can verify, nothing to check for this proxied artifact.",
		},
		{
			name:       "pypi names its real public registry",
			ecosystem:  "pypi",
			wantKind:   attestationKindNotAvailable,
			wantReason: "PyPI doesn't publish a per-package signature kurra can verify, nothing to check for this proxied artifact.",
		},
		{
			name:       "docker has no single registry to name — tenant-configured upstream",
			ecosystem:  "docker",
			wantKind:   attestationKindNotAvailable,
			wantReason: "This upstream doesn't publish a signature kurra can verify, nothing to check for this proxied artifact.",
		},
		{
			name:       "npm-published isn't proxied at all",
			ecosystem:  "npm-published",
			wantKind:   attestationKindNotAvailable,
			wantReason: "This is a self-published artifact, not proxied from a public registry — signature verification isn't available for it yet.",
		},
		{
			name:       "terraform keeps terraformAttestationStatus's own generic reason, untouched by the ecosystem override",
			ecosystem:  "terraform",
			wantKind:   attestationKindNotAvailable,
			wantReason: notAvailableAttestations.Reason,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := attestationsForDetail(context.Background(), deps, "t1", tt.ecosystem, "some-package", "1.0.0", "sha256hex", "sri", "")
			if got.Kind != tt.wantKind {
				t.Fatalf("Kind = %q, want %q", got.Kind, tt.wantKind)
			}
			if got.Reason != tt.wantReason {
				t.Fatalf("Reason = %q, want %q", got.Reason, tt.wantReason)
			}
		})
	}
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
