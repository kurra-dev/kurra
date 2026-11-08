package ociimage

import (
	"encoding/json"
	"strings"
)

// Config media types of a manifest that stores a container image.
const (
	OCIImageConfigMediaType    = "application/vnd.oci.image.config.v1+json"
	DockerImageConfigMediaType = "application/vnd.docker.container.image.v1+json"
)

type manifestShape struct {
	Config *struct {
		MediaType string `json:"mediaType"`
	} `json:"config"`
	Layers []struct {
		MediaType string `json:"mediaType"`
	} `json:"layers"`
	Manifests []json.RawMessage `json:"manifests"`
}

// IsArtifactManifest reports whether body is a manifest in the image format
// that stores something other than a container image or a Helm chart: a
// BuildKit attestation manifest (in-toto layers), a legacy cosign signature
// (simplesigning layers), a Sigstore bundle (an empty config) or another OCI
// artifact. They share an image manifest's shape but hold no filesystem, so
// there is nothing in them to scan or run. False for an index, an image, a
// chart and a body that does not parse.
func IsArtifactManifest(body []byte) bool {
	var m manifestShape
	if json.Unmarshal(body, &m) != nil || len(m.Manifests) > 0 || m.Config == nil {
		return false
	}
	switch m.Config.MediaType {
	case HelmConfigMediaType:
		return false
	case OCIImageConfigMediaType, DockerImageConfigMediaType:
		for _, l := range m.Layers {
			if !isImageLayer(l.MediaType) {
				return true
			}
		}
		return false
	}
	return true
}

func isImageLayer(mediaType string) bool {
	return strings.HasPrefix(mediaType, "application/vnd.oci.image.layer.") ||
		strings.HasPrefix(mediaType, "application/vnd.docker.image.rootfs.")
}
