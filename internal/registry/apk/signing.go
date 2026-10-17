package apk

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// An Alpine package carries an RSA signature over its control segment, and the
// control segment states the SHA-256 of the data segment. So a signature
// vouches for the files only if the data segment is also checked against that
// hash: without it, the control segment could be genuine around any contents.
// A repository publishes no list of the keys that sign its packages, so the
// tenant registers the ones they trust on the mirror (signingkeys).

var _ registry.ContentVerifier = (*Adapter)(nil)

// VerifiesContent implements registry.ContentVerifier: the packages carry a
// signature. The signed index is relayed for the client and gets no record of
// its own; a package is judged against it too (see judgeIndex).
func (a *Adapter) VerifiesContent(art registry.Artifact) bool {
	return strings.HasSuffix(strings.ToLower(art.Path), ".apk")
}

// VerificationScheme implements registry.ContentVerifier.
func (a *Adapter) VerificationScheme() string { return registry.SchemeSignature }

// VerifyContent implements registry.ContentVerifier.
func (a *Adapter) VerifyContent(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeSignature}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}

	if a.Keys == nil {
		return fail(registry.VerificationNotApplicable, "")
	}
	all, err := a.Keys(ctx)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the mirror's signing keys could not be read")
	}
	keys := signingkeys.Active(all, signingkeys.KeyTypeRSA)
	if len(keys) == 0 {
		return fail(registry.VerificationUnverifiable, "no signing keys are registered on this mirror, so its packages cannot be checked")
	}

	f, err := os.Open(content.Path)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the package could not be read to check it")
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the package could not be read to check it")
	}
	pkg, err := apkfile.Parse(f)
	if err != nil {
		return fail(registry.VerificationInvalid, "the file is not a valid apk package")
	}
	sig := pkg.Signature
	if sig == nil {
		return fail(registry.VerificationUnsigned, "the package is not signed")
	}

	// The key the signature names is tried first; any other registered key is
	// tried too, as a tenant may have labelled it differently.
	named := signingkeys.RSAKeysNamed(keys, sig.KeyName)
	cands := named
	if len(cands) == 0 {
		cands = keys
	}
	verified, err := signingkeys.VerifyRSA(cands, pkg.SignedBytes(), sig.Sig, sig.Algo.Hash())
	switch {
	case errors.Is(err, signingkeys.ErrBadSig) && len(named) == 0:
		// Signed by a key we were not given, not a signature we proved wrong.
		return fail(registry.VerificationUnverifiable, "the package is signed by a key that is not registered on this mirror")
	case err != nil:
		return fail(registry.VerificationInvalid, "the package signature does not verify against the mirror's signing keys")
	}

	// The signature covers the control segment; the data segment is covered only
	// through the hash the control segment states.
	if pkg.Info.DataHash == "" {
		return fail(registry.VerificationUnverifiable, "the signed control segment states no hash for the package's files")
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(f, pkg.ControlEnd, st.Size()-pkg.ControlEnd)); err != nil {
		return fail(registry.VerificationUnverifiable, "the package could not be read to check it")
	}
	if !bytes.Equal(h.Sum(nil), mustHex(pkg.Info.DataHash)) {
		return fail(registry.VerificationInvalid, "the package's files differ from the hash its signature covers")
	}

	// A signed package can still be one the repository does not list: an older
	// or foreign build under a name the repository serves.
	if outcome, reason := a.judgeIndex(ctx, art, content, keys, pkg); outcome == indexRefutes {
		return fail(registry.VerificationInvalid, reason)
	}

	v.State, v.KeyID = registry.VerificationVerified, sig.KeyName
	if v.KeyID == "" {
		v.KeyID = verified.Key.Fingerprint
	}
	return v
}

func mustHex(s string) []byte {
	b, _ := hex.DecodeString(s)
	return b
}
