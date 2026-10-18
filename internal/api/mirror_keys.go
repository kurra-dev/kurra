package api

import (
	"context"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// mirrorKeyProvider returns the keys registered on reg, which a mirror's
// adapter verifies what its upstream publishes against. It is nil when keys are
// not wired, in which case the adapter verifies nothing.
func mirrorKeyProvider(deps Deps, reg registries.Registry) signingkeys.Provider {
	return registryKeyProvider(deps, reg.TenantID, reg.ID)
}

// registryKeyProvider is mirrorKeyProvider for a registry known by its ids.
func registryKeyProvider(deps Deps, tenantID, registryID string) signingkeys.Provider {
	if deps.SigningKeys == nil {
		return nil
	}
	return func(ctx context.Context) ([]signingkeys.Key, error) {
		return deps.SigningKeys.List(ctx, tenantID, registryID)
	}
}
