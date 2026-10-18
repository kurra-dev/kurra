package oci

import (
	"context"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// A real image with one extra signature-typed layer is still an image: the
// layer media types are as publisher-controlled as artifactType, and
// containerd ignores layer types it does not unpack.
func TestVerifyContent_ImageWithAnExtraSignatureLayerIsNotNotApplicable(t *testing.T) {
	manifest := []byte(`{"schemaVersion":2,` +
		`"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:` + strings.Repeat("e", 64) + `","size":2},` +
		`"layers":[` +
		`{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":"sha256:` + strings.Repeat("a", 64) + `","size":1},` +
		`{"mediaType":"application/vnd.in-toto+json","digest":"sha256:` + strings.Repeat("b", 64) + `","size":1}]}`)
	digest := digestOf(manifest)
	r := newSignatureRegistry(t, digest)

	v := r.adapter("docker", cosignKeys(t, ecdsaSigner(t))).
		VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, manifest))

	if v.State == registry.VerificationNotApplicable {
		t.Fatalf("an image with a real layer plus one in-toto layer was judged NotApplicable, which passes signature_policy=require: %+v", v)
	}
}
