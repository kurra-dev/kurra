package oci

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/sigstoreverify"
)

// Newer cosign stores a signature as a Sigstore bundle attached to the image as
// an OCI 1.1 referrer: a manifest whose artifactType is the bundle media type,
// whose subject is the image and whose one layer is the bundle. What it signs is
// an in-toto statement about the image's digest with an empty predicate of the
// type https://sigstore.dev/cosign/sign/v1, in a DSSE envelope. A keyless
// signature carries a Fulcio certificate and is the build attestation; one made
// with a key carries a hint of the key and is judged against the keys registered
// on the mirror, as the registry signature. A keyless bundle whose statement is
// SLSA build provenance about the image (GitHub's attest-build-provenance, cosign
// attest) is a build attestation too: its certificate names the build the same
// way.
//
// A registry that has the referrers API lists them at /v2/<name>/referrers/<digest>;
// one that does not answers 404, and a client then reads the image index tagged
// sha256-<hex> that other clients keep up to date.

const (
	bundleArtifactPrefix = "application/vnd.dev.sigstore.bundle"
	bundleArtifactType   = "application/vnd.dev.sigstore.bundle.v0.3+json"
	cosignSignPredicate  = "https://sigstore.dev/cosign/sign/v1"
	slsaV02Predicate     = "https://slsa.dev/provenance/v0.2"
	slsaV1Predicate      = "https://slsa.dev/provenance/v1"

	// maxBundleReferrers bounds how many referrers of an image are read as
	// bundles, maxBundleBytes the size of one bundle, and a referrers answer is
	// read up to maxListingBytes. The first page of an answer is all that is read.
	maxBundleReferrers = 16
	maxBundleBytes     = 1 << 20

	acceptIndex = "application/vnd.oci.image.index.v1+json"
)

// bundleLookup is the signature bundles published for one manifest as referrers.
// err is set when the registry could not be asked, which says nothing about
// whether there are any.
type bundleLookup struct {
	bundles []bundleInfo
	err     error
}

// bundleInfo is one bundle of cosign signature, and which kind it is.
type bundleInfo struct {
	raw []byte
	// keyless is true for a bundle with a certificate, false for one with a key.
	keyless bool
	// subject is the sha256 digest of the image the bundle's statement is
	// about, as sha256:<hex>; empty when the statement names none.
	subject string
	// predicate is the statement's predicate type: the cosign signature type,
	// or SLSA provenance for a keyless bundle.
	predicate string
}

// refLookup is what refers to a manifest, as far as a mirror reads it: the
// referrers a registry lists of the kinds of signature it knows, and the
// credential they were listed with, for reading them. err is set when the
// registry could not be asked, which says nothing about whether there are any.
type refLookup struct {
	descriptors []referrerDescriptor
	cred        *registry.Credential
	err         error
}

// referrerLookup lists what refers to the manifest at art.Path, once for the
// forms of signature that look for it.
func (a *Adapter) referrerLookup(ctx context.Context, art registry.Artifact, content registry.ContentFile) refLookup {
	e := a.memo.entry(art.RegistryID+"|"+art.Name+"|"+art.Path, time.Now())
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.refs != nil {
		return *e.refs
	}
	l := a.readReferrers(ctx, art, content)
	if l.err == nil {
		e.refs = &l
	}
	return l
}

func (a *Adapter) readReferrers(ctx context.Context, art registry.Artifact, content registry.ContentFile) refLookup {
	var cred *registry.Credential
	if content.Credential != nil {
		var err error
		if cred, err = content.Credential(ctx); err != nil {
			return refLookup{err: fmt.Errorf("the upstream credential could not be used to look for signatures attached to this image")}
		}
	}
	digest := strings.TrimPrefix(art.Path, "manifests/")
	descriptors, err := a.referrersOf(ctx, repoOf(art), digest, cred, bundleArtifactType, notationArtifactType)
	if err != nil {
		return refLookup{err: err}
	}
	return refLookup{descriptors: descriptors, cred: cred}
}

// repoOf names paths of the repository art is in.
func repoOf(art registry.Artifact) func(string) registry.Artifact {
	return func(path string) registry.Artifact {
		return registry.Artifact{Ecosystem: art.Ecosystem, Name: art.Name, Path: path}
	}
}

// bundleLookup finds the signature bundles published for the manifest at
// art.Path, reading them once for the records that look for them.
func (a *Adapter) bundleLookup(ctx context.Context, art registry.Artifact, content registry.ContentFile) bundleLookup {
	e := a.memo.entry(art.RegistryID+"|"+art.Name+"|"+art.Path, time.Now())
	e.mu.Lock()
	if e.bundles != nil {
		defer e.mu.Unlock()
		return *e.bundles
	}
	e.mu.Unlock()

	refs := a.referrerLookup(ctx, art, content)
	if refs.err != nil {
		return bundleLookup{err: refs.err}
	}
	digest := strings.TrimPrefix(art.Path, "manifests/")
	var out []bundleInfo
	considered := 0
	for _, d := range refs.descriptors {
		if !mayBeBundle(d.ArtifactType) || !digestRef.MatchString(d.Digest) {
			continue
		}
		if considered++; considered > maxBundleReferrers {
			break
		}
		_, raw, err := a.referrerLayer(ctx, repoOf(art), d.Digest, digest, refs.cred, func(t string) bool { return strings.HasPrefix(t, bundleArtifactPrefix) }, maxBundleBytes)
		if err != nil {
			return bundleLookup{err: err}
		}
		if raw == nil {
			continue
		}
		if info, ok := classifyBundle(raw); ok {
			out = append(out, info)
		}
	}
	l := bundleLookup{bundles: out}
	e.mu.Lock()
	e.bundles = &l
	e.mu.Unlock()
	return l
}

// mayBeBundle reports a referrer that may hold a Sigstore bundle, by the type it
// is listed under: the bundle type, or none at all. cosign's bundle format lists
// its signatures in the fallback tag's index under the empty config type
// (application/vnd.oci.empty.v1+json), so the listing cannot be trusted to name
// it; referrerLayer reads only a layer that is a bundle.
func mayBeBundle(artifactType string) bool {
	return strings.HasPrefix(artifactType, bundleArtifactPrefix) || artifactType == "" || artifactType == ociEmptyMediaType
}

// ociEmptyMediaType is the OCI empty descriptor's media type.
const ociEmptyMediaType = "application/vnd.oci.empty.v1+json"

// referrerDescriptor is an entry of a referrers answer.
type referrerDescriptor struct {
	MediaType    string `json:"mediaType"`
	Digest       string `json:"digest"`
	ArtifactType string `json:"artifactType"`
}

// referrersOf lists what refers to digest of the artifact types given: the
// referrers API, once for each type, else the index tagged sha256-<hex> that
// lists them all. A registry with neither has none.
func (a *Adapter) referrersOf(ctx context.Context, repo func(string) registry.Artifact, digest string, cred *registry.Credential, artifactTypes ...string) ([]referrerDescriptor, error) {
	const asking = "the registry could not be asked what refers to this image"
	list := func(path string) (descriptors []referrerDescriptor, status int, err error) {
		resp, err := a.requestResponse(ctx, http.MethodGet, repo(path), cred, http.Header{"Accept": {acceptIndex}})
		if err != nil {
			return nil, 0, errors.New(asking)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, resp.StatusCode, nil
		}
		body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, maxListingBytes)
		if err != nil {
			return nil, 0, errors.New("the registry's answer about what refers to this image could not be read")
		}
		var idx struct {
			Manifests []referrerDescriptor `json:"manifests"`
		}
		if err := json.Unmarshal(body, &idx); err != nil {
			return nil, 0, errors.New("the registry's answer about what refers to this image is malformed")
		}
		return idx.Manifests, http.StatusOK, nil
	}
	answered := func(status int) error {
		return fmt.Errorf("the registry answered %d when asked what refers to this image", status)
	}

	// With the API, each type is asked for on its own, so a long list of other
	// referrers (SBOMs, attestations) cannot push a signature off the first page.
	// A 404 for the first says the registry has no API, and the others are not
	// asked for.
	var out []referrerDescriptor
	for i, at := range artifactTypes {
		descriptors, status, err := list("referrers/" + digest + "?artifactType=" + url.QueryEscape(at))
		if err != nil {
			return nil, err
		}
		switch status {
		case http.StatusOK:
			out = append(out, descriptors...)
			continue
		case http.StatusNotFound:
			if i > 0 {
				continue
			}
		default:
			return nil, answered(status)
		}

		// No referrers API: the tag other clients keep the list under. Most images
		// have none, and a HEAD answers that without a pull, as it does for the
		// signature image.
		tag := "manifests/" + strings.Replace(digest, ":", "-", 1)
		head, err := a.requestResponse(ctx, http.MethodHead, repo(tag), cred, http.Header{"Accept": {acceptIndex}})
		if err != nil {
			return nil, errors.New(asking)
		}
		_ = head.Body.Close()
		switch head.StatusCode {
		case http.StatusOK:
		case http.StatusNotFound:
			return nil, nil
		default:
			return nil, answered(head.StatusCode)
		}
		descriptors, status, err = list(tag)
		if err != nil {
			return nil, err
		}
		switch status {
		case http.StatusOK:
			return descriptors, nil
		case http.StatusNotFound:
			return nil, nil
		}
		return nil, answered(status)
	}
	return out, nil
}

// referrerLayer reads the layer of a referrer manifest that want accepts, at most
// limit bytes: the signature a referrer carries. The manifest and the layer are
// held to their digests, and the manifest to the image it names as its subject.
// A nil answer means this referrer carries no such signature of this image.
func (a *Adapter) referrerLayer(ctx context.Context, repo func(string) registry.Artifact, manifestDigest, imageDigest string, cred *registry.Credential, want func(mediaType string) bool, limit int64) (mediaType string, raw []byte, err error) {
	body, err := a.readLimited(ctx, repo("manifests/"+manifestDigest), cred, maxManifestBytes)
	if err != nil {
		return "", nil, errors.New("the manifest of a signature attached to this image could not be fetched")
	}
	if sum := sha256.Sum256(body); "sha256:"+hex.EncodeToString(sum[:]) != manifestDigest {
		return "", nil, nil
	}
	var m struct {
		Subject struct {
			Digest string `json:"digest"`
		} `json:"subject"`
		Layers []struct {
			MediaType string `json:"mediaType"`
			Digest    string `json:"digest"`
			Size      int64  `json:"size"`
		} `json:"layers"`
	}
	if json.Unmarshal(body, &m) != nil || m.Subject.Digest != imageDigest {
		return "", nil, nil
	}
	for _, l := range m.Layers {
		if !want(l.MediaType) || !digestRef.MatchString(l.Digest) {
			continue
		}
		if l.Size > limit {
			return "", nil, nil
		}
		raw, err := a.readLimited(ctx, repo("blobs/"+l.Digest), cred, limit)
		if err != nil {
			return "", nil, errors.New("a signature attached to this image could not be fetched")
		}
		if sum := sha256.Sum256(raw); "sha256:"+hex.EncodeToString(sum[:]) != l.Digest {
			return "", nil, nil
		}
		return l.MediaType, raw, nil
	}
	return "", nil, nil
}

// classifyBundle says what kind of signature raw is: a DSSE envelope of an
// in-toto statement of the cosign signature type, with a certificate (keyless)
// or the hint of a key, or a keyless one of SLSA provenance. Any other bundle,
// an attestation of some other kind, SLSA provenance signed with a key or one
// that is not a statement, is ignored.
func classifyBundle(raw []byte) (bundleInfo, bool) {
	var doc struct {
		VerificationMaterial struct {
			Certificate          json.RawMessage `json:"certificate"`
			X509CertificateChain json.RawMessage `json:"x509CertificateChain"`
			PublicKey            json.RawMessage `json:"publicKey"`
		} `json:"verificationMaterial"`
		DSSE struct {
			Payload     string `json:"payload"`
			PayloadType string `json:"payloadType"`
		} `json:"dsseEnvelope"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.DSSE.PayloadType != "application/vnd.in-toto+json" {
		return bundleInfo{}, false
	}
	statement, err := base64.StdEncoding.DecodeString(doc.DSSE.Payload)
	if err != nil {
		return bundleInfo{}, false
	}
	var st struct {
		PredicateType string `json:"predicateType"`
		Subject       []struct {
			Digest map[string]string `json:"digest"`
		} `json:"subject"`
	}
	if json.Unmarshal(statement, &st) != nil {
		return bundleInfo{}, false
	}
	var subject string
	for _, s := range st.Subject {
		if h := s.Digest["sha256"]; h != "" {
			subject = "sha256:" + h
			break
		}
	}
	vm := doc.VerificationMaterial
	keyless := len(vm.Certificate) > 0 || len(vm.X509CertificateChain) > 0
	switch {
	case !keyless && len(vm.PublicKey) == 0:
		return bundleInfo{}, false
	case st.PredicateType == cosignSignPredicate:
	case keyless && (st.PredicateType == slsaV1Predicate || st.PredicateType == slsaV02Predicate):
	default:
		return bundleInfo{}, false
	}
	return bundleInfo{raw: raw, keyless: keyless, subject: subject, predicate: st.PredicateType}, true
}

// verifyBundlesKeyless judges the keyless bundles published for the manifest as
// its build attestation. NotApplicable means there are none.
func (a *Adapter) verifyBundlesKeyless(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeAttestation, State: registry.VerificationNotApplicable}
	l := a.bundleLookup(ctx, art, content)
	if l.err != nil {
		v.State, v.Reason = registry.VerificationUnverifiable, l.err.Error()
		return v
	}
	digest := strings.TrimPrefix(art.Path, "manifests/")
	sum, _ := hex.DecodeString(strings.TrimPrefix(digest, "sha256:"))
	var failed, unjudged bool
	for _, b := range l.bundles {
		if !b.keyless {
			continue
		}
		if b.subject != digest {
			failed = true // it is about another image
			continue
		}
		id, err := sigstoreverify.Verify(sigstoreverify.Input{Bundle: b.raw, Algorithm: "sha256", Digest: sum, ExtraTrustedRoot: sigstoreverify.ExtraTrustedRootFrom(ctx)})
		switch {
		case err == nil && id.PredicateType == b.predicate:
			v.State, v.KeyID, v.Provenance = registry.VerificationVerified, id.Label(), id.Provenance()
			a.noteChildren(ctx, art, digest, LineageAttestation, v.KeyID, content.Path)
			return v
		case err == nil:
			failed = true
		case errors.Is(err, sigstoreverify.ErrInvalid):
			failed = true
		default:
			unjudged = true
		}
	}
	switch {
	case failed:
		v.State, v.Reason = registry.VerificationInvalid, "the image's signature bundle does not verify"
	case unjudged:
		v.State, v.Reason = registry.VerificationUnverifiable, "the image's signature bundle could not be verified"
	}
	return v
}

// verifyBundlesKey judges the key-based bundles published for the manifest
// against keys, its registry signature. NotApplicable means there are none.
func (a *Adapter) verifyBundlesKey(ctx context.Context, art registry.Artifact, content registry.ContentFile, keys []signingkeys.Key) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeSignature, State: registry.VerificationNotApplicable}
	l := a.bundleLookup(ctx, art, content)
	if l.err != nil {
		v.State, v.Reason = registry.VerificationUnverifiable, l.err.Error()
		return v
	}
	pubs, from := signingkeys.CosignPublicKeys(keys)
	digest := strings.TrimPrefix(art.Path, "manifests/")
	sum, _ := hex.DecodeString(strings.TrimPrefix(digest, "sha256:"))
	var found, unregistered, namesOther bool
	for _, b := range l.bundles {
		if b.keyless {
			continue
		}
		found = true
		if b.subject != digest {
			namesOther = true // it is about another image
			continue
		}
		res, err := sigstoreverify.VerifyKeyed(b.raw, "sha256", sum, pubs)
		switch {
		case err == nil && res.PredicateType == cosignSignPredicate:
			v.State, v.KeyID = registry.VerificationVerified, from[res.Key].Fingerprint
			a.noteChildren(ctx, art, digest, LineageSignature, v.KeyID, content.Path)
			return v
		default:
			unregistered = true
		}
	}
	switch {
	case found && namesOther:
		v.State, v.Reason = registry.VerificationInvalid, "the image's key-based signature bundle is about another image"
	case found && unregistered:
		// A bundle names its key only by a hint, so one that no registered key
		// verifies was made by another key, or altered.
		v.State, v.Reason = registry.VerificationUnverifiable, "the image's key-based signature bundle is not by a key registered on this mirror"
	}
	return v
}
