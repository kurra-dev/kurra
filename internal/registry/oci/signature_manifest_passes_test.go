package oci

import (
	"context"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// isSignatureImage classifies a manifest as "a signature, nothing to verify"
// from the manifest's own artifactType and layer media types — all fields the
// publisher controls — and every OCI verifier returns NotApplicable for it
// before checking any key. NotApplicable passes a signature_policy=require
// (signature.Record.Passes), so a publisher who sets artifactType to a cosign
// type on an ordinary image gets it served as "nothing to verify" under a
// require policy.
//
// A manifest fetched by its own digest as an ordinary image (no .sig tag, no
// referrer subject pointing at another manifest) must not be judged
// NotApplicable: it must be judged on its merits (Unsigned, since nobody signed
// it). Regression guard for the 2026-10-18 security audit Finding 3.
func TestVerifyContent_ManifestDeclaringItselfASignatureIsNotNotApplicable(t *testing.T) {
	manifest := []byte(`{"schemaVersion":2,` +
		`"artifactType":"application/vnd.dev.cosign.artifact.sig.v1+json",` +
		`"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:` + strings.Repeat("e", 64) + `"},` +
		`"layers":[]}`)
	digest := digestOf(manifest)
	r := newSignatureRegistry(t, digest)

	v := r.adapter("docker", cosignKeys(t, ecdsaSigner(t))).
		VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, manifest))

	if v.State == registry.VerificationNotApplicable {
		t.Fatalf("a manifest that only declares its own artifactType to be a cosign signature was judged "+
			"NotApplicable, which passes signature_policy=require; it was fetched by digest as an ordinary "+
			"image and must be judged on its merits (Unsigned): %+v", v)
	}
}
