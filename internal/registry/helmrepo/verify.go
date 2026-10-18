package helmrepo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

var _ registry.ContentVerifier = (*Adapter)(nil)

// maxProvenanceBytes bounds a provenance file, which holds a chart's metadata,
// a signature and a digest.
const maxProvenanceBytes int64 = 1 << 20

// VerifiesContent implements registry.ContentVerifier: a chart archive is
// judged against its provenance file. The provenance file itself and the index
// are not.
func (a *Adapter) VerifiesContent(art registry.Artifact) bool {
	return art.Name != "" && art.Version != "" && strings.HasSuffix(art.Path, ".tgz")
}

// VerificationScheme implements registry.ContentVerifier.
func (a *Adapter) VerificationScheme() string { return registry.SchemeSignature }

// VerifyContent implements registry.ContentVerifier. A Helm repository may
// publish a provenance file, <chart>.tgz.prov, beside a chart: a clear-signed
// document that states the chart's SHA-256 (https://helm.sh/docs/topics/provenance/).
// The signature is checked against the OpenPGP keys registered on the mirror,
// because a repository publishes no key of its own, and the chart's digest
// against the signed one. A repository that publishes no provenance file leaves
// the chart unsigned.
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
		return fail(registry.VerificationUnverifiable, "no signing keys are registered on this mirror, so its charts cannot be checked")
	}

	var cred *registry.Credential
	if content.Credential != nil {
		if cred, err = content.Credential(ctx); err != nil {
			return fail(registry.VerificationUnverifiable, "the upstream credential could not be used to fetch the provenance file")
		}
	}
	view, err := a.indexView(ctx, cred, art.Name, art.Version)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the repository's index could not be read to find the provenance file")
	}
	chartURL, listed := view.urls[art.Name][art.Version]
	if !listed {
		return fail(registry.VerificationUnverifiable, "the repository's index no longer lists this chart, so its provenance file cannot be found")
	}
	prov, found, err := a.fetchProvenance(ctx, art, chartURL+".prov", cred)
	switch {
	case errors.Is(err, ErrChartHostNotAllowed):
		return fail(registry.VerificationUnverifiable, "the provenance file is on a host this mirror does not list")
	case err != nil:
		return fail(registry.VerificationUnverifiable, "the repository's provenance file for this chart could not be fetched")
	case !found:
		return fail(registry.VerificationUnsigned, "the repository publishes no provenance file for this chart")
	}

	names := []string{path.Base(strings.TrimSuffix(chartURL, ".prov")), ChartFile(art.Name, art.Version)}
	return CheckProvenance(keys, prov, names, art.Name, art.Version, "mirror", func() (string, error) {
		f, err := os.Open(content.Path)
		if err != nil {
			return "", err
		}
		defer func() { _ = f.Close() }()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return "", err
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	})
}

// CheckProvenance judges a chart against its provenance file: the signature
// must verify against one of keys, and the files section must state the digest
// of the chart under one of names. chartSHA256 returns the archive's SHA-256 as
// lower-case hex, and is called only once the file is known to state a digest.
// place names who holds the keys in a reason ("mirror" or "registry"). The
// result is Verified with the signer's fingerprint, Invalid when the file does
// not hold up, or Unverifiable when its key is not among keys or the archive
// cannot be read.
//
// chartName and chartVersion are the chart being judged: the metadata the
// provenance file signs must name them, so a signed file of one chart or
// release cannot vouch for it under another name or version.
func CheckProvenance(keys []signingkeys.Key, prov []byte, names []string, chartName, chartVersion, place string, chartSHA256 func() (string, error)) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeSignature}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}

	text, verified, err := signingkeys.VerifyClearSigned(keys, prov)
	switch {
	case errors.Is(err, signingkeys.ErrUnknownSign):
		return fail(registry.VerificationUnverifiable, "the provenance file is signed by a key that is not registered on this "+place)
	case err != nil:
		return fail(registry.VerificationInvalid, "the provenance file's signature does not verify")
	}

	if name, version, err := provenanceChart(text); err != nil || name != chartName || version != chartVersion {
		return fail(registry.VerificationInvalid, "the provenance file is signed for another chart or version")
	}
	files, err := provenanceDigests(text)
	if err != nil {
		return fail(registry.VerificationInvalid, "the provenance file states no chart digest")
	}
	var want string
	var ok bool
	for _, name := range names {
		if want, ok = files[name]; ok {
			break
		}
	}
	if !ok {
		return fail(registry.VerificationInvalid, "the provenance file does not state a digest for this chart")
	}

	got, err := chartSHA256()
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the file could not be read to check it")
	}
	if got != want {
		return fail(registry.VerificationInvalid, "the chart does not match the digest its provenance file signs")
	}
	v.State, v.KeyID = registry.VerificationVerified, verified.SignerFingerprint
	return v
}

// fetchProvenance downloads the provenance file at target, which belongs to
// the chart art names. found is false when the repository has none.
func (a *Adapter) fetchProvenance(ctx context.Context, art registry.Artifact, target string, cred *registry.Credential) (body []byte, found bool, err error) {
	fetcher := *a
	fetcher.Resolve = func(context.Context, registry.Artifact) (string, error) { return target, nil }
	rc, err := fetcher.fetch(ctx, art, cred)
	if err != nil {
		var status *registry.ErrUpstreamStatus
		if errors.As(err, &status) && (status.StatusCode == http.StatusNotFound || status.StatusCode == http.StatusGone) {
			return nil, false, nil
		}
		return nil, false, err
	}
	defer func() { _ = rc.Close() }()
	body, err = registry.ReadAllBounded(rc, -1, maxProvenanceBytes)
	if err != nil {
		return nil, false, err
	}
	return body, true, nil
}

// provenanceDigests reads the files section of a provenance file's signed text:
// the chart's metadata, a line of three dots, then "files:" mapping archive
// names to "sha256:<hex>". It returns the digests as lower-case hex by file
// name.
// provenanceChart is the chart name and version the metadata section of a
// provenance file's signed text states.
func provenanceChart(text []byte) (name, version string, err error) {
	head, _, found := bytes.Cut(text, []byte("\n...\n"))
	if !found {
		return "", "", errors.New("helmrepo: no metadata section")
	}
	var doc struct {
		Name    string `yaml:"name"`
		Version string `yaml:"version"`
	}
	if err := yaml.Unmarshal(head, &doc); err != nil {
		return "", "", fmt.Errorf("helmrepo: metadata section: %w", err)
	}
	if doc.Name == "" || doc.Version == "" {
		return "", "", errors.New("helmrepo: metadata section names no chart")
	}
	return doc.Name, doc.Version, nil
}

func provenanceDigests(text []byte) (map[string]string, error) {
	_, rest, found := bytes.Cut(text, []byte("\n...\n"))
	if !found {
		return nil, errors.New("helmrepo: no files section")
	}
	var doc struct {
		Files map[string]string `yaml:"files"`
	}
	if err := yaml.Unmarshal(rest, &doc); err != nil {
		return nil, fmt.Errorf("helmrepo: files section: %w", err)
	}
	out := make(map[string]string, len(doc.Files))
	for name, digest := range doc.Files {
		hexDigest, ok := strings.CutPrefix(strings.TrimSpace(digest), "sha256:")
		if !ok || !digestPattern.MatchString(strings.ToLower(hexDigest)) {
			continue
		}
		out[name] = strings.ToLower(hexDigest)
	}
	if len(out) == 0 {
		return nil, errors.New("helmrepo: no sha256 digests")
	}
	return out, nil
}
