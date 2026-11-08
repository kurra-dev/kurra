package cache

import (
	"io"
	"os"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/registry"
)

// maxManifestSniff bounds the manifest read to tell an image from an artifact;
// the OCI handlers refuse a manifest over 4 MiB.
const maxManifestSniff = 4 << 20

// isOCIManifest reports a Docker or Helm manifest, the artifacts an SBOM is
// generated for.
func isOCIManifest(art registry.Artifact) bool {
	return (art.Ecosystem == string(ecosystem.Docker) || art.Ecosystem == string(ecosystem.Helm)) &&
		strings.HasPrefix(art.Path, "manifests/")
}

// holdsNoImage reports a Docker or Helm manifest whose spooled bytes say it
// stores no image or chart (ociimage.IsArtifactManifest). Anything it cannot
// read is taken to hold one, so an SBOM is still asked for.
func holdsNoImage(art registry.Artifact, spool spooledFile) bool {
	if !isOCIManifest(art) {
		return false
	}
	path, ok := readyPath(spool)
	if !ok {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	body, err := io.ReadAll(io.LimitReader(f, maxManifestSniff+1))
	if err != nil || len(body) > maxManifestSniff {
		return false
	}
	return ociimage.IsArtifactManifest(body)
}
