package ociimage

import "testing"

func TestIsArtifactManifest(t *testing.T) {
	const (
		ociConfig  = `"config":{"mediaType":"application/vnd.oci.image.config.v1+json"}`
		dkrConfig  = `"config":{"mediaType":"application/vnd.docker.container.image.v1+json"}`
		helmConfig = `"config":{"mediaType":"application/vnd.cncf.helm.config.v1+json"}`
	)
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"OCI image", `{` + ociConfig + `,"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip"},{"mediaType":"application/vnd.oci.image.layer.v1.tar+zstd"}]}`, false},
		{"Docker image", `{` + dkrConfig + `,"layers":[{"mediaType":"application/vnd.docker.image.rootfs.diff.tar.gzip"},{"mediaType":"application/vnd.docker.image.rootfs.foreign.diff.tar.gzip"}]}`, false},
		{"image with no layers", `{` + ociConfig + `,"layers":[]}`, false},
		{"Helm chart", `{` + helmConfig + `,"layers":[{"mediaType":"application/vnd.cncf.helm.chart.content.v1.tar+gzip"}]}`, false},
		{"index", `{"manifests":[{"digest":"sha256:a"}]}`, false},
		{"not JSON", `nope`, false},
		{"BuildKit attestation", `{` + ociConfig + `,"layers":[{"mediaType":"application/vnd.in-toto+json"}]}`, true},
		{"legacy cosign signature", `{` + ociConfig + `,"layers":[{"mediaType":"application/vnd.dev.cosign.simplesigning.v1+json"}]}`, true},
		{"Sigstore bundle", `{"config":{"mediaType":"application/vnd.oci.empty.v1+json"},"layers":[{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json"}]}`, true},
	}
	for _, tc := range cases {
		if got := IsArtifactManifest([]byte(tc.body)); got != tc.want {
			t.Errorf("%s: IsArtifactManifest = %v, want %v", tc.name, got, tc.want)
		}
	}
}
