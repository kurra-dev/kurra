package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

type recordingTrigger struct{ paths []string }

func (r *recordingTrigger) Trigger(_ context.Context, _ auth.Principal, art registry.Artifact) {
	r.paths = append(r.paths, art.Path)
}

// A manifest that holds no image (an attestation manifest or a signature a
// client pulled through the mirror) is cached like any other but never asked
// for an SBOM; images, charts and indexes are.
func TestPopulate_SBOMTriggerSkipsManifestsThatHoldNoImage(t *testing.T) {
	const (
		ociConfig = `"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:c","size":2}`
		image     = `{"schemaVersion":2,` + ociConfig + `,"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":"sha256:l","size":3}]}`
		attest    = `{"schemaVersion":2,` + ociConfig + `,"layers":[{"mediaType":"application/vnd.in-toto+json","digest":"sha256:s","size":4}]}`
		signature = `{"schemaVersion":2,` + ociConfig + `,"layers":[{"mediaType":"application/vnd.dev.cosign.simplesigning.v1+json","digest":"sha256:s","size":4}]}`
		chart     = `{"schemaVersion":2,"config":{"mediaType":"application/vnd.cncf.helm.config.v1+json","digest":"sha256:c","size":2},"layers":[{"mediaType":"application/vnd.cncf.helm.chart.content.v1.tar+gzip","digest":"sha256:l","size":3}]}`
		index     = `{"schemaVersion":2,"manifests":[{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"sha256:a","size":5}]}`
	)
	cases := []struct {
		name, eco, body string
		want            bool
	}{
		{"image", "docker", image, true},
		{"attestation manifest", "docker", attest, false},
		{"legacy cosign signature", "docker", signature, false},
		{"chart", "helm", chart, true},
		{"index", "docker", index, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
			jobs := &recordingTrigger{}
			gw.Jobs = jobs
			sum := sha256.Sum256([]byte(tc.body))
			digest := "sha256:" + hex.EncodeToString(sum[:])
			art := registry.Artifact{Ecosystem: tc.eco, Name: "library/app", Path: "manifests/" + digest, ExpectedSHA256: hex.EncodeToString(sum[:])}

			rc, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1"}, art, &fakeAdapter{name: tc.eco, body: tc.body})
			if err != nil {
				t.Fatalf("FetchWithAdapter: %v", err)
			}
			if b, _ := io.ReadAll(rc); string(b) != tc.body {
				t.Fatalf("served %q, want the manifest", b)
			}
			_ = rc.Close()
			if got := len(jobs.paths) == 1; got != tc.want {
				t.Fatalf("SBOM triggered for %v, want %v", jobs.paths, tc.want)
			}
		})
	}
}
