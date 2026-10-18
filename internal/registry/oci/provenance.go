package oci

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/helmrepo"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// A Helm chart pushed to an OCI registry is a manifest with a config blob, a
// chart layer and, when the chart was packaged with --sign, a provenance layer:
// the same clear-signed .prov file a classic repository publishes beside the
// chart, stating the chart's SHA-256. The chart layer's digest is that SHA-256,
// so the file is checked against it without fetching the chart. A mirror of
// charts therefore has two verifications of one manifest: the provenance file,
// the registry signature, and the cosign signature, the build attestation.

// Media types of a Helm chart's manifest.
const (
	helmConfigType = "application/vnd.cncf.helm.config.v1+json"
	helmChartType  = "application/vnd.cncf.helm.chart.content.v1.tar+gzip"
	helmProvType   = "application/vnd.cncf.helm.chart.provenance.v1.prov"
)

// maxProvenanceBytes bounds a provenance file, which holds a chart's metadata,
// a signature and a digest; maxHelmConfigBytes bounds the chart's config blob.
const (
	maxProvenanceBytes = 1 << 20
	maxHelmConfigBytes = 64 << 10
)

var (
	_ registry.ContentVerifier     = (*Adapter)(nil)
	_ registry.AttestationVerifier = (*Adapter)(nil)
)

// isHelm reports whether the adapter serves a mirror of Helm charts.
func (a *Adapter) isHelm() bool { return a.ecosystem == "helm" }

// VerificationScheme implements registry.ContentVerifier: a chart is judged by
// its provenance file, an image by its cosign signature.
func (a *Adapter) VerificationScheme() string {
	if a.isHelm() {
		return registry.SchemeSignature
	}
	return registry.SchemeAttestation
}

// VerifyContent implements registry.ContentVerifier. content is the manifest.
func (a *Adapter) VerifyContent(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	if a.isHelm() {
		return a.verifyProvenance(ctx, art, content)
	}
	return a.verifyCosign(ctx, art, content)
}

// HasAttestations implements registry.AttestationVerifier: a chart's cosign
// signature is a second record beside its provenance file. An image's is its
// only one, so it is judged by VerifyContent.
func (a *Adapter) HasAttestations(art registry.Artifact) bool {
	return a.isHelm() && a.VerifiesContent(art)
}

// VerifyAttestation implements registry.AttestationVerifier.
func (a *Adapter) VerifyAttestation(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	return a.verifyCosign(ctx, art, content)
}

// chartManifest is the part of a Helm chart's manifest that is read.
type chartManifest struct {
	Config struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
	} `json:"config"`
	Layers []struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
		Size      int64  `json:"size"`
	} `json:"layers"`
}

// verifyProvenance judges a chart manifest's provenance layer against the
// OpenPGP keys registered on the mirror, because a registry publishes no key of
// its own. A chart with no provenance layer is unsigned; a manifest that is not
// a chart has nothing to judge.
func (a *Adapter) verifyProvenance(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeSignature}
	fail := func(state registry.VerificationState, reason string) registry.Verification {
		v.State, v.Reason = state, reason
		return v
	}

	raw, err := os.ReadFile(content.Path)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the manifest could not be read to check it")
	}
	var m chartManifest
	if json.Unmarshal(raw, &m) != nil || m.Config.MediaType != helmConfigType {
		return fail(registry.VerificationNotApplicable, "")
	}
	var chartDigest, provDigest string
	for _, l := range m.Layers {
		switch l.MediaType {
		case helmChartType:
			chartDigest = l.Digest
		case helmProvType:
			provDigest = l.Digest
		}
	}
	if chartDigest == "" {
		return fail(registry.VerificationNotApplicable, "")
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
	if provDigest == "" {
		return fail(registry.VerificationUnsigned, "the publisher attached no provenance file to this chart")
	}

	var cred *registry.Credential
	if content.Credential != nil {
		if cred, err = content.Credential(ctx); err != nil {
			return fail(registry.VerificationUnverifiable, "the upstream credential could not be used to fetch the provenance file")
		}
	}
	blob := func(digest string, limit int64) ([]byte, error) {
		return a.readLimited(ctx, registry.Artifact{Ecosystem: art.Ecosystem, Name: art.Name, Path: "blobs/" + digest}, cred, limit)
	}
	config, err := blob(m.Config.Digest, maxHelmConfigBytes)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the chart's metadata could not be fetched to find its provenance file's entry")
	}
	var meta struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if json.Unmarshal(config, &meta) != nil || meta.Name == "" || meta.Version == "" {
		return fail(registry.VerificationInvalid, "the chart's metadata names no chart and version")
	}
	prov, err := blob(provDigest, maxProvenanceBytes)
	if err != nil {
		return fail(registry.VerificationUnverifiable, "the chart's provenance file could not be fetched")
	}
	if sum := sha256.Sum256(prov); "sha256:"+hex.EncodeToString(sum[:]) != provDigest {
		return fail(registry.VerificationInvalid, "the provenance file does not match its digest")
	}

	return helmrepo.CheckProvenance(keys, prov, []string{helmrepo.ChartFile(meta.Name, meta.Version)}, "mirror", func() (string, error) {
		return strings.TrimPrefix(chartDigest, "sha256:"), nil
	})
}
