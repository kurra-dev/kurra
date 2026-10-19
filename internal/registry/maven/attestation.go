package maven

import (
	"context"
	"errors"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/sigstoreverify"
)

// A publisher can deploy a Sigstore bundle beside a file (<file>.sigstore.json),
// signing the file's SHA-256 with a short-lived certificate that names the
// workflow that built it. Maven Central accepts and serves them where the
// publisher added one; it is optional. The bundle sits at the same upstream as
// the file, so any repository is asked, not only Central, and a repository with
// none is recorded as unsigned rather than treated as a failure.

// maxBundleBytes bounds a downloaded bundle; real ones are about ten kilobytes.
const maxBundleBytes = 4 << 20

var _ registry.AttestationVerifier = (*Adapter)(nil)

// HasAttestations implements registry.AttestationVerifier for every file a
// bundle can sign, which is every file the signature check applies to.
func (a *Adapter) HasAttestations(art registry.Artifact) bool {
	return a.VerifiesContent(art)
}

// VerifyAttestation implements registry.AttestationVerifier.
func (a *Adapter) VerifyAttestation(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeAttestation}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}

	var cred *registry.Credential
	if content.Credential != nil {
		var err error
		if cred, err = content.Credential(ctx); err != nil {
			return fail(registry.VerificationUnverifiable, "the upstream credential could not be used to fetch the Sigstore bundle")
		}
	}
	bundle, found, err := a.fetchSidecar(ctx, art, ".sigstore.json", maxBundleBytes, cred)
	switch {
	case err != nil:
		return fail(registry.VerificationUnverifiable, "the upstream's Sigstore bundle for this file could not be fetched")
	case !found:
		return fail(registry.VerificationUnsigned, "the publisher attached no Sigstore bundle to this file")
	}

	digest, err := sigstoreverify.FileSHA256(content.Path)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the file could not be read to check it")
	}
	// Central's bundles are bare message signatures over the file's bytes, with
	// no subject, so this is a digest check for those; the expected filename
	// binds only a bundle that carries an in-toto statement.
	filename := art.Path[strings.LastIndex(art.Path, "/")+1:]
	id, err := sigstoreverify.Verify(sigstoreverify.Input{Bundle: bundle, Algorithm: "sha256", Digest: digest, ExpectedSubject: filename, ExtraTrustedRoot: sigstoreverify.ExtraTrustedRootFrom(ctx)})
	switch {
	case errors.Is(err, sigstoreverify.ErrInvalid):
		return fail(registry.VerificationInvalid, "the file's Sigstore bundle does not verify for these bytes")
	case err != nil:
		return fail(registry.VerificationUnverifiable, "the Sigstore bundle could not be verified")
	}
	v.State, v.KeyID, v.Provenance = registry.VerificationVerified, id.Label(), id.Provenance()
	return v
}
