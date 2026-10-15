package api

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"log/slog"
	"strings"
	"time"
)

// ProvenanceReader backs SLSA/in-toto build-provenance verification-status
// reads for a self-produced artifact — see Deps.Provenance's doc. This
// package never imports the enterprise submodule directly (same reasoning
// as NpmHosted's own doc): enterprise/provenance's real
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

// sriToSHA512Digest converts a catalog record's own sri field
// ("sha512-<base64>" — the encoding every populate path in this codebase
// computes unconditionally, regardless of ecosystem; see
// cache.Gateway's populate/PopulateFromBytes) into the "sha512:<hex>"
// form a real evidence bundle's own subject digest sometimes matches —
// npm's own SLSA provenance bundle carries a sha512 subject digest
// (matching npm's `integrity` convention, confirmed against a real npm
// attestation — see the SLSA attestation design), not sha256.
func sriToSHA512Digest(sri string) (digest string, ok bool) {
	const prefix = "sha512-"
	if !strings.HasPrefix(sri, prefix) {
		return "", false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sri, prefix))
	if err != nil {
		return "", false
	}
	return "sha512:" + hex.EncodeToString(raw), true
}

// candidateDigests returns every digest form a real provenance backend
// might have keyed Subject.Digest by for this record, tried in order —
// there is no single universal algorithm: npm's real Sigstore bundle
// subject digest is sha512 (matching npm's own `integrity` field), while
// PyPI's and Maven's are both sha256 (confirmed against a real PyPI
// attestation and a real Maven .sigstore.json — see
// the SLSA attestation design), matching each ecosystem's own native
// checksum convention rather than one shared choice. Exactly one
// candidate can ever have a real row for a given record, so trying both
// in sequence is unambiguous, not a guess.
func candidateDigests(sha256Hex, sri string) []string {
	var out []string
	if sha256Hex != "" {
		out = append(out, "sha256:"+sha256Hex)
	}
	if d, ok := sriToSHA512Digest(sri); ok {
		out = append(out, d)
	}
	return out
}

// slsaAttestationStatus tries deps.Provenance for ecosystem/name, keyed
// by each of candidateDigests' forms in turn, reporting ok=false whenever
// there's nothing real to show — a nil Provenance (OSS build, or an
// enterprise build with the feature not yet wired), no candidate digest
// at all (no checksum computed for this record yet — see
// lookupArtifactHandler), a genuine "never ingested" miss on every
// candidate, or a read failure (logged, not surfaced — same posture
// terraformAttestationStatus's own failure path already uses). Callers
// fall through to another attestation kind on ok=false, same convention
// terraformAttestationStatus itself follows.
func slsaAttestationStatus(ctx context.Context, deps Deps, tenantID, ecosystem, name, sha256Hex, sri string) (attestationStatus, bool) {
	if deps.Provenance == nil {
		return attestationStatus{}, false
	}
	var stmt ProvenanceStatement
	found := false
	for _, digest := range candidateDigests(sha256Hex, sri) {
		var err error
		stmt, found, err = deps.Provenance.GetStatement(ctx, tenantID, ecosystem, name, digest)
		if err != nil {
			slog.WarnContext(ctx, "get provenance statement failed", "ecosystem", ecosystem, "name", name, "err", err)
			return attestationStatus{}, false
		}
		if found {
			break
		}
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
	switch stmt.Status {
	case "verified":
		status.SLSA = &slsaProvenanceDetail{
			PredicateType:    stmt.PredicateType,
			BuilderID:        stmt.BuilderID,
			SourceRepository: stmt.SourceRepository,
			SourceRef:        stmt.SourceRef,
			WorkflowRef:      stmt.WorkflowRef,
			RunInvocationURI: stmt.RunInvocationURI,
			TrustRoot:        stmt.TrustRoot,
		}
	case "failed":
		// What a failed bundle stated about itself is not verified, so it
		// goes in its own field and never in slsa.
		claimed := slsaClaimedIdentity{
			BuilderID:        stmt.BuilderID,
			SourceRepository: stmt.SourceRepository,
			SourceRef:        stmt.SourceRef,
			WorkflowRef:      stmt.WorkflowRef,
			RunInvocationURI: stmt.RunInvocationURI,
		}
		if claimed != (slsaClaimedIdentity{}) {
			status.Claimed = &claimed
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
func attestationsForDetail(ctx context.Context, deps Deps, tenantID, ecosystem, name, version, sha256Hex, sri, platform string) attestationStatus {
	if status, ok := slsaAttestationStatus(ctx, deps, tenantID, ecosystem, name, sha256Hex, sri); ok {
		return status
	}
	status := terraformAttestationStatus(ctx, deps, tenantID, ecosystem, name, version, platform)
	// terraform's own sub-cases (parse failure, lookup error, not yet
	// verified) keep terraformAttestationStatus's own reason — only the
	// "wrong ecosystem entirely" fallback gets replaced with wording
	// about *this* ecosystem's registry, see notAvailableReason's doc.
	if status.Kind == attestationKindNotAvailable && ecosystem != "terraform" {
		status.Reason = notAvailableReason(ecosystem)
	}
	return status
}
