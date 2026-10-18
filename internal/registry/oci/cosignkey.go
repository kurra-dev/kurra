package oci

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// An image signed with a cosign key pair has the same signature image as a
// keyless one (the manifest tagged sha256-<digest>.sig, a payload layer naming
// the image, the signature in an annotation) and no certificate. The signature
// does not name its key, so it is checked against the cosign public keys the
// tenant registered on the mirror. That is a registry signature, as an OpenPGP
// signature is for a Maven or apt mirror, where a keyless one is the build
// attestation.

// verifyCosignKey judges the key-based cosign signature of the manifest at
// content.Path against the cosign keys registered on the mirror. An image with
// no signature is unsigned, one signed by a key the mirror does not hold is
// unverifiable (the signature does not say which key made it, so another key
// cannot be told from an altered signature), and one whose payload does not
// hold up is invalid. A keyless signature is not this record's: it is the
// build attestation.
//
// The signature is read from the signature image tagged sha256-<digest>.sig,
// and failing that from a signature bundle published as a referrer.
func (a *Adapter) verifyCosignKey(ctx context.Context, art registry.Artifact, content registry.ContentFile, all []signingkeys.Key) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeSignature}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}

	if isSignatureImage(content.Path) {
		return fail(registry.VerificationNotApplicable, "")
	}
	keys := signingkeys.Active(all, signingkeys.KeyTypeCosign)
	if len(keys) == 0 {
		return fail(registry.VerificationUnverifiable, reasonNoCosignKeys)
	}

	legacy := a.verifyCosignKeyLegacy(ctx, art, content, keys)
	if legacy.State == registry.VerificationVerified {
		return legacy
	}
	return bestOf(legacy, a.verifyBundlesKey(ctx, art, content, keys))
}

// verifyCosignKeyLegacy is verifyCosignKey for the signature image, against
// keys, the cosign keys registered on the mirror.
func (a *Adapter) verifyCosignKeyLegacy(ctx context.Context, art registry.Artifact, content registry.ContentFile, keys []signingkeys.Key) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeSignature}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}

	digest := strings.TrimPrefix(art.Path, "manifests/")
	// A manifest listed by an index whose key-based signature was verified is
	// vouched for by it — but only while the key that signed the index is still
	// registered. A revoked key must stop vouching for the children it once
	// covered, not keep them Verified on every later fill. See
	// the 2026-10-18 security audit Finding 7.
	if a.Lineage != nil && art.RegistryID != "" {
		if _, signer, ok, err := a.Lineage.SignedParent(ctx, art.RegistryID, art.Name, LineageSignature, digest); err == nil && ok && signerIsActive(signer, keys) {
			v.State, v.KeyID = registry.VerificationVerified, signer
			return v
		}
	}

	img, early := a.fetchSignatureImage(ctx, art, content, registry.SchemeSignature)
	if early != nil {
		return *early
	}

	var payloads int
	var keyed, unregistered bool
	var failure error
	for _, layer := range img.sm.Layers {
		if layer.MediaType != cosignPayloadType {
			continue
		}
		payloads++
		if layer.Annotations[annoCertificate] != "" {
			continue // keyless: the build attestation
		}
		keyed = true
		sig, err := base64.StdEncoding.DecodeString(layer.Annotations[annoSignature])
		if err != nil || len(sig) == 0 {
			failure = errors.New("the signature layer carries no signature")
			continue
		}
		payload, err := a.readLimited(ctx, registry.Artifact{Ecosystem: art.Ecosystem, Name: art.Name, Path: "blobs/" + layer.Digest}, img.cred, maxSignaturePayload)
		if err != nil {
			return fail(registry.VerificationUnverifiable, "the image's signature could not be fetched")
		}
		sum := sha256.Sum256(payload)
		if "sha256:"+hex.EncodeToString(sum[:]) != layer.Digest {
			failure = errors.New("signature payload does not match its digest")
			continue
		}
		if err := payloadNamesImage(payload, digest); err != nil {
			failure = err
			continue
		}
		verified, err := signingkeys.VerifyCosign(keys, payload, sig)
		if err != nil {
			unregistered = true
			continue
		}
		v.State, v.KeyID = registry.VerificationVerified, verified.SignerFingerprint
		a.noteChildren(ctx, art, digest, LineageSignature, v.KeyID, content.Path)
		return v
	}
	switch {
	case failure != nil:
		return fail(registry.VerificationInvalid, "the image's key-based signature does not hold up")
	case unregistered:
		return fail(registry.VerificationUnverifiable, "the image is signed with a key that is not registered on this mirror")
	case payloads == 0:
		return fail(registry.VerificationUnverifiable, "the image's signature manifest has no cosign signature payload")
	case !keyed:
		return fail(registry.VerificationUnsigned, "the image carries only a keyless signature, which is judged as its build attestation")
	}
	return fail(registry.VerificationUnsigned, "no key-based cosign signature is published for this image")
}
