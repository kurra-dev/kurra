package helmhosted

import (
	"context"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// NewPurgeHook is the hook that deletes the rows of a purged Helm registry:
// its catalog rows (none to drop when files is nil), its chart rows and then
// the OCI engine's rows. Register it with the registries purger; the
// registry's objects go with its storage prefix.
func NewPurgeHook(charts Store, oci ociregistry.RowDeleter, files catalog.PrefixForgetter) registries.PurgeHook {
	return registries.NewPurgeHook(ecosystem.Helm, func(ctx context.Context, r registries.Registry) error {
		if files != nil {
			if _, err := files.ForgetPrefix(ctx, r.TenantID, registries.StoragePrefix(r.ID)); err != nil {
				return err
			}
		}
		if err := charts.DeleteRegistryRows(ctx, r.TenantID, r.ID); err != nil {
			return err
		}
		return oci.DeleteRegistryRows(ctx, r.TenantID, r.ID)
	})
}

// Purged is told by garbage collection which removed manifests of a registry
// it purged once their retention ended. A chart version's tombstone becomes
// permanent with its content: from then on the version can never be published
// again.
func (h *Handler) Purged(ctx context.Context, reg registries.Registry, purged []ociregistry.RepoManifest) {
	for _, m := range purged {
		v, ok, err := h.cfg.Charts.ByManifest(ctx, reg.TenantID, reg.ID, m.Repo, m.Digest)
		if err != nil || !ok {
			if err != nil {
				slog.ErrorContext(ctx, "helm gc: looking up a purged chart failed", "registry_id", reg.ID, "err", err)
			}
			continue
		}
		if _, _, err := h.cfg.Tombstones.Add(ctx, reg.TenantID, reg.ID, ecosystem.Helm, v.Name, v.Version,
			tombstones.KindPurged, "purged after its retention period", ociregistry.GCActor); err != nil {
			slog.ErrorContext(ctx, "helm gc: making a version tombstone permanent failed", "name", v.Name, "version", v.Version,
				"registry_id", reg.ID, "err", err)
		}
	}
}
