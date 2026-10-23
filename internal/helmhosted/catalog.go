package helmhosted

import (
	"context"
	"log/slog"
	"strings"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/helmrepo"
)

// A published chart version has one catalog row, keyed by the storage key of
// its chart archive, so the package browser lists it with every other package.
// The row lives while the version is live: removing the version drops it and
// restoring brings it back.

// chartArtifact is how the catalog names the chart version v.
func chartArtifact(v Version) registry.Artifact {
	return registry.Artifact{
		Ecosystem: catalog.HostedEcosystem(string(registries.Helm)),
		Name:      v.Name,
		Version:   v.Version,
		Path:      helmrepo.ChartFile(v.Name, v.Version),
	}
}

// catalogChart files v in the catalog, with what checking its provenance file
// found. Best-effort: the publish is already decided. The chart archive must
// be readable through its repository, so it is not called for a removed
// version.
func (h *Handler) catalogChart(ctx context.Context, v Version) {
	if h.cfg.Gateway == nil {
		return
	}
	blob, err := h.cfg.Meta.FindBlob(ctx, ociregistry.Scope{TenantID: v.TenantID, RegistryID: v.RegistryID}, v.Repo, v.ChartDigest)
	if err != nil {
		slog.WarnContext(ctx, "helm catalog: finding the chart archive failed", "name", v.Name, "version", v.Version,
			"registry_id", v.RegistryID, "err", err)
		return
	}
	sum, _ := strings.CutPrefix(v.ChartDigest, "sha256:")
	h.cfg.Gateway.RecordHostedFile(ctx, v.TenantID, blob.StorageKey, chartArtifact(v), v.ChartSize, sum)
	if v.Signature.State != "" {
		h.cfg.Gateway.RecordHostedVerification(ctx, v.TenantID, blob.StorageKey, v.Signature.State, v.Signature.KeyID, v.Signature.Reason)
	}
}

// uncatalogChart drops the catalog row of v.
func (h *Handler) uncatalogChart(ctx context.Context, v Version) {
	if h.cfg.Gateway != nil {
		h.cfg.Gateway.ForgetHostedFile(ctx, v.TenantID, v.RegistryID, chartArtifact(v))
	}
}
