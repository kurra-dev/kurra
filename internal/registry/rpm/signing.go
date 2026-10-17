package rpm

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rpmheader"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// An rpm carries its own OpenPGP signature in its header, made by the key of
// whoever built or published it. A repository has no list of those keys, so
// the tenant registers the ones they trust on the mirror (signingkeys), and a
// package is verified against them. A mirror with no keys registered cannot be
// verified, which is not the same as having nothing to verify.

var _ registry.ContentVerifier = (*Adapter)(nil)

// VerifiesContent implements registry.ContentVerifier: the packages carry a
// signature. repomd.xml is relayed for the client and gets no record of its own;
// a package is judged against it too (see judgeIndex).
func (a *Adapter) VerifiesContent(art registry.Artifact) bool {
	return strings.HasSuffix(strings.ToLower(art.Path), ".rpm")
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
	keys := signingkeys.Active(all, signingkeys.KeyTypeOpenPGP)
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
	pkg, err := rpmheader.Parse(f, st.Size())
	if err != nil {
		return fail(registry.VerificationInvalid, "the file is not a valid rpm package")
	}
	if len(pkg.Signatures) == 0 {
		return a.withIndex(ctx, art, content, keys, fail(registry.VerificationUnsigned, "the package is not signed"), true)
	}

	signedBy, err := rpmheader.VerifyWithKeys(keys, f, st.Size(), pkg)
	switch {
	case errors.Is(err, signingkeys.ErrUnknownSign):
		return a.withIndex(ctx, art, content, keys,
			fail(registry.VerificationUnverifiable, "the package is signed by a key that is not registered on this mirror"), true)
	case err != nil:
		return fail(registry.VerificationInvalid, err.Error())
	}
	v.State, v.KeyID = registry.VerificationVerified, signedBy
	return a.withIndex(ctx, art, content, keys, v, true)
}
