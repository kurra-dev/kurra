package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocibuild"
	"github.com/kurra-dev/kurra/internal/ociimage"
)

// ociBuildMode is the build info mode of the Docker mirror registry the
// request is served for; ok is false for any other upstream.
func ociBuildMode(c *gin.Context) (mode ocibuild.Mode, ok bool) {
	m, ok := ociMirrorFrom(c)
	if !ok || !m.isDockerRegistry() {
		return "", false
	}
	return ocibuild.ModeOf(m.Mirror), true
}

// recordOCIBuildInfo records the build annotations of a Docker manifest a
// mirror registry served: for an index, the annotations it gives each
// platform image it lists (its own, overlaid by each descriptor's); for a
// platform image fetched with GET, its own annotations, which also mark it
// requested and enqueue a read of its provenance when the store says one is
// due. With the mode off a platform image's annotations are noted, never
// requested. eco is the ecosystem recordOCIManifest resolved, so a Helm chart
// is skipped. The same never-fails-the-request posture as recordOCIManifest.
func recordOCIBuildInfo(ctx context.Context, c *gin.Context, deps Deps, tenantID, registryID, eco, repo, digest string, body []byte) {
	mode, ok := ociBuildMode(c)
	if !ok || deps.OCIBuildInfo == nil || eco != string(ecosystem.Docker) {
		return
	}
	var m ociManifestStructure
	if json.Unmarshal(body, &m) != nil {
		return
	}
	if len(m.Manifests) > 0 {
		index := ocibuild.AnnotationsFrom(m.Annotations)
		children := make(map[string]ocibuild.Annotations, len(m.Manifests))
		for _, d := range m.Manifests {
			if d.Annotations[ocibuild.AnnotationReferenceType] != "" || d.platformLabel() == "unknown/unknown" {
				continue
			}
			children[d.Digest] = index.Overlay(ocibuild.AnnotationsFrom(d.Annotations))
		}
		if err := deps.OCIBuildInfo.NoteAnnotations(ctx, tenantID, registryID, repo, children); err != nil {
			slog.WarnContext(ctx, "record oci build annotations failed", "name", repo, "digest", digest, "err", err)
		}
		return
	}
	// Only a container image: an attestation manifest or a signature a client
	// pulls is stored in the same format but holds no image.
	if c.Request.Method == http.MethodHead || m.Config == nil || ociimage.IsArtifactManifest(body) {
		return
	}
	ann := ocibuild.AnnotationsFrom(m.Annotations)
	if mode == ocibuild.ModeOff {
		if err := deps.OCIBuildInfo.NoteAnnotations(ctx, tenantID, registryID, repo, map[string]ocibuild.Annotations{digest: ann}); err != nil {
			slog.WarnContext(ctx, "record oci build annotations failed", "name", repo, "digest", digest, "err", err)
		}
		return
	}
	k := ocibuild.Key{TenantID: tenantID, RegistryID: registryID, Name: repo, Digest: digest}
	enqueue, err := deps.OCIBuildInfo.Request(ctx, k, ann, ocibuild.ParserVersion)
	if err != nil {
		slog.WarnContext(ctx, "record oci build info request failed", "name", repo, "digest", digest, "err", err)
		return
	}
	if enqueue && deps.OCIBuildJobs != nil {
		if err := deps.OCIBuildJobs.Enqueue(ctx, k); err != nil {
			slog.WarnContext(ctx, "enqueue oci build info read failed", "name", repo, "digest", digest, "err", err)
		}
	}
}
