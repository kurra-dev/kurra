package cache

import (
	"context"
	"fmt"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/settings"
)

// GovernanceFailClosedKey is the tenant (or organization) setting that makes a
// blocklist lookup which cannot answer refuse the request. The organization's
// value wins when it sets one, like the other opt-in switches.
const GovernanceFailClosedKey = settings.KeyGovernanceFailClosed

// ErrBlocklistUnavailable is returned when the blocklist could not be consulted
// and the tenant has asked for requests to be refused in that case.
type ErrBlocklistUnavailable struct {
	Artifact registry.Artifact
}

func (e *ErrBlocklistUnavailable) Error() string {
	return fmt.Sprintf("cache: governance check unavailable for %s", e.Artifact.CacheKey())
}

// lastKnownSettings is a SettingsResolver that can also say what it last read
// for a tenant.
type lastKnownSettings interface {
	LastKnown(tenantID string) (map[string]any, bool)
}

// governanceFailsClosed reports whether the tenant's settings ask for a
// blocklist lookup that fails to refuse. The posture exists for an outage,
// which is also when the settings read fails, so a failed read holds to what
// the tenant last asked for; a tenant never read before counts as no.
func (g *Gateway) governanceFailsClosed(ctx context.Context, principal auth.Principal) bool {
	if g.Settings == nil {
		return false
	}
	effective, err := g.Settings.EffectiveSettings(ctx, principal.TenantID)
	if err != nil {
		known, ok := g.Settings.(lastKnownSettings)
		if !ok {
			return false
		}
		if effective, ok = known.LastKnown(principal.TenantID); !ok {
			return false
		}
	}
	return settings.Bool(effective, GovernanceFailClosedKey)
}
