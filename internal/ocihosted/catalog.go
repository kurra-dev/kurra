package ocihosted

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// A tag of a hosted Docker repository has one catalog row, so the package
// browser lists the repository with its tags as versions. The row names the
// tag, not the image: its key is the tag's own and its SHA-256 is the digest of
// the manifest the tag points at, so moving the tag updates the row in place.
// Only tags that point at a live manifest have a row.

const tagPage = 1000

// tagKey is the catalog key of a tag. A repository name holds no colon and a
// tag holds neither a colon nor a slash, so keys of different tags never
// share a prefix.
func tagKey(registryID, repo, tag string) string {
	return registryID + "/oci/tags/" + repo + ":" + tag
}

func tagArtifact(repo, tag string) registry.Artifact {
	return registry.Artifact{
		Ecosystem: catalog.HostedEcosystem(string(ecosystem.Docker)),
		Name:      repo,
		Version:   tag,
		Path:      "manifests/" + tag,
	}
}

// syncCatalog brings the catalog rows of repo in step with its tags. A tag
// names the one that changed; empty, any may have, and all are read again.
func (h *Handler) syncCatalog(ctx context.Context, reg registries.Registry, repo, tag string) {
	scope := ociregistry.Scope{TenantID: reg.TenantID, RegistryID: reg.ID}
	if tag != "" {
		h.syncTag(ctx, reg, scope, repo, tag)
		return
	}
	keep := []string{}
	for last := ""; ; {
		tags, err := h.Meta.ListTags(ctx, scope, repo, last, tagPage)
		if err != nil {
			slog.WarnContext(ctx, "docker catalog: listing tags failed", "repo", repo, "registry_id", reg.ID, "err", err)
			return
		}
		for _, t := range tags {
			if h.syncTag(ctx, reg, scope, repo, t) {
				keep = append(keep, t)
			}
		}
		if len(tags) < tagPage {
			break
		}
		last = tags[len(tags)-1]
	}
	h.Gateway.ForgetHostedFilesExcept(ctx, reg.TenantID, reg.ID, catalog.HostedEcosystem(string(ecosystem.Docker)), repo, keep)
}

// syncTag records the row of one tag, or drops it when the tag points at
// nothing live. It reports whether the tag has a row.
func (h *Handler) syncTag(ctx context.Context, reg registries.Registry, scope ociregistry.Scope, repo, tag string) bool {
	m, err := h.Meta.FindTag(ctx, scope, repo, tag)
	switch {
	case errors.Is(err, ociregistry.ErrNotFound):
		h.Gateway.ForgetHostedFile(ctx, reg.TenantID, reg.ID, tagArtifact(repo, tag))
		return false
	case err != nil:
		slog.WarnContext(ctx, "docker catalog: finding a tag failed", "repo", repo, "tag", tag, "registry_id", reg.ID, "err", err)
		return false
	}
	sum, _ := strings.CutPrefix(m.Digest, "sha256:")
	h.Gateway.RecordHostedFile(ctx, reg.TenantID, tagKey(reg.ID, repo, tag), tagArtifact(repo, tag), m.Size, sum)
	return true
}
