package pypi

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

// A project that publishes from CI with trusted publishing attaches a PEP 740
// attestation to each file: a Sigstore-signed statement that the publisher
// built exactly these bytes. PyPI serves them at its integrity API. Only the
// public index is asked: a private index's project names are not sent to a
// third party, and an index that is not PyPI has nothing to be compared with.

// integrityHost is the one index that serves attestations kurra checks.
const integrityHost = "pypi.org"

// integrityAccept is the media type of the integrity API's provenance
// document.
const integrityAccept = "application/vnd.pypi.integrity.v1+json"

// maxProvenanceBytes bounds a downloaded provenance document.
const maxProvenanceBytes = 1 << 20

var _ registry.ContentVerifier = (*Adapter)(nil)

// VerifiesContent implements registry.ContentVerifier for the distribution
// files of the public index.
func (a *Adapter) VerifiesContent(art registry.Artifact) bool {
	if !a.publicIndex() {
		return false
	}
	lower := strings.ToLower(art.Path)
	return strings.HasSuffix(lower, ".whl") || strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".zip")
}

// VerificationScheme implements registry.ContentVerifier.
func (a *Adapter) VerificationScheme() string { return registry.SchemeAttestation }

func (a *Adapter) publicIndex() bool {
	u, err := url.Parse(a.Upstream)
	return err == nil && strings.EqualFold(u.Hostname(), integrityHost)
}

// provenance is the integrity API's document: one bundle per publisher.
type provenance struct {
	AttestationBundles []struct {
		Attestations []attestation `json:"attestations"`
	} `json:"attestation_bundles"`
}

// attestation is one PEP 740 attestation object.
type attestation struct {
	VerificationMaterial struct {
		Certificate         string            `json:"certificate"`
		TransparencyEntries []json.RawMessage `json:"transparency_entries"`
	} `json:"verification_material"`
	Envelope struct {
		Statement string `json:"statement"`
		Signature string `json:"signature"`
	} `json:"envelope"`
}

// bundle re-shapes the attestation as a Sigstore bundle. PEP 740 wraps the
// same parts differently; its transparency entries are already bundle entries.
func (at attestation) bundle() ([]byte, error) {
	entries := at.VerificationMaterial.TransparencyEntries
	if entries == nil {
		entries = []json.RawMessage{}
	}
	return json.Marshal(map[string]any{
		"mediaType": "application/vnd.dev.sigstore.bundle.v0.3+json",
		"verificationMaterial": map[string]any{
			"certificate": map[string]any{"rawBytes": at.VerificationMaterial.Certificate},
			"tlogEntries": entries,
		},
		"dsseEnvelope": map[string]any{
			"payload":     at.Envelope.Statement,
			"payloadType": "application/vnd.in-toto+json",
			"signatures":  []map[string]any{{"sig": at.Envelope.Signature, "keyid": ""}},
		},
	})
}

// VerifyContent implements registry.ContentVerifier.
func (a *Adapter) VerifyContent(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeAttestation}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}
	if !a.publicIndex() {
		return fail(registry.VerificationNotApplicable, "")
	}

	filename := art.Path[strings.LastIndex(art.Path, "/")+1:]
	version, ok := versionFromFilename(filename)
	if !ok || art.Name == "" {
		return fail(registry.VerificationUnverifiable, "the file's project and version could not be read from its name")
	}

	digest, err := sigstoreverify.FileSHA256(content.Path)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the file could not be read to check it")
	}

	prov, found, err := a.fetchProvenance(ctx, art.Name, version, filename)
	switch {
	case err != nil:
		return fail(registry.VerificationUnverifiable, "the index's attestations for this file could not be fetched")
	case !found:
		return fail(registry.VerificationUnsigned, "the publisher attached no attestation to this file")
	}

	var failure error
	for _, b := range prov.AttestationBundles {
		for _, at := range b.Attestations {
			raw, err := at.bundle()
			if err != nil {
				failure = err
				continue
			}
			id, err := sigstoreverify.Verify(sigstoreverify.Input{Bundle: raw, Algorithm: "sha256", Digest: digest})
			if err != nil {
				if !errors.Is(err, sigstoreverify.ErrInvalid) {
					return fail(registry.VerificationUnverifiable, "attestations could not be verified")
				}
				failure = err
				continue
			}
			v.State, v.KeyID, v.Provenance = registry.VerificationVerified, id.Label(), id.Provenance()
			return v
		}
	}
	if failure == nil {
		return fail(registry.VerificationUnsigned, "the publisher attached no attestation to this file")
	}
	return fail(registry.VerificationInvalid, "the file's attestation does not verify for these bytes")
}

// fetchProvenance gets the attestations for one file. found is false when the
// index has none.
func (a *Adapter) fetchProvenance(ctx context.Context, project, version, filename string) (prov provenance, found bool, err error) {
	u := fmt.Sprintf("%s/integrity/%s/%s/%s/provenance", a.Upstream, url.PathEscape(project), url.PathEscape(version), url.PathEscape(filename))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return provenance{}, false, err
	}
	req.Header.Set("Accept", integrityAccept)
	resp, err := a.Client.Do(req)
	if err != nil {
		return provenance{}, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return provenance{}, false, nil
	default:
		return provenance{}, false, fmt.Errorf("pypi: integrity API answered %d", resp.StatusCode)
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, maxProvenanceBytes)
	if err != nil {
		return provenance{}, false, err
	}
	if err := json.Unmarshal(body, &prov); err != nil {
		return provenance{}, false, err
	}
	return prov, true, nil
}

// versionFromFilename reads the version out of a distribution's file name:
// the second field of a wheel's, the text after the last hyphen of an sdist's.
func versionFromFilename(filename string) (string, bool) {
	lower := strings.ToLower(filename)
	if strings.HasSuffix(lower, ".whl") {
		parts := strings.Split(filename, "-")
		if len(parts) < 5 || parts[1] == "" {
			return "", false
		}
		return parts[1], true
	}
	for _, ext := range []string{".tar.gz", ".zip"} {
		if strings.HasSuffix(lower, ext) {
			base := filename[:len(filename)-len(ext)]
			if i := strings.LastIndex(base, "-"); i > 0 && i < len(base)-1 {
				return base[i+1:], true
			}
		}
	}
	return "", false
}
