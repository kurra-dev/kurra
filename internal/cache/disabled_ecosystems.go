package cache

import (
	"context"
	"fmt"
	"slices"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/settings"
)

// IsEcosystemDisabled reads an EffectiveSettings map for:
//
//	settings["disabled_ecosystems"] = ["npm", "pypi", ...]
//
// so an org can block adoption of an ecosystem tenant-wide (or, since
// organization settings already override a tenant's own per key —
// tenancy.EffectiveSettings — org-wide) until it's been reviewed, without
// waiting on a code change. Deliberately a denylist, not an allowlist:
// every ecosystem stays reachable by default, matching every existing
// tenant's behavior before this setting existed. Malformed/unset
// resolves to "not disabled" — the safe default for something that fails
// open into "already worked this way."
func IsEcosystemDisabled(effective map[string]any, ecosystem string) bool {
	return slices.Contains(settings.StringList(effective, settings.KeyDisabledEcosystems), ecosystem)
}

// ErrEcosystemDisabled is returned when the tenant's settings disable the
// artifact's ecosystem.
type ErrEcosystemDisabled struct{ Ecosystem string }

func (e *ErrEcosystemDisabled) Error() string {
	return fmt.Sprintf("cache: ecosystem %s is disabled for this tenant", e.Ecosystem)
}

// checkEcosystemEnabled refuses an artifact whose ecosystem the tenant's
// effective settings disable. A settings lookup that fails allows: a hiccup
// must not start blocking an ecosystem nobody disabled.
func (g *Gateway) checkEcosystemEnabled(ctx context.Context, principal auth.Principal, art registry.Artifact) error {
	if g.Settings == nil {
		return nil
	}
	effective, err := g.Settings.EffectiveSettings(ctx, principal.TenantID)
	if err != nil {
		return nil
	}
	if IsEcosystemDisabled(effective, art.Ecosystem) {
		return &ErrEcosystemDisabled{Ecosystem: art.Ecosystem}
	}
	return nil
}
