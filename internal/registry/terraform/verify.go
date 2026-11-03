package terraform

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"

	"context"

	"github.com/kurra-dev/kurra/internal/registry"
)

var (
	_ registry.ContentVerifier = (*Adapter)(nil)
	_ registry.ClientVerifier  = (*Adapter)(nil)
)

// ClientVerifies implements registry.ClientVerifier: terraform checks a
// provider archive against the hashes its version's SHA256SUMS, and the
// dependency lock file, give for it.
func (a *Adapter) ClientVerifies(art registry.Artifact) bool {
	return a.VerifiesContent(art)
}

// VerifiesContent implements registry.ContentVerifier: a provider archive is
// judged against its version's signed SHA256SUMS. A module archive is not: the
// module protocol publishes nothing to check one against.
func (a *Adapter) VerifiesContent(art registry.Artifact) bool {
	_, _, ok := ParseProviderName(art.Name)
	return ok && art.Platform != "" && isArchiveURL(art.Path)
}

// VerificationScheme implements registry.ContentVerifier.
func (a *Adapter) VerificationScheme() string { return registry.SchemeSignature }

// VerifyContent implements registry.ContentVerifier. The archive's SHA-256 is
// compared with the entry for it in the version's SHA256SUMS file, whose
// detached signature is checked against HashiCorp's pinned key for the
// hashicorp namespace and against the key the registry's own download metadata
// embeds for any other (see this package's attestation.go for the trust model).
//
// Fetch makes the same check before it returns any bytes, so an archive that
// reached storage was verified when it was fetched; this records it with the
// file, so the registry signature policy can see it, and checks a file that
// was cached before the record existed. The version's verified SHA256SUMS is
// reused, so a second read is a hash of the file.
func (a *Adapter) VerifyContent(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeSignature}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}
	namespace, typ, ok := ParseProviderName(art.Name)
	if !ok || art.Platform == "" {
		return fail(registry.VerificationNotApplicable, "")
	}

	var cred *registry.Credential
	if content.Credential != nil {
		var err error
		if cred, err = content.Credential(ctx); err != nil {
			return fail(registry.VerificationUnverifiable, "the upstream credential could not be used to fetch the checksums")
		}
	}
	_, expected, key, err := a.verifyProviderArchive(ctx, namespace, typ, art.Version, art.Platform, cred)
	switch {
	case errors.Is(err, errNoSigningKeys):
		return fail(registry.VerificationUnsigned, "the registry publishes no signing key for this provider")
	case errors.Is(err, errBadSignature):
		return fail(registry.VerificationInvalid, "the signature on the provider's SHA256SUMS does not verify")
	case errors.Is(err, errNotListed):
		return fail(registry.VerificationInvalid, "the provider's signed SHA256SUMS does not list this archive")
	case err != nil:
		return fail(registry.VerificationUnverifiable, "the provider's SHA256SUMS and signature could not be fetched")
	}

	f, err := os.Open(content.Path)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the file could not be read to check it")
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fail(registry.VerificationUnverifiable, "the file could not be read to check it")
	}
	if hex.EncodeToString(h.Sum(nil)) != expected {
		return fail(registry.VerificationInvalid, "the archive does not match its signed SHA256SUMS")
	}
	v.State, v.KeyID = registry.VerificationVerified, key.Fingerprint
	return v
}
