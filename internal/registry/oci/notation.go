package oci

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/notationverify"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// Notation (the Notary Project) signs an image with an X.509 certificate chain
// and keeps the signature as an OCI referrer: a manifest whose artifactType is
// application/vnd.cncf.notary.signature (an older form has none, and the config
// media type says it), whose subject is the image and whose one layer is the
// envelope, JWS or COSE. A mirror trusts a signature when its chain contains a
// certificate the tenant registered on it, as the registry signature of the
// image. Revocation of the signing certificate is not checked.

const (
	notationArtifactType = "application/vnd.cncf.notary.signature"

	// maxNotationSignatures bounds how many referrers of an image are read as
	// Notation signatures, and maxNotationEnvelopeBytes the size of one.
	maxNotationSignatures    = 16
	maxNotationEnvelopeBytes = 1 << 20

	// reasonNotationRevocation is said of a signature that verifies: a verified
	// record has no other place to say what was not checked.
	reasonNotationRevocation = "revocation of the signing certificate was not checked"

	reasonNoNotationCerts = "no Notation certificates are registered on this mirror, so a Notation signature cannot be checked"
)

// notationSig is one Notation signature envelope published for an image.
type notationSig struct {
	mediaType string
	raw       []byte
}

// notationLookup is the Notation signatures published for one manifest. err is
// set when the registry could not be asked.
type notationLookup struct {
	sigs []notationSig
	err  error
}

// notationLookup finds the Notation signatures published for the manifest at
// art.Path, reading them once for the records that look for them.
func (a *Adapter) notationLookup(ctx context.Context, art registry.Artifact, content registry.ContentFile) notationLookup {
	e := a.memo.entry(art.RegistryID+"|"+art.Name+"|"+art.Path, time.Now())
	e.mu.Lock()
	if e.notation != nil {
		defer e.mu.Unlock()
		return *e.notation
	}
	e.mu.Unlock()

	refs := a.referrerLookup(ctx, art, content)
	if refs.err != nil {
		return notationLookup{err: refs.err}
	}
	digest := strings.TrimPrefix(art.Path, "manifests/")
	isEnvelope := func(t string) bool { return t == notationverify.MediaTypeJWS || t == notationverify.MediaTypeCOSE }
	var out []notationSig
	considered := 0
	for _, d := range refs.descriptors {
		if d.ArtifactType != notationArtifactType || !digestRef.MatchString(d.Digest) {
			continue
		}
		if considered++; considered > maxNotationSignatures {
			break
		}
		mediaType, raw, err := a.referrerLayer(ctx, repoOf(art), d.Digest, digest, refs.cred, isEnvelope, maxNotationEnvelopeBytes)
		if err != nil {
			return notationLookup{err: err}
		}
		if raw != nil {
			out = append(out, notationSig{mediaType: mediaType, raw: raw})
		}
	}
	l := notationLookup{sigs: out}
	e.mu.Lock()
	e.notation = &l
	e.mu.Unlock()
	return l
}

// verifyNotation judges the Notation signatures published for the manifest at
// content.Path against the certificates registered on the mirror. An image with
// none is unsigned; one signed from a certificate the mirror does not hold is
// unverifiable; one whose signature does not hold up (it is about another
// image, has expired, or its certificates are not valid) is invalid.
func (a *Adapter) verifyNotation(ctx context.Context, art registry.Artifact, content registry.ContentFile, all []signingkeys.Key) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeSignature}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}

	if isSignatureImage(content.Path) {
		return fail(registry.VerificationNotApplicable, "")
	}
	certs, from := signingkeys.NotationCertificates(all)
	if len(certs) == 0 {
		return fail(registry.VerificationUnverifiable, reasonNoNotationCerts)
	}

	digest := strings.TrimPrefix(art.Path, "manifests/")
	// A manifest listed by an index whose Notation signature was verified is
	// vouched for by it, as for a cosign signature — but only while the
	// Notation certificate that signed the index is still registered, and only
	// through a Notation-kind lineage entry so a cosign-vouched child is never
	// accepted here. See the 2026-10-18 security audit Finding 7.
	if a.Lineage != nil && art.RegistryID != "" {
		if _, signer, ok, err := a.Lineage.SignedParent(ctx, art.RegistryID, art.Name, LineageNotation, digest); err == nil && ok && signerIsActive(signer, from) {
			v.State, v.KeyID = registry.VerificationVerified, signer
			return v
		}
	}

	l := a.notationLookup(ctx, art, content)
	if l.err != nil {
		return fail(registry.VerificationUnverifiable, l.err.Error())
	}
	if len(l.sigs) == 0 {
		return fail(registry.VerificationUnsigned, "no Notation signature is published for this image")
	}

	target := notationverify.Target{Digest: digest}
	if fi, err := os.Stat(content.Path); err == nil {
		target.Size = fi.Size()
	}
	var untrusted bool
	var invalid string
	for _, s := range l.sigs {
		res, err := notationverify.Verify(s.mediaType, s.raw, certs, target, time.Now())
		switch {
		case err == nil:
			v.State, v.KeyID, v.Reason = registry.VerificationVerified, from[res.Trusted].Fingerprint, reasonNotationRevocation
			a.noteChildren(ctx, art, digest, LineageNotation, v.KeyID, content.Path)
			return v
		case errors.Is(err, notationverify.ErrUntrusted):
			untrusted = true
		default:
			invalid = "the image's Notation signature does not hold up"
		}
	}
	if invalid != "" {
		return fail(registry.VerificationInvalid, invalid)
	}
	if untrusted {
		return fail(registry.VerificationUnverifiable, "the image's Notation signature is from a certificate that is not registered on this mirror")
	}
	return fail(registry.VerificationUnsigned, "no Notation signature is published for this image")
}
