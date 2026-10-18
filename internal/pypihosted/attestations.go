package pypihosted

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
)

// ProvenanceIngester verifies and records a build-provenance bundle for an
// uploaded artifact. digest is "<algorithm>:<hex>" of the stored bytes, and
// subjectName the distribution filename the attestation must name (PEP 740),
// so one release's attestation cannot be replayed for another. verified is
// false when the bundle is malformed or its signature,
// certificate chain or subject do not check out, or when publishers is not
// empty and the signer matches none of its patterns; an error means the
// verification could not be carried out. The outcome is recorded either way.
// Without publishers only the bundle itself is checked, not who signed it.
type ProvenanceIngester interface {
	IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest, subjectName string, evidence []byte, publishers []string) (verified bool, err error)
}

// pep740Attestation mirrors one entry of PEP 740's `attestations` JSON
// array — confirmed against a real PyPI provenance response
// (https://pypi.org/integrity/pip/25.2/pip-25.2-py3-none-any.whl/provenance,
// see testdata/pip-25.2-pep740-provenance.json), not assumed from the
// spec text alone.
type pep740Attestation struct {
	VerificationMaterial struct {
		Certificate         string            `json:"certificate"`
		TransparencyEntries []json.RawMessage `json:"transparency_entries"`
	} `json:"verification_material"`
	Envelope struct {
		Statement string `json:"statement"`
		Signature string `json:"signature"`
	} `json:"envelope"`
}

// pep740ToSigstoreBundle re-shapes one PEP 740 Attestation object into a
// canonical Sigstore Bundle (application/vnd.dev.sigstore.bundle+json) —
// confirmed via a real fetched example (see pep740Attestation's doc) that
// PEP 740's own schema is NOT byte-compatible with a real Bundle (the
// spec's "envelope"/"verification_material" wrapper is PyPI-specific),
// even though transparency_entries[] items are already shaped exactly
// like a Bundle's tlogEntries[] — same field names (logIndex, logId,
// kindVersion, integratedTime, inclusionPromise, inclusionProof,
// canonicalizedBody) confirmed byte-for-byte against that same real
// example, so only the outer envelope needs re-wrapping, not each entry.
// provenance.Verifier only ever sees the result of this conversion, never
// a raw PEP 740 object.
func pep740ToSigstoreBundle(a pep740Attestation) ([]byte, error) {
	tlogEntries := a.VerificationMaterial.TransparencyEntries
	if tlogEntries == nil {
		tlogEntries = []json.RawMessage{}
	}
	bundle := map[string]any{
		"mediaType": "application/vnd.dev.sigstore.bundle.v0.3+json",
		"verificationMaterial": map[string]any{
			"certificate": map[string]any{"rawBytes": a.VerificationMaterial.Certificate},
			"tlogEntries": tlogEntries,
		},
		"dsseEnvelope": map[string]any{
			"payload":     a.Envelope.Statement,
			"payloadType": "application/vnd.in-toto+json",
			"signatures": []map[string]any{
				{"sig": a.Envelope.Signature, "keyid": ""},
			},
		},
	}
	return json.Marshal(bundle)
}

// attestationSet is the attestations an upload carried: the JSON array as
// received (what is stored and served back inside a provenance object) and
// its parsed entries.
type attestationSet struct {
	raw   []byte
	items []pep740Attestation
}

// sha256Hex is the hex sha256 of the received array, its storage key.
func (s attestationSet) sha256Hex() string {
	sum := sha256.Sum256(s.raw)
	return hex.EncodeToString(sum[:])
}

// parseAttestations reads PEP 740's attestations form field: a JSON array of
// one or more Attestation objects.
func parseAttestations(raw string) (attestationSet, error) {
	var items []pep740Attestation
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return attestationSet{}, fmt.Errorf("attestations is not a JSON array of attestation objects: %w", err)
	}
	if len(items) == 0 {
		return attestationSet{}, errors.New("attestations is an empty array")
	}
	for i, a := range items {
		if a.Envelope.Statement == "" || a.Envelope.Signature == "" || a.VerificationMaterial.Certificate == "" {
			return attestationSet{}, fmt.Errorf("attestation %d is missing its envelope or verification material", i)
		}
	}
	compact := &bytes.Buffer{}
	if err := json.Compact(compact, []byte(raw)); err != nil {
		return attestationSet{}, err
	}
	return attestationSet{raw: compact.Bytes(), items: items}, nil
}

// verify checks every attestation independently against the uploaded file's
// own sha256, PyPI's subject digest algorithm (confirmed against the real
// pip 25.2 example; unlike npm, whose bundle carries a sha512 subject). A
// single upload can legitimately carry more than one attestation, each
// recorded as its own statement. verified is true only when all of them
// verify; err is the first failure to carry verification out. publishers are
// the signers the registry allows, none for any.
func (s attestationSet) verify(ctx context.Context, ing ProvenanceIngester, tenantID, normalizedName, filename, sha256Hex string, publishers []string) (verified bool, err error) {
	verified = true
	for i, a := range s.items {
		bundle, err := pep740ToSigstoreBundle(a)
		if err != nil {
			return false, fmt.Errorf("attestation %d: %w", i, err)
		}
		ok, err := ing.IngestProvenance(ctx, tenantID, pypiPublishedEcosystem, normalizedName, "sha256:"+sha256Hex, filename, bundle, publishers)
		if err != nil {
			return false, fmt.Errorf("attestation %d: %w", i, err)
		}
		if !ok {
			verified = false
		}
	}
	return verified, nil
}

// verifyQuietly verifies and records the attestations of an accepted upload
// without letting the outcome affect it: a failed or unverifiable bundle is
// logged, and the upload stays published.
func (s attestationSet) verifyQuietly(ctx context.Context, ing ProvenanceIngester, tenantID, normalizedName, filename, sha256Hex string, publishers []string) {
	ok, err := s.verify(ctx, ing, tenantID, normalizedName, filename, sha256Hex, publishers)
	switch {
	case err != nil:
		slog.WarnContext(ctx, "pypi upload: provenance ingestion failed", "name", normalizedName, "err", err)
	case !ok:
		slog.WarnContext(ctx, "pypi upload: attestations did not verify", "name", normalizedName)
	}
}

// uploadRejected is a refusal raised while an upload's claim is held, so the
// claim is released and nothing is published.
type uploadRejected struct {
	status  int
	message string
}

func (e *uploadRejected) Error() string { return e.message }

// provenanceObject is the PEP 740 provenance object served for a file: the
// attestations of its upload in one bundle. The publisher entry is left out:
// kurra does not establish which identity signed.
func provenanceObject(attestations []byte) ([]byte, error) {
	return json.Marshal(map[string]any{
		"version":             1,
		"attestation_bundles": []any{map[string]any{"attestations": json.RawMessage(attestations)}},
	})
}

// requireVerifierMessage is the refusal of every upload to a registry that
// requires verified attestations when this build cannot verify them.
const requireVerifierMessage = "This registry requires verified attestations (PEP 740), but this kurra build has no attestation verifier, so it cannot accept uploads."
