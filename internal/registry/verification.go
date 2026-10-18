package registry

import (
	"context"
	"time"
)

// VerificationState is what judging a file against what its upstream
// publishes found.
type VerificationState string

const (
	// VerificationVerified: what the upstream published vouches for the file.
	VerificationVerified VerificationState = "verified"
	// VerificationUnsigned: the upstream published nothing to check the file against.
	VerificationUnsigned VerificationState = "unsigned"
	// VerificationInvalid: the upstream published something and the file does not match it.
	VerificationInvalid VerificationState = "invalid"
	// VerificationUnverifiable: what the file is checked against could not be read.
	VerificationUnverifiable VerificationState = "unverifiable"
	// VerificationNotApplicable: this upstream publishes nothing to check, by design.
	VerificationNotApplicable VerificationState = "not_applicable"
)

// How a file was checked. A verification names its scheme so a screen can say
// what was compared, since "signature" is not true of every ecosystem.
const (
	// SchemeSignature: a signature over metadata, made by a key the upstream
	// publishes (npm).
	SchemeSignature = "signature"
	// SchemeChecksumDatabase: the file's hash against a signed, append-only
	// checksum log (the Go checksum database).
	SchemeChecksumDatabase = "checksum_database"
	// SchemeAttestation: a signed statement, published beside the file, that a
	// named publisher built it (a Sigstore attestation). A verification names
	// the publisher in KeyID.
	SchemeAttestation = "attestation"
)

// Provenance is where and how a verified attestation says a file was built,
// read from the signer's certificate. A field the certificate does not name is
// empty. Links are https only, and the commit and workflow links are built
// only for a host whose URL layout is known.
type Provenance struct {
	// Issuer is the OIDC issuer that vouched for the build, such as
	// "https://token.actions.githubusercontent.com".
	Issuer     string `json:"issuer,omitempty"`
	Repository string `json:"repository,omitempty"`
	Ref        string `json:"ref,omitempty"`
	Commit     string `json:"commit,omitempty"`
	CommitURL  string `json:"commit_url,omitempty"`
	// Workflow is the path of the build definition in the repository.
	Workflow    string `json:"workflow,omitempty"`
	WorkflowURL string `json:"workflow_url,omitempty"`
	// Trigger is the event that started the run, such as "push".
	Trigger string `json:"trigger,omitempty"`
	// Runner is where the build ran: "github-hosted" or "self-hosted".
	Runner string `json:"runner,omitempty"`
	RunURL string `json:"run_url,omitempty"`
	// PredicateType is the kind of statement the attestation makes.
	PredicateType string `json:"predicate_type,omitempty"`
	// LogIndex is the entry's position in the transparency log; LogURL opens it.
	LogIndex *int64 `json:"log_index,omitempty"`
	LogURL   string `json:"log_url,omitempty"`
	// SignedAt is when the transparency log recorded the signature.
	SignedAt *time.Time `json:"signed_at,omitempty"`
}

// Verification is the outcome of judging one file.
type Verification struct {
	State  VerificationState
	Scheme string
	// KeyID names what vouched for the file: a signing key, or the log.
	KeyID  string
	Reason string
	// Provenance is where the build ran, for a verified attestation that names
	// it. Nil otherwise.
	Provenance *Provenance
	// Definitive marks an invalid verdict that shows the file is not what the
	// upstream's authority vouches for, as a digest mismatch does: it refuses
	// the file whatever the tenant's policy says, instead of being recorded for
	// a policy to judge.
	Definitive bool
}

// ContentFile is a complete file on local disk, readable but not to be changed.
type ContentFile struct {
	Path string
	// Credential resolves the upstream credential the file was fetched with,
	// for a verifier that fetches a companion file (a detached signature) from
	// the same upstream. (nil, nil) means anonymous; an error means the
	// credential is configured but unusable, so the upstream must not be
	// contacted. It may be nil when the caller has none to offer.
	Credential func(ctx context.Context) (*Credential, error)
}

// AttestationVerifier is implemented by an adapter whose upstream publishes a
// signed statement about who built a file, in addition to whatever else the
// adapter verifies (npm's registry signature, for one). Its result is kept as
// a second record beside the first; an adapter whose attestation is its only
// verification (PyPI) implements ContentVerifier instead.
type AttestationVerifier interface {
	Adapter
	// HasAttestations reports whether art's upstream could publish one, without
	// I/O.
	HasAttestations(art Artifact) bool
	// VerifyAttestation judges the file. Its scheme is SchemeAttestation.
	VerifyAttestation(ctx context.Context, art Artifact, content ContentFile) Verification
}

// ContentVerifier is implemented by adapters whose upstream publishes
// something a file's own bytes can be checked against, such as Go's checksum
// database. Unlike SignatureAdapter, which reads signed metadata, it needs the
// file itself, so it runs once the file has been fetched. It feeds the same
// policy and the same kept record as SignatureAdapter.
type ContentVerifier interface {
	Adapter
	// VerifiesContent says whether art's bytes can be judged, without I/O.
	// False for a file the ecosystem publishes nothing about.
	VerifiesContent(art Artifact) bool
	// VerificationScheme names what the file is compared with (one of the
	// Scheme constants), so a check that could not run still says which it was.
	VerificationScheme() string
	// VerifyContent judges the complete file. It never fails the fetch: a
	// check that could not run answers VerificationUnverifiable.
	VerifyContent(ctx context.Context, art Artifact, content ContentFile) Verification
}
