package npm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/sigstoreverify"
)

// A package published from CI with provenance carries a Sigstore-signed SLSA
// statement of the workflow that built the exact tarball. The registry serves
// it from its attestations API beside the publish attestation, which the
// registry itself signs with its own key rather than Sigstore and so is not
// checked here. Only the public registry is asked: a private registry's
// package names are not sent to a third party.

// provenancePredicate prefixes the SLSA provenance statements this verifies.
const provenancePredicate = "https://slsa.dev/provenance/"

// maxAttestationBytes bounds a downloaded attestation list.
const maxAttestationBytes = 4 << 20

var _ registry.AttestationVerifier = (*Adapter)(nil)

// HasAttestations implements registry.AttestationVerifier for the tarballs of
// the public registry.
func (a *Adapter) HasAttestations(art registry.Artifact) bool {
	if !IsPublicUpstream(a.Upstream) {
		return false
	}
	_, ok := fileversion.NPM(art.Name, art.Path)
	return ok
}

// VerifyAttestation implements registry.AttestationVerifier.
func (a *Adapter) VerifyAttestation(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeAttestation}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}
	if !IsPublicUpstream(a.Upstream) {
		return fail(registry.VerificationNotApplicable, "")
	}
	version, ok := fileversion.NPM(art.Name, art.Path)
	if !ok {
		return fail(registry.VerificationUnverifiable, "the package's version could not be read from its file name")
	}
	digest, err := sigstoreverify.FileSHA512(content.Path)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the file could not be read to check it")
	}

	bundles, err := a.fetchProvenance(ctx, art.Name, version)
	switch {
	case err != nil:
		return fail(registry.VerificationUnverifiable, "the registry's attestations for this version could not be fetched")
	case len(bundles) == 0:
		return fail(registry.VerificationUnsigned, "the publisher attached no build provenance to this version")
	}

	// The provenance must name the package and version being served. The npm
	// purl keeps a scope's "@" unescaped; the verifier unescapes the statement
	// side, so a "%40scope" subject still matches.
	subject := "pkg:npm/" + art.Name + "@" + version
	for _, b := range bundles {
		id, err := sigstoreverify.Verify(sigstoreverify.Input{Bundle: b, Algorithm: "sha512", Digest: digest, ExpectedSubject: subject, ExtraTrustedRoot: sigstoreverify.ExtraTrustedRootFrom(ctx)})
		if err != nil {
			if !errors.Is(err, sigstoreverify.ErrInvalid) {
				return fail(registry.VerificationUnverifiable, "attestations could not be verified")
			}
			continue
		}
		v.State, v.KeyID, v.Provenance = registry.VerificationVerified, id.Label(), id.Provenance()
		return v
	}
	return fail(registry.VerificationInvalid, "the version's build provenance does not verify for these bytes")
}

// fetchProvenance gets the Sigstore bundles of SLSA provenance published for
// one version; none is an empty list.
func (a *Adapter) fetchProvenance(ctx context.Context, name, version string) ([]json.RawMessage, error) {
	base := strings.TrimRight(a.Upstream, "/")
	if base == "" {
		base = defaultUpstream
	}
	u := fmt.Sprintf("%s/-/npm/v1/attestations/%s", base, url.PathEscape(name+"@"+version))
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
		return nil, fmt.Errorf("npm: attestations API answered %d", resp.StatusCode)
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, maxAttestationBytes)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Attestations []struct {
			PredicateType string          `json:"predicateType"`
			Bundle        json.RawMessage `json:"bundle"`
		} `json:"attestations"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	var bundles []json.RawMessage
	for _, at := range doc.Attestations {
		if strings.HasPrefix(at.PredicateType, provenancePredicate) {
			bundles = append(bundles, at.Bundle)
		}
	}
	return bundles, nil
}
