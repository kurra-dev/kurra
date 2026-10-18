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

// A manifest on an OCI mirror has two records. Its registry signature is a
// signature made with a key the tenant registered on the mirror: a cosign key
// for an image or a chart, and for a chart also its provenance layer. Its build
// attestation is its keyless cosign signature.
//
// A Helm chart pushed to an OCI registry is a manifest with a config blob, a
// chart layer and, when the chart was packaged with --sign, a provenance layer:
// the same clear-signed .prov file a classic repository publishes beside the
// chart, stating the chart's SHA-256. The chart layer's digest is that SHA-256,
// so the file is checked against it without fetching the chart.

// Media types of a Helm chart's manifest.
const (
	helmConfigType = "application/vnd.cncf.helm.config.v1+json"
	helmChartType  = "application/vnd.cncf.helm.chart.content.v1.tar+gzip"
	helmProvType   = "application/vnd.cncf.helm.chart.provenance.v1.prov"
	// helmLegacyChartType is the chart layer type Helm wrote before 3.8;
	// Helm still pulls a chart that has it.
	helmLegacyChartType = "application/tar+gzip"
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

// VerificationScheme implements registry.ContentVerifier: the primary record of
// a manifest is its registry signature.
func (a *Adapter) VerificationScheme() string { return registry.SchemeSignature }

// What a form of signature says when the mirror holds no key of the type it is
// checked with. A manifest has several forms (a cosign key, a Notation
// certificate and, for a chart, an OpenPGP key for its provenance file), so one
// of them having no key is not a verdict when another can judge it.
const (
	reasonNoOpenPGPKeys = "no OpenPGP signing keys are registered on this mirror, so a provenance file cannot be checked"
	reasonNoCosignKeys  = "no cosign keys are registered on this mirror, so a key-based signature cannot be checked"
	reasonNoKeysAtAll   = "no signing keys are registered on this mirror, so a signature cannot be checked: a cosign signature needs a cosign key, a Notation signature a certificate, and a chart's provenance file an OpenPGP key"
)

// abstains reports whether v says only that the mirror has no key of the type
// its form is checked with.
func abstains(v registry.Verification) bool {
	if v.State != registry.VerificationUnverifiable {
		return false
	}
	return v.Reason == reasonNoOpenPGPKeys || v.Reason == reasonNoCosignKeys || v.Reason == reasonNoNotationCerts
}

// VerifyContent implements registry.ContentVerifier. content is the manifest.
// The result is the best of what each form of signature says, so a manifest
// signed in any of them is verified; a form the mirror has no key for abstains
// unless every one has none.
func (a *Adapter) VerifyContent(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	none := registry.Verification{Scheme: registry.SchemeSignature, State: registry.VerificationNotApplicable}
	if a.Keys == nil {
		return none
	}
	all, err := a.Keys(ctx)
	if err != nil {
		none.State, none.Reason = registry.VerificationUnverifiable, "the mirror's signing keys could not be read"
		return none
	}
	forms := []func() registry.Verification{
		func() registry.Verification { return a.verifyCosignKey(ctx, art, content, all) },
		func() registry.Verification { return a.verifyNotation(ctx, art, content, all) },
	}
	if a.isHelm() {
		forms = append(forms, func() registry.Verification { return a.verifyProvenance(ctx, art, content, all) })
	}
	// A form that verified settles it, so the others are not asked.
	var judged []registry.Verification
	for _, form := range forms {
		f := form()
		if f.State == registry.VerificationVerified {
			return f
		}
		if !abstains(f) {
			judged = append(judged, f)
		}
	}
	if len(judged) == 0 {
		none.State, none.Reason = registry.VerificationUnverifiable, reasonNoKeysAtAll
		return none
	}
	return bestOf(judged...)
}

// bestOf is the verification that says the most: a form that verified, else one
// that found a signature that does not hold up, else one that could not judge,
// else one that found none. A form that does not apply says nothing.
func bestOf(vs ...registry.Verification) registry.Verification {
	rank := func(s registry.VerificationState) int {
		switch s {
		case registry.VerificationVerified:
			return 4
		case registry.VerificationInvalid:
			return 3
		case registry.VerificationUnverifiable:
			return 2
		case registry.VerificationUnsigned:
			return 1
		}
		return 0
	}
	best := vs[0]
	for _, v := range vs[1:] {
		if rank(v.State) > rank(best.State) {
			best = v
		}
	}
	return best
}

// HasAttestations implements registry.AttestationVerifier: a manifest's keyless
// cosign signature is a second record beside its registry signature.
func (a *Adapter) HasAttestations(art registry.Artifact) bool {
	return a.VerifiesContent(art)
}

// VerifyAttestation implements registry.AttestationVerifier.
func (a *Adapter) VerifyAttestation(ctx context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	return a.verifyCosign(ctx, art, content)
}

// chartDescriptor is one descriptor of a chart manifest.
type chartDescriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
}

// chartManifest is the part of a Helm chart's manifest that is read.
type chartManifest struct {
	Config chartDescriptor   `json:"config"`
	Layers []chartDescriptor `json:"layers"`
}

// verifyProvenance judges a chart manifest's provenance layer against the
// OpenPGP keys registered on the mirror, because a registry publishes no key of
// its own. A chart with no provenance layer is unsigned; a manifest that is not
// a chart has nothing to judge.
func (a *Adapter) verifyProvenance(ctx context.Context, art registry.Artifact, content registry.ContentFile, all []signingkeys.Key) registry.Verification {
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
	if json.Unmarshal(raw, &m) != nil {
		return fail(registry.VerificationNotApplicable, "")
	}
	// Helm picks a chart's descriptors by media type from the config and the
	// layers alike, the last of each kind winning, so they are read the same
	// way here: a manifest is a chart if any descriptor is Helm's.
	var configDigest, chartDigest, provDigest string
	for _, d := range append([]chartDescriptor{m.Config}, m.Layers...) {
		switch d.MediaType {
		case helmConfigType:
			configDigest = d.Digest
		case helmChartType, helmLegacyChartType:
			chartDigest = d.Digest
		case helmProvType:
			provDigest = d.Digest
		}
	}
	if configDigest == "" && chartDigest == "" {
		return fail(registry.VerificationNotApplicable, "")
	}
	// A chart without both a config and a chart descriptor kurra knows has
	// nothing a provenance file could vouch for.
	if configDigest == "" || chartDigest == "" {
		return fail(registry.VerificationUnsigned, "the chart has no chart layer a provenance file can vouch for")
	}

	keys := signingkeys.Active(all, signingkeys.KeyTypeOpenPGP)
	if len(keys) == 0 {
		return fail(registry.VerificationUnverifiable, reasonNoOpenPGPKeys)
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
	config, err := blob(configDigest, maxHelmConfigBytes)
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

	return helmrepo.CheckProvenance(keys, prov, []string{helmrepo.ChartFile(meta.Name, meta.Version)}, meta.Name, meta.Version, "mirror", func() (string, error) {
		return strings.TrimPrefix(chartDigest, "sha256:"), nil
	})
}
