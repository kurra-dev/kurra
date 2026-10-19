package rubygems

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/sigstoreverify"
)

// A gem published from CI with trusted publishing carries Sigstore
// attestations, which rubygems.org serves as ready-made Sigstore bundles. Only
// the public source is asked: a private source's gem names are not sent to a
// third party, and a source that is not rubygems.org has nothing to compare
// with.

// attestationHost is the one source whose attestations kurra checks.
const attestationHost = "rubygems.org"

// maxAttestationBytes bounds a downloaded attestation list.
const maxAttestationBytes = 4 << 20

var _ registry.ContentVerifier = (*Adapter)(nil)

func (a *Adapter) publicSource() bool {
	u, err := url.Parse(a.Upstream)
	return err == nil && strings.EqualFold(u.Hostname(), attestationHost)
}

// VerifiesContent implements registry.ContentVerifier for the .gem files of
// the public source.
func (a *Adapter) VerifiesContent(art registry.Artifact) bool {
	return a.publicSource() && strings.HasSuffix(strings.ToLower(art.Path), ".gem")
}

// VerificationScheme implements registry.ContentVerifier.
func (a *Adapter) VerificationScheme() string { return registry.SchemeAttestation }

// VerifyContent implements registry.ContentVerifier.
func (a *Adapter) VerifyContent(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeAttestation}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}
	if !a.publicSource() {
		return fail(registry.VerificationNotApplicable, "")
	}

	filename := art.Path[strings.LastIndex(art.Path, "/")+1:]
	fullName := strings.TrimSuffix(filename, ".gem")
	if !ValidFilename(filename) || fullName == "" {
		return fail(registry.VerificationUnverifiable, "the gem's name could not be read from its file name")
	}
	digest, err := sigstoreverify.FileSHA256(content.Path)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the file could not be read to check it")
	}

	bundles, err := a.fetchAttestations(ctx, fullName)
	switch {
	case err != nil:
		return fail(registry.VerificationUnverifiable, "the source's attestations for this gem could not be fetched")
	case len(bundles) == 0:
		return fail(registry.VerificationUnsigned, "the publisher attached no attestation to this gem")
	}

	for _, b := range bundles {
		// rubygems.org signs the gem's bytes with a bare message signature,
		// which carries no subject, so this stays a digest check for those; the
		// expected subject binds only a gem that ships an in-toto statement.
		id, err := sigstoreverify.Verify(sigstoreverify.Input{Bundle: b, Algorithm: "sha256", Digest: digest, ExpectedSubject: filename, ExtraTrustedRoot: sigstoreverify.ExtraTrustedRootFrom(ctx)})
		if err != nil {
			if !errors.Is(err, sigstoreverify.ErrInvalid) {
				return fail(registry.VerificationUnverifiable, "attestations could not be verified")
			}
			continue
		}
		v.State, v.KeyID, v.Provenance = registry.VerificationVerified, id.Label(), id.Provenance()
		return v
	}
	return fail(registry.VerificationInvalid, "the gem's attestation does not verify for these bytes")
}

// fetchAttestations gets the Sigstore bundles published for one gem version;
// none is an empty list.
func (a *Adapter) fetchAttestations(ctx context.Context, fullName string) ([]json.RawMessage, error) {
	u := fmt.Sprintf("%s/api/v1/attestations/%s.json", a.Upstream, url.PathEscape(fullName))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, nil
	default:
		return nil, fmt.Errorf("rubygems: attestations API answered %d", resp.StatusCode)
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, maxAttestationBytes)
	if err != nil {
		return nil, err
	}
	var bundles []json.RawMessage
	if err := json.Unmarshal(body, &bundles); err != nil {
		return nil, err
	}
	return bundles, nil
}
