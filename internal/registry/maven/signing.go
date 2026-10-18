package maven

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// A Maven repository publishes a detached OpenPGP signature beside each file
// (<file>.asc). It lists no keys, so the tenant registers the ones they trust
// on the mirror (signingkeys) and a file is verified against them. Maven
// Central requires signatures, a private repository usually has none, which is
// recorded as unsigned rather than treated as a failure.

// maxSignatureBytes bounds a downloaded .asc; real ones are under a kilobyte.
const maxSignatureBytes = 64 << 10

var _ registry.ContentVerifier = (*Adapter)(nil)

// VerifiesContent implements registry.ContentVerifier: every artifact file
// except the signatures, checksums and metadata that accompany them.
func (a *Adapter) VerifiesContent(art registry.Artifact) bool {
	p := strings.ToLower(art.Path)
	if p == "" || strings.HasSuffix(p, "/") {
		return false
	}
	for _, suffix := range []string{".asc", ".sig", ".sha1", ".sha256", ".sha512", ".md5", ".sigstore", ".json"} {
		if strings.HasSuffix(p, suffix) {
			return false
		}
	}
	return !strings.HasSuffix(p, "maven-metadata.xml") && !strings.Contains(p, "/maven-metadata-")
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
		return fail(registry.VerificationUnverifiable, "no signing keys are registered on this mirror, so its files cannot be checked")
	}

	var cred *registry.Credential
	if content.Credential != nil {
		if cred, err = content.Credential(ctx); err != nil {
			return fail(registry.VerificationUnverifiable, "the upstream credential could not be used to fetch the signature")
		}
	}
	sig, found, err := a.fetchSignature(ctx, art, cred)
	switch {
	case err != nil:
		return fail(registry.VerificationUnverifiable, "the upstream's signature for this file could not be fetched")
	case !found:
		return fail(registry.VerificationUnsigned, "the upstream publishes no signature for this file")
	}

	f, err := os.Open(content.Path)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the file could not be read to check it")
	}
	defer func() { _ = f.Close() }()

	verified, err := signingkeys.VerifyDetachedReader(keys, f, sig)
	switch {
	case errors.Is(err, signingkeys.ErrUnknownSign):
		return fail(registry.VerificationUnverifiable, "the file is signed by a key that is not registered on this mirror")
	case err != nil:
		return fail(registry.VerificationInvalid, "the file does not match its signature")
	}
	v.State, v.KeyID = registry.VerificationVerified, verified.SignerFingerprint
	return v
}

// fetchSignature gets art's .asc. found is false when the upstream has none.
func (a *Adapter) fetchSignature(ctx context.Context, art registry.Artifact, cred *registry.Credential) (sig []byte, found bool, err error) {
	return a.fetchSidecar(ctx, art, ".asc", maxSignatureBytes, cred)
}

// fetchSidecar gets the file published beside art with suffix, at most limit
// bytes. found is false when the upstream has none.
func (a *Adapter) fetchSidecar(ctx context.Context, art registry.Artifact, suffix string, limit int64, cred *registry.Credential) (sig []byte, found bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.upstreamURL(art.Path+suffix), nil)
	if err != nil {
		return nil, false, err
	}
	if cred != nil {
		registry.ApplyCredential(req, *cred)
	}
	resp, err := a.clientFor(cred).Do(req)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, false, nil
	default:
		return nil, false, registry.NewErrUpstreamStatus(art, resp)
	}
	sig, err = registry.ReadAllBounded(resp.Body, resp.ContentLength, limit)
	if err != nil {
		return nil, false, err
	}
	return sig, true, nil
}
