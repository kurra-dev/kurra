package homebrewpackage

import (
	"context"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// RegistryForgetter deletes the indexes a registry was served.
type RegistryForgetter interface {
	ForgetRegistry(ctx context.Context, registryID string) error
}

// NewPurgeHook is the hook that deletes a purged homebrew registry's stored
// indexes. Its bottles are under its storage prefix, which the purge deletes;
// the digest map and the index bodies are deployment-wide and stay.
func NewPurgeHook(f RegistryForgetter) registries.PurgeHook {
	return registries.NewPurgeHook(ecosystem.Homebrew, func(ctx context.Context, r registries.Registry) error {
		return f.ForgetRegistry(ctx, r.ID)
	})
}
