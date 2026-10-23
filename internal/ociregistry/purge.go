package ociregistry

import (
	"context"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// RowDeleter deletes the metadata rows of a registry.
type RowDeleter interface {
	// DeleteRegistryRows removes every repository, blob, manifest, tag and
	// upload row of the registry. Deleting nothing is not an error.
	DeleteRegistryRows(ctx context.Context, tenantID, registryID string) error
}

// NewPurgeHook is the hook that deletes the rows of a purged Docker registry,
// its catalog rows first (none to drop when files is nil); register it with
// the registries purger. The registry's objects go with its storage prefix.
func NewPurgeHook(rows RowDeleter, files catalog.PrefixForgetter) registries.PurgeHook {
	return registries.NewPurgeHook(ecosystem.Docker, func(ctx context.Context, r registries.Registry) error {
		if files != nil {
			if _, err := files.ForgetPrefix(ctx, r.TenantID, registries.StoragePrefix(r.ID)); err != nil {
				return err
			}
		}
		return rows.DeleteRegistryRows(ctx, r.TenantID, r.ID)
	})
}
