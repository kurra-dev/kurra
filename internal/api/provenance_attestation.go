package api

import (
	"context"
	"log/slog"
	"time"
)

// ProvenanceReader backs SLSA/in-toto build-provenance verification-status
// reads for a self-produced artifact — see Deps.Provenance's doc. This
// package never imports the enterprise submodule directly (same reasoning
// as NpmPublishExtension's own doc): enterprise/provenance's real
// Postgres-backed implementation satisfies this interface structurally,
// wired in by cmd/kurra.
type ProvenanceReader interface {
	// GetStatement returns the most-recently-recorded provenance
	// Statement for (ecosystem, name, digest), if any. found is false,
	// err nil when nothing has ever been ingested for that subject —
	// callers must not conflate "not found" with an actual read failure.
	GetStatement(ctx context.Context, tenantID, ecosystem, name, digest string) (stmt ProvenanceStatement, found bool, err error)
}

// ProvenanceStatement is this package's own copy of the fields it renders
// off enterprise/provenance.Statement — a plain-struct mirror, not a type
// alias, so internal/api never needs to import the enterprise package
// just to read this back. Scheme/PredicateType/Builder-shaped fields are
// SchemeSigstoreBundle-only today; the other real scheme
// (SchemeGPGDetachedSignature, not yet built) would need its own
// dispatcher branch here, not new fields on this struct — see
// the SLSA attestation design.
type ProvenanceStatement struct {
	Status           string // "verified" | "failed"
	PredicateType    string
	BuilderID        string
	SourceRepository string
	SourceRef        string
	WorkflowRef      string
	RunInvocationURI string
	TrustRoot        string
	Reason           string // populated only when Status == "failed"
	VerifiedAt       time.Time
}

// slsaAttestationStatus tries deps.Provenance for ecosystem/name/digest,
// reporting ok=false whenever there's nothing real to show — a nil
// Provenance (OSS build, or an enterprise build with the feature not yet
// wired), an empty digest (no artifact.checksums.sha256 computed for this
// record — see lookupArtifactHandler), a genuine "never ingested" miss,
// or a read failure (logged, not surfaced — same posture
// terraformAttestationStatus's own failure path already uses). Callers
// fall through to another attestation kind on ok=false, same convention
// terraformAttestationStatus itself follows.
func slsaAttestationStatus(ctx context.Context, deps Deps, tenantID, ecosystem, name, digest string) (attestationStatus, bool) {
	if deps.Provenance == nil || digest == "" {
		return attestationStatus{}, false
	}
	stmt, found, err := deps.Provenance.GetStatement(ctx, tenantID, ecosystem, name, digest)
	if err != nil {
		slog.WarnContext(ctx, "get provenance statement failed", "ecosystem", ecosystem, "name", name, "err", err)
		return attestationStatus{}, false
	}
	if !found {
		return attestationStatus{}, false
	}

	verifiedAt := stmt.VerifiedAt
	status := attestationStatus{
		notAvailable: notAvailable{Status: stmt.Status, Reason: stmt.Reason},
		Kind:         attestationKindSLSAProvenance,
	}
	if !verifiedAt.IsZero() {
		status.VerifiedAt = &verifiedAt
	}
	if stmt.Status == "verified" {
		status.SLSA = &slsaProvenanceDetail{
			PredicateType:    stmt.PredicateType,
			BuilderID:        stmt.BuilderID,
			SourceRepository: stmt.SourceRepository,
			SourceRef:        stmt.SourceRef,
			WorkflowRef:      stmt.WorkflowRef,
			RunInvocationURI: stmt.RunInvocationURI,
			TrustRoot:        stmt.TrustRoot,
		}
	}
	return status, true
}

// attestationsForDetail is lookupArtifactHandler's single entry point for
// artifactDetail.Attestations — tries SLSA provenance first (real for a
// self-produced artifact), falling back to Terraform's existing
// signature-verification check (real for a proxied provider archive),
// and finally the shared not-available placeholder. The two checks are
// mutually exclusive in practice today (an ecosystem is either
// "npm-published"-shaped or "terraform"-shaped, never both), but this
// dispatcher doesn't assume that — it just tries SLSA, then Terraform, in
// order, same pattern a third real kind would extend.
func attestationsForDetail(ctx context.Context, deps Deps, tenantID, ecosystem, name, version, path, digest, platform string) attestationStatus {
	if status, ok := slsaAttestationStatus(ctx, deps, tenantID, ecosystem, name, digest); ok {
		return status
	}
	return terraformAttestationStatus(ctx, deps, tenantID, ecosystem, name, version, platform)
}
