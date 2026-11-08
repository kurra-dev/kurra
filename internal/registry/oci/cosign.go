package oci

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/notationverify"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/sigstoreverify"
)

// A project that signs an image with cosign, keyless, pushes the signature to
// the same repository as an image tagged "sha256-<digest>.sig". Its single
// layer is a small "simple signing" payload naming the image digest; the
// signature, the Fulcio certificate and the transparency-log entry travel as
// annotations of that layer. Verifying it proves who signed that digest.
//
// Only keyless signatures are checked: one with no certificate cannot say who
// signed, and no key is registered to compare it with.

// Media types and annotation names cosign writes.
const (
	cosignPayloadType   = "application/vnd.dev.cosign.simplesigning.v1+json"
	annoSignature       = "dev.cosignproject.cosign/signature"
	annoCertificate     = "dev.sigstore.cosign/certificate"
	annoBundle          = "dev.sigstore.cosign/bundle"
	maxSignaturePayload = 64 << 10
)

// digestRef matches a "sha256:<hex>" digest.
var digestRef = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

var _ registry.ContentVerifier = (*Adapter)(nil)

// VerifiesContent implements registry.ContentVerifier for manifests fetched by
// digest, the only addressing a signature can be about.
func (a *Adapter) VerifiesContent(art registry.Artifact) bool {
	return strings.HasPrefix(art.Path, "manifests/") && digestRef.MatchString(strings.TrimPrefix(art.Path, "manifests/"))
}

var _ registry.ClientVerifier = (*Adapter)(nil)

// ClientVerifies implements registry.ClientVerifier: a client fetches a blob
// by its digest and checks the bytes against it.
func (a *Adapter) ClientVerifies(art registry.Artifact) bool {
	return strings.HasPrefix(art.Path, "blobs/") && digestRef.MatchString(strings.TrimPrefix(art.Path, "blobs/")) && art.ExpectedSHA256 != ""
}

// signatureManifest is the part of a signature image's manifest that is read.
type signatureManifest struct {
	ArtifactType string `json:"artifactType"`
	Layers       []struct {
		MediaType   string            `json:"mediaType"`
		Digest      string            `json:"digest"`
		Size        int64             `json:"size"`
		Annotations map[string]string `json:"annotations"`
	} `json:"layers"`
}

// verifyCosign judges the keyless cosign signature of the manifest at
// content.Path: the build attestation of an image or a chart. It is read from
// the signature image, and failing that from a signature bundle published as a
// referrer.
func (a *Adapter) verifyCosign(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	legacy := a.verifyCosignLegacy(ctx, art, content)
	if legacy.State == registry.VerificationVerified || legacy.State == registry.VerificationNotApplicable {
		return legacy
	}
	return bestOf(legacy, a.verifyBundlesKeyless(ctx, art, content))
}

// verifyCosignLegacy is verifyCosign for the signature image tagged
// sha256-<digest>.sig.
func (a *Adapter) verifyCosignLegacy(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeAttestation}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}

	if isSignatureImage(content.Path) {
		return fail(registry.VerificationNotApplicable, "")
	}
	digest := strings.TrimPrefix(art.Path, "manifests/")

	// A manifest listed by an index whose signature was verified is vouched for
	// by it, without asking the registry again.
	if a.Lineage != nil && art.RegistryID != "" {
		if p, ok, err := a.Lineage.SignedParent(ctx, art.RegistryID, art.Name, LineageAttestation, digest); err == nil && ok {
			v.State, v.KeyID, v.Provenance = registry.VerificationVerified, p.Signer, p.Provenance
			return v
		}
	}

	img, early := a.fetchSignatureImage(ctx, art, content, registry.SchemeAttestation)
	if early != nil {
		return *early
	}
	sm, cred := img.sm, img.cred

	var keyless, failure error
	var noCertificate bool
	for _, layer := range sm.Layers {
		if layer.MediaType != cosignPayloadType {
			continue
		}
		cert := layer.Annotations[annoCertificate]
		if cert == "" {
			noCertificate = true
			continue
		}
		keyless = errors.New("keyless")
		payload, err := a.readLimited(ctx, registry.Artifact{Ecosystem: art.Ecosystem, Name: art.Name, Path: "blobs/" + layer.Digest}, cred, maxSignaturePayload)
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
		bundle, err := bundleFromCosign(cert, layer.Annotations[annoSignature], layer.Annotations[annoBundle], sum[:])
		if err != nil {
			failure = err
			continue
		}
		id, err := sigstoreverify.Verify(sigstoreverify.Input{Bundle: bundle, Algorithm: "sha256", Digest: sum[:], ExtraTrustedRoot: sigstoreverify.ExtraTrustedRootFrom(ctx)})
		if err != nil {
			if !errors.Is(err, sigstoreverify.ErrInvalid) {
				return fail(registry.VerificationUnverifiable, "signatures could not be verified")
			}
			failure = err
			continue
		}
		v.State, v.KeyID, v.Provenance = registry.VerificationVerified, id.Label(), id.Provenance()
		a.noteChildren(ctx, art, digest, LineageAttestation, v, content.Path)
		return v
	}
	switch {
	case failure != nil:
		return fail(registry.VerificationInvalid, "the image's signature does not verify")
	case keyless == nil && noCertificate:
		return fail(registry.VerificationUnsigned, "the image is signed with a key, which names no builder: a key-based signature is judged as its registry signature")
	case keyless == nil:
		return fail(registry.VerificationUnverifiable, "the image's signature manifest has no cosign signature payload")
	}
	return fail(registry.VerificationUnsigned, "no cosign signature is published for this image")
}

// isSignatureImage reports whether the manifest at path is itself a signature
// or attestation image, which carries nothing to sign.
func isSignatureImage(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var m signatureManifest
	return json.Unmarshal(raw, &m) == nil && isSignatureManifest(m)
}

// signatureImage is the cosign signature image of one manifest, and the
// upstream credential it was fetched with, for its payload blobs.
type signatureImage struct {
	sm   signatureManifest
	cred *registry.Credential
}

// imageLookup is what reading a manifest's signature image found: the image, or
// when there is none to read, the state to report and why.
type imageLookup struct {
	img    signatureImage
	state  registry.VerificationState
	reason string
}

// fetchSignatureImage returns the signature image published for the manifest at
// art.Path: the manifest tagged sha256-<digest>.sig. When there is none to read
// it returns the verdict instead, under scheme: unsigned when the registry has
// none, unverifiable when it could not be asked, invalid when it is malformed.
func (a *Adapter) fetchSignatureImage(ctx context.Context, art registry.Artifact, content registry.ContentFile, scheme string) (signatureImage, *registry.Verification) {
	l := a.imageLookup(ctx, art, content)
	if l.state != "" {
		return signatureImage{}, &registry.Verification{Scheme: scheme, State: l.state, Reason: l.reason}
	}
	return l.img, nil
}

// imageLookup reads the signature image once for the records that look for it.
func (a *Adapter) imageLookup(ctx context.Context, art registry.Artifact, content registry.ContentFile) imageLookup {
	e := a.memo.entry(art.RegistryID+"|"+art.Name+"|"+art.Path, time.Now())
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.image != nil {
		return *e.image
	}
	l := a.readSignatureImage(ctx, art, content)
	if l.state != registry.VerificationUnverifiable {
		e.image = &l
	}
	return l
}

func (a *Adapter) readSignatureImage(ctx context.Context, art registry.Artifact, content registry.ContentFile) imageLookup {
	early := func(state registry.VerificationState, reason string) imageLookup {
		return imageLookup{state: state, reason: reason}
	}
	sigArt := art
	sigArt.Path = "manifests/sha256-" + strings.TrimPrefix(strings.TrimPrefix(art.Path, "manifests/"), "sha256:") + ".sig"

	var cred *registry.Credential
	if content.Credential != nil {
		var err error
		if cred, err = content.Credential(ctx); err != nil {
			return early(registry.VerificationUnverifiable, "the upstream credential could not be used to look for a signature")
		}
	}

	// Most images carry no signature, and asking with HEAD answers that
	// without spending a pull on a registry that meters them.
	head, err := a.requestResponse(ctx, http.MethodHead, sigArt, cred, nil)
	if err != nil {
		return early(registry.VerificationUnverifiable, "the registry could not be asked for this image's signature")
	}
	_ = head.Body.Close()
	switch head.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return early(registry.VerificationUnsigned, "no cosign signature is published for this image")
	default:
		return early(registry.VerificationUnverifiable, fmt.Sprintf("the registry answered %d when asked for this image's signature", head.StatusCode))
	}

	body, err := a.readLimited(ctx, sigArt, cred, maxManifestBytes)
	if err != nil {
		return early(registry.VerificationUnverifiable, "the image's signature could not be fetched")
	}
	var sm signatureManifest
	if err := json.Unmarshal(body, &sm); err != nil {
		return early(registry.VerificationInvalid, "the image's signature manifest is malformed")
	}
	return imageLookup{img: signatureImage{sm: sm, cred: cred}}
}

// noteChildren remembers the manifests an index verified as v lists,
// best-effort: a manifest whose parent is not remembered is simply judged on
// its own.
func (a *Adapter) noteChildren(ctx context.Context, art registry.Artifact, digest string, kind LineageKind, v registry.Verification, manifestPath string) {
	if a.Lineage == nil || art.RegistryID == "" {
		return
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return
	}
	var idx struct {
		Manifests []struct {
			Digest string `json:"digest"`
		} `json:"manifests"`
	}
	if json.Unmarshal(raw, &idx) != nil || len(idx.Manifests) == 0 {
		return
	}
	var children []string
	for _, m := range idx.Manifests {
		if digestRef.MatchString(m.Digest) && len(children) < maxIndexChildren {
			children = append(children, m.Digest)
		}
	}
	if len(children) == 0 {
		return
	}
	parent := SignedIndex{Digest: digest, Signer: v.KeyID, Provenance: v.Provenance}
	if err := a.Lineage.NoteChildren(ctx, art.RegistryID, art.Name, kind, parent, children); err != nil {
		slog.WarnContext(ctx, "could not remember the manifests of a signed index", "repo", art.Name, "digest", digest, "err", err)
	}
}

// isSignatureManifest reports whether a manifest is itself a signature or
// attestation image (a cosign or Notation one), which carries nothing to sign.
func isSignatureManifest(m signatureManifest) bool {
	// The decision rests on the layers, not on artifactType, which the
	// publisher sets freely, and *every* layer must be a signature or
	// attestation payload: an image or chart that adds one such layer next to
	// its real ones is still an image, and clients unpack only the layer types
	// they know. Anything else is judged on its merits (Unsigned) rather than
	// waved through as "nothing to verify", which passes a require policy.
	if len(m.Layers) == 0 {
		return false
	}
	for _, l := range m.Layers {
		if !isSignatureLayer(l.MediaType) {
			return false
		}
	}
	return true
}

func isSignatureLayer(mediaType string) bool {
	return strings.HasPrefix(mediaType, "application/vnd.dev.cosign") || strings.HasPrefix(mediaType, "application/vnd.dev.sigstore") ||
		mediaType == "application/vnd.in-toto+json" || mediaType == notationverify.MediaTypeJWS || mediaType == notationverify.MediaTypeCOSE
}

// readLimited GETs a manifest or blob of the same repository, bounded.
func (a *Adapter) readLimited(ctx context.Context, art registry.Artifact, cred *registry.Credential, limit int64) ([]byte, error) {
	resp, err := a.requestResponse(ctx, http.MethodGet, art, cred, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, registry.NewErrUpstreamStatus(art, resp)
	}
	return registry.ReadAllBounded(resp.Body, resp.ContentLength, limit)
}

// payloadNamesImage checks the signed payload is about the image asked for: a
// valid signature over a payload for another digest proves nothing here.
func payloadNamesImage(payload []byte, digest string) error {
	var p struct {
		Critical struct {
			Image struct {
				Digest string `json:"docker-manifest-digest"`
			} `json:"image"`
			Type string `json:"type"`
		} `json:"critical"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf("signature payload is not valid: %w", err)
	}
	if p.Critical.Type != "cosign container image signature" {
		return errors.New("signature payload is not a cosign image signature")
	}
	if p.Critical.Image.Digest != digest {
		return errors.New("signature is for a different image")
	}
	return nil
}

// bundleFromCosign re-shapes a cosign signature's annotations as a Sigstore
// bundle, as cosign itself does to verify one: the leaf certificate, the
// signature over the payload's digest, and the transparency-log entry that
// came with it.
func bundleFromCosign(certPEM, sigB64, rekorBundle string, payloadDigest []byte) ([]byte, error) {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return nil, errors.New("certificate is not PEM")
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return nil, fmt.Errorf("certificate: %w", err)
	}
	if rekorBundle == "" {
		return nil, errors.New("signature has no transparency log entry")
	}
	var rb struct {
		SignedEntryTimestamp string `json:"SignedEntryTimestamp"`
		Payload              struct {
			Body           string `json:"body"`
			IntegratedTime int64  `json:"integratedTime"`
			LogIndex       int64  `json:"logIndex"`
			LogID          string `json:"logID"`
		} `json:"Payload"`
	}
	if err := json.Unmarshal([]byte(rekorBundle), &rb); err != nil {
		return nil, fmt.Errorf("transparency log entry: %w", err)
	}
	logID, err := hex.DecodeString(rb.Payload.LogID)
	if err != nil {
		return nil, fmt.Errorf("transparency log id: %w", err)
	}
	return json.Marshal(map[string]any{
		// Version 0.1, the form a signed entry timestamp (no inclusion proof)
		// is valid in.
		"mediaType": "application/vnd.dev.sigstore.bundle+json;version=0.1",
		"verificationMaterial": map[string]any{
			"x509CertificateChain": map[string]any{"certificates": []map[string]any{
				{"rawBytes": base64.StdEncoding.EncodeToString(block.Bytes)},
			}},
			"tlogEntries": []map[string]any{{
				"logIndex":          strconv.FormatInt(rb.Payload.LogIndex, 10),
				"logId":             map[string]any{"keyId": base64.StdEncoding.EncodeToString(logID)},
				"kindVersion":       map[string]any{"kind": "hashedrekord", "version": "0.0.1"},
				"integratedTime":    strconv.FormatInt(rb.Payload.IntegratedTime, 10),
				"inclusionPromise":  map[string]any{"signedEntryTimestamp": rb.SignedEntryTimestamp},
				"canonicalizedBody": rb.Payload.Body,
			}},
		},
		"messageSignature": map[string]any{
			"messageDigest": map[string]any{"algorithm": "SHA2_256", "digest": base64.StdEncoding.EncodeToString(payloadDigest)},
			"signature":     sigB64,
		},
	})
}
