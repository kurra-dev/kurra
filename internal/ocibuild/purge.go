package ocibuild

import (
	"context"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// NewPurgeHook is the hook that deletes a purged Docker registry's build info.
// A purge keeps the registry row, so the foreign key's cascade does not.
func NewPurgeHook(s Store) registries.PurgeHook {
	return registries.NewPurgeHook(ecosystem.Docker, func(ctx context.Context, r registries.Registry) error {
		return s.ForgetRegistry(ctx, r.TenantID, r.ID)
	})
}
