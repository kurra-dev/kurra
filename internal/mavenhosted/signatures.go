package mavenhosted

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const (
	signatureSuffix = ".asc"
	sigstoreSuffix  = ".sigstore.json"
)

// attestedName is the subject name an attestation of the file at layoutPath
// must give: its file name, so a bundle for one coordinate can't vouch for
// another. A timestamped snapshot build's name is given as the -SNAPSHOT
// name the build produced before the deploy stamped it.
func attestedName(layoutPath string) string {
	name := path.Base(layoutPath)
	p, err := mavenpackage.ParsePath(layoutPath)
	if err != nil || !p.Snapshot || p.BuildTimestamp == "" {
		return name
	}
	stamp := fmt.Sprintf("-%s-%d", p.BuildTimestamp, p.BuildNumber)
	return strings.Replace(name, stamp, "-SNAPSHOT", 1)
}

// activeKeys returns the registry's registered signing keys that are not
// revoked. A registry with none stores signatures without verifying them.
func (e *Handler) activeKeys(ctx context.Context, reg registries.Registry) ([]signingkeys.Key, error) {
	if e.SigningKeys == nil {
		return nil, nil
	}
	all, err := e.SigningKeys.List(ctx, reg.TenantID, reg.ID)
	if err != nil {
		return nil, err
	}
	var keys []signingkeys.Key
	for _, k := range all {
		if k.RevokedAt == nil {
			keys = append(keys, k)
		}
	}
	return keys, nil
}

// blobReader opens the stored bytes of a complete file.
func (e *Handler) blobReader(ctx context.Context, principal auth.Principal, reg registries.Registry, groupID, artifactID, version string, f mavenpackage.File) (io.ReadCloser, error) {
	return e.Gateway.GetDirect(ctx, principal, blobArtifact(reg, groupID, artifactID, version, f.Path, f.ContentDigest))
}

// readSignature reads a stored signature file, which is small.
func (e *Handler) readSignature(ctx context.Context, principal auth.Principal, reg registries.Registry, groupID, artifactID, version string, f mavenpackage.File) ([]byte, error) {
	rc, err := e.blobReader(ctx, principal, reg, groupID, artifactID, version, f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(io.LimitReader(rc, maxSidecarBytes))
}

// verifyReader checks sig over the data read from open against keys. It
// returns the fingerprint of the key that made the signature and an empty
// failure when it verifies, else the reason it does not.
func verifyReader(keys []signingkeys.Key, data io.Reader, sig []byte) (signer, failure string) {
	v, err := signingkeys.VerifyDetachedReader(keys, data, sig)
	switch {
	case err == nil:
		return v.SignerFingerprint, ""
	case errors.Is(err, signingkeys.ErrUnknownSign):
		return "", "it was not made by a key registered on this registry"
	}
	return "", err.Error()
}

const noKeysReason = "no signing key is registered on this registry to verify it against"

// contentVerdict is what a content file's signature pair says about it, kept
// as the record package detail shows. digest is the content file's, which
// names its stored blob.
type contentVerdict struct {
	digest        string
	state         signature.State
	keyID, reason string
}

// recordVerdict keeps v against the content file's blob. Nil is no verdict.
func (e *Handler) recordVerdict(ctx context.Context, reg registries.Registry, v *contentVerdict) {
	if v == nil {
		return
	}
	e.Gateway.RecordHostedVerification(ctx, reg.TenantID, mavenpackage.BlobKey(reg.ID, v.digest), v.state, v.keyID, v.reason)
}

// pairCheck is the outcome of verifying a deployed file against its
// counterpart (a content file against its .asc, or the reverse).
type pairCheck struct {
	// state is the signature state to store when the deployed file is a
	// signature: valid, invalid, or unverified when there was nothing to
	// verify against.
	state string
	// verifiedDigest is the content digest state was judged against, when
	// the deployed file is a signature.
	verifiedDigest string
	// sigPath, sigDigest and sigState are the verdict on the stored
	// signature when the deployed file is the content it signs; sigDigest
	// is the digest of the signature bytes that were verified.
	sigPath   string
	sigDigest string
	sigState  string
	// failure is why the pair does not verify, empty if it does or was not
	// checked.
	failure string
	// counterpartReady says the counterpart's version is ready, so nothing
	// about the pair can still change.
	counterpartReady bool
	// verdict is what the pair says about its content file; nil when the
	// deployed file is a signature whose content has not arrived.
	verdict *contentVerdict
}

// verifyAtPut verifies the file being deployed against the counterpart that is
// already deployed, if there is one and the registry has keys. The result is
// stored with the file. A failure only refuses the deploy when the version is
// already ready; in a staged version the other file may still be replaced, so
// the pair is judged when the version is committed.
func (e *Handler) verifyAtPut(ctx context.Context, principal auth.Principal, reg registries.Registry, p mavenpackage.Path, sp *spooled) (pairCheck, error) {
	res := pairCheck{state: mavenpackage.SigUnverified}
	keys, err := e.activeKeys(ctx, reg)
	if err != nil {
		return res, err
	}

	switch p.FileKind {
	case mavenpackage.KindSignature:
		contentPath := strings.TrimSuffix(p.FilePath, signatureSuffix)
		v, content, err := e.Store.GetFile(ctx, reg.TenantID, reg.ID, p.GroupID, p.ArtifactID, p.Version, contentPath)
		if errors.Is(err, mavenpackage.ErrNotFound) || (err == nil && content.State != mavenpackage.FileStateComplete) {
			return res, nil
		}
		if err != nil {
			return res, err
		}
		res.verdict = &contentVerdict{digest: content.ContentDigest, state: signature.StateUnverifiable, reason: noKeysReason}
		if len(keys) == 0 {
			return res, nil
		}
		sig, err := sp.bytes(maxSidecarBytes)
		if err != nil {
			return res, err
		}
		rc, err := e.blobReader(ctx, principal, reg, p.GroupID, p.ArtifactID, p.Version, content)
		if err != nil {
			return res, err
		}
		defer func() { _ = rc.Close() }()
		res.counterpartReady = v.State == mavenpackage.StateReady
		res.verifiedDigest = content.ContentDigest
		signer, failure := verifyReader(keys, rc, sig)
		if failure != "" {
			res.state, res.failure = mavenpackage.SigInvalid, fmt.Sprintf("%s does not verify against %s: %s", p.FilePath, contentPath, failure)
			res.verdict.state, res.verdict.reason = signature.StateInvalid, failure
			return res, nil
		}
		res.state = mavenpackage.SigValid
		res.verdict.state, res.verdict.keyID, res.verdict.reason = signature.StateVerified, signer, ""

	case mavenpackage.KindContent:
		res.verdict = &contentVerdict{digest: sp.sha256, state: signature.StateUnsigned, reason: "no signature file (.asc) was deployed for it"}
		v, sigFile, err := e.Store.GetFile(ctx, reg.TenantID, reg.ID, p.GroupID, p.ArtifactID, p.Version, p.FilePath+signatureSuffix)
		if errors.Is(err, mavenpackage.ErrNotFound) || (err == nil && sigFile.State != mavenpackage.FileStateComplete) {
			return res, nil
		}
		if err != nil {
			return res, err
		}
		res.verdict.state, res.verdict.reason = signature.StateUnverifiable, noKeysReason
		if len(keys) == 0 {
			return res, nil
		}
		sig, err := e.readSignature(ctx, principal, reg, p.GroupID, p.ArtifactID, p.Version, sigFile)
		if err != nil {
			return res, err
		}
		data, err := sp.reader()
		if err != nil {
			return res, err
		}
		res.sigPath, res.sigDigest = sigFile.Path, sigFile.ContentDigest
		res.counterpartReady = v.State == mavenpackage.StateReady
		signer, failure := verifyReader(keys, data, sig)
		if failure != "" {
			res.sigState, res.failure = mavenpackage.SigInvalid, fmt.Sprintf("%s does not verify against %s: %s", sigFile.Path, p.FilePath, failure)
			res.verdict.state, res.verdict.reason = signature.StateInvalid, failure
			return res, nil
		}
		res.sigState = mavenpackage.SigValid
		res.verdict.state, res.verdict.keyID, res.verdict.reason = signature.StateVerified, signer, ""
	}
	return res, nil
}

// reverify re-checks the signatures and, when the registry requires valid
// provenance, the Sigstore bundles of a version that are not known to be
// valid, now that every file of it has been deployed. A deploy's files arrive
// in any order, and a rebuilt file replaces an earlier one, so the state
// stored when each file arrived can be stale; a version is judged on this.
func (e *Handler) reverify(ctx context.Context, principal auth.Principal, reg registries.Registry, groupID, artifactID, version string) error {
	if err := e.reverifySignatures(ctx, principal, reg, groupID, artifactID, version); err != nil {
		return err
	}
	return e.reverifyBundles(ctx, principal, reg, groupID, artifactID, version)
}

// reverifyBundles verifies the Sigstore bundle of every file of a version
// against the file's current bytes, for a registry that requires valid
// provenance. Bundles are not judged as they arrive, since either file of a
// pair may land first or be replaced: the result is kept with the bundle, and
// promotionCheck refuses a version whose bundles are not all valid.
func (e *Handler) reverifyBundles(ctx context.Context, principal auth.Principal, reg registries.Registry, groupID, artifactID, version string) error {
	if registries.AttestationPolicy(reg.Settings) != registries.AttestationsRequireValid || e.Provenance == nil {
		return nil
	}
	files, err := e.Store.ListFiles(ctx, reg.TenantID, reg.ID, groupID, artifactID, version)
	if errors.Is(err, mavenpackage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	byPath := map[string]mavenpackage.File{}
	for _, f := range files {
		byPath[f.Path] = f
	}
	name := groupID + ":" + artifactID
	for _, bundle := range files {
		if bundle.Kind != mavenpackage.KindSigstore || bundle.State != mavenpackage.FileStateComplete {
			continue
		}
		content, ok := byPath[strings.TrimSuffix(bundle.Path, sigstoreSuffix)]
		if !ok || content.State != mavenpackage.FileStateComplete {
			continue
		}
		if bundle.SigState == mavenpackage.SigValid && bundle.SigCurrent(content) {
			continue
		}
		evidence, err := e.readSignature(ctx, principal, reg, groupID, artifactID, version, bundle)
		if err != nil {
			return err
		}
		verified, err := e.Provenance.IngestProvenance(ctx, reg.TenantID, mavenPublishedEcosystem, name, "sha256:"+content.ContentDigest, attestedName(content.Path), evidence, registries.AttestationPublishers(reg.Settings))
		if err != nil {
			return err
		}
		state := mavenpackage.SigInvalid
		if verified {
			state = mavenpackage.SigValid
		}
		if err := e.Store.SetSignatureState(ctx, reg.TenantID, reg.ID, bundle.ID, state, content.ContentDigest); err != nil {
			return err
		}
	}
	return nil
}

func (e *Handler) reverifySignatures(ctx context.Context, principal auth.Principal, reg registries.Registry, groupID, artifactID, version string) error {
	keys, err := e.activeKeys(ctx, reg)
	if err != nil || len(keys) == 0 {
		return err
	}
	files, err := e.Store.ListFiles(ctx, reg.TenantID, reg.ID, groupID, artifactID, version)
	if errors.Is(err, mavenpackage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	byPath := map[string]mavenpackage.File{}
	for _, f := range files {
		byPath[f.Path] = f
	}
	for _, sig := range files {
		if sig.Kind != mavenpackage.KindSignature {
			continue
		}
		content, ok := byPath[strings.TrimSuffix(sig.Path, signatureSuffix)]
		// A file still being written has no bytes to verify yet; its
		// claim records the verdict, and its completion promotes.
		if !ok || content.State != mavenpackage.FileStateComplete {
			continue
		}
		if sig.SigState == mavenpackage.SigValid && sig.SigCurrent(content) {
			continue
		}
		sigBytes, err := e.readSignature(ctx, principal, reg, groupID, artifactID, version, sig)
		if err != nil {
			return err
		}
		rc, err := e.blobReader(ctx, principal, reg, groupID, artifactID, version, content)
		if err != nil {
			return err
		}
		state := mavenpackage.SigValid
		verdict := &contentVerdict{digest: content.ContentDigest, state: signature.StateVerified}
		signer, failure := verifyReader(keys, rc, sigBytes)
		if failure != "" {
			state = mavenpackage.SigInvalid
			verdict.state, verdict.reason = signature.StateInvalid, failure
		} else {
			verdict.keyID = signer
		}
		_ = rc.Close()
		e.recordVerdict(ctx, reg, verdict)
		if state != sig.SigState || !sig.SigCurrent(content) {
			if err := e.Store.SetSignatureState(ctx, reg.TenantID, reg.ID, sig.ID, state, content.ContentDigest); err != nil {
				return err
			}
		}
	}
	return nil
}

// promotionCheck is what a version must satisfy to become ready: no signature
// that fails to verify and, when the registry requires signatures, a valid
// .asc for every file that is not itself a signature, checksum or bundle.
// When the registry requires valid provenance, every such file also needs a
// Sigstore bundle that verifies.
func promotionCheck(reg registries.Registry) mavenpackage.PromotionCheck {
	signatures := signaturePromotionCheck(registries.MavenSignaturePolicy(reg.Settings) == registries.SignaturePolicyRequire)
	if registries.AttestationPolicy(reg.Settings) != registries.AttestationsRequireValid {
		return signatures
	}
	return func(v mavenpackage.Version, files []mavenpackage.File) error {
		if err := signatures(v, files); err != nil {
			return err
		}
		return bundlePromotionCheck(files)
	}
}

// bundlePromotionCheck refuses a version in which a content file has no
// Sigstore bundle, or one that was not verified against the file's bytes as
// they are now. reverifyBundles has judged every bundle before a commit.
func bundlePromotionCheck(files []mavenpackage.File) error {
	bundles := map[string]mavenpackage.File{}
	for _, f := range files {
		if f.Kind == mavenpackage.KindSigstore {
			bundles[strings.TrimSuffix(f.Path, sigstoreSuffix)] = f
		}
	}
	for _, f := range files {
		if f.Kind != mavenpackage.KindContent {
			continue
		}
		bundle, ok := bundles[f.Path]
		switch {
		case !ok:
			return &mavenpackage.PromotionError{Reason: "this registry requires verified provenance: " + f.Path + sigstoreSuffix + " is missing"}
		case bundle.SigState == mavenpackage.SigInvalid && bundle.SigCurrent(f):
			return &mavenpackage.PromotionError{Reason: "this registry requires verified provenance: " + bundle.Path + " does not verify against " + f.Path + ", or its signer is not a publisher this registry allows"}
		case bundle.SigState != mavenpackage.SigValid || !bundle.SigCurrent(f):
			return &mavenpackage.PromotionError{Reason: "this registry requires verified provenance: " + bundle.Path + " has not been verified against " + f.Path}
		}
	}
	return nil
}

func signaturePromotionCheck(require bool) mavenpackage.PromotionCheck {
	return func(_ mavenpackage.Version, files []mavenpackage.File) error {
		contents := map[string]mavenpackage.File{}
		for _, f := range files {
			if f.Kind == mavenpackage.KindContent {
				contents[f.Path] = f
			}
		}
		sigs := map[string]mavenpackage.File{}
		for _, f := range files {
			if f.Kind != mavenpackage.KindSignature {
				continue
			}
			content, covers := contents[strings.TrimSuffix(f.Path, signatureSuffix)]
			// A verdict reached about other bytes than the ones stored is
			// not a verdict on them. Refused rather than guessed at: the
			// next commit verifies the pair again.
			stale := covers && f.SigState != mavenpackage.SigUnverified && !f.SigCurrent(content)
			switch {
			case f.SigState == mavenpackage.SigInvalid && !stale:
				return &mavenpackage.PromotionError{Reason: f.Path + " does not verify against the signing keys registered on this registry"}
			case stale && (f.SigState == mavenpackage.SigInvalid || require):
				return &mavenpackage.PromotionError{Reason: f.Path + " was verified against an earlier version of " + content.Path + " and must be verified again"}
			}
			sigs[strings.TrimSuffix(f.Path, signatureSuffix)] = f
		}
		if !require {
			return nil
		}
		for _, f := range files {
			if f.Kind != mavenpackage.KindContent {
				continue
			}
			sig, ok := sigs[f.Path]
			switch {
			case !ok:
				return &mavenpackage.PromotionError{Reason: "this registry requires signatures: " + f.Path + signatureSuffix + " is missing"}
			case sig.SigState != mavenpackage.SigValid || !sig.SigCurrent(f):
				return &mavenpackage.PromotionError{Reason: "this registry requires signatures: " + sig.Path + " has not been verified against a registered signing key"}
			}
		}
		return nil
	}
}
