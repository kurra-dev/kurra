package mavenhosted

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const signatureSuffix = ".asc"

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

// verifyReader checks sig over the data read from open against keys, and
// returns "" when it verifies or the reason it does not.
func verifyReader(keys []signingkeys.Key, data io.Reader, sig []byte) string {
	_, err := signingkeys.VerifyDetachedReader(keys, data, sig)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, signingkeys.ErrUnknownSign):
		return "it was not made by a key registered on this registry"
	}
	return err.Error()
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
}

// verifyAtPut verifies the file being deployed against the counterpart that is
// already deployed, if there is one and the registry has keys. The result is
// stored with the file. A failure only refuses the deploy when the version is
// already ready; in a staged version the other file may still be replaced, so
// the pair is judged when the version is committed.
func (e *Handler) verifyAtPut(ctx context.Context, principal auth.Principal, reg registries.Registry, p mavenpackage.Path, sp *spooled) (pairCheck, error) {
	res := pairCheck{state: mavenpackage.SigUnverified}
	keys, err := e.activeKeys(ctx, reg)
	if err != nil || len(keys) == 0 {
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
		if failure := verifyReader(keys, rc, sig); failure != "" {
			res.state, res.failure = mavenpackage.SigInvalid, fmt.Sprintf("%s does not verify against %s: %s", p.FilePath, contentPath, failure)
			return res, nil
		}
		res.state = mavenpackage.SigValid

	case mavenpackage.KindContent:
		v, sigFile, err := e.Store.GetFile(ctx, reg.TenantID, reg.ID, p.GroupID, p.ArtifactID, p.Version, p.FilePath+signatureSuffix)
		if errors.Is(err, mavenpackage.ErrNotFound) || (err == nil && sigFile.State != mavenpackage.FileStateComplete) {
			return res, nil
		}
		if err != nil {
			return res, err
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
		if failure := verifyReader(keys, data, sig); failure != "" {
			res.sigState, res.failure = mavenpackage.SigInvalid, fmt.Sprintf("%s does not verify against %s: %s", sigFile.Path, p.FilePath, failure)
			return res, nil
		}
		res.sigState = mavenpackage.SigValid
	}
	return res, nil
}

// reverify re-checks the signatures of a version that are not known to be
// valid, now that every file of it has been deployed. A deploy's files arrive
// in any order, and a rebuilt file replaces an earlier one, so the state
// stored when each file arrived can be stale; a version is judged on this.
func (e *Handler) reverify(ctx context.Context, principal auth.Principal, reg registries.Registry, groupID, artifactID, version string) error {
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
		if verifyReader(keys, rc, sigBytes) != "" {
			state = mavenpackage.SigInvalid
		}
		_ = rc.Close()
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
func promotionCheck(reg registries.Registry) mavenpackage.PromotionCheck {
	require := registries.MavenSignaturePolicy(reg.Settings) == registries.SignaturePolicyRequire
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
