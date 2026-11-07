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

// EcosystemDisabled reports whether tenantID's effective settings disable
// ecosystem. A settings lookup that fails reports false: a hiccup must not
// start blocking an ecosystem nobody disabled.
func (g *Gateway) EcosystemDisabled(ctx context.Context, tenantID, ecosystem string) bool {
	if g.Settings == nil {
		return false
	}
	effective, err := g.Settings.EffectiveSettings(ctx, tenantID)
	return err == nil && IsEcosystemDisabled(effective, ecosystem)
}

// checkEcosystemEnabled refuses an artifact whose ecosystem the tenant's
// effective settings disable.
func (g *Gateway) checkEcosystemEnabled(ctx context.Context, principal auth.Principal, art registry.Artifact) error {
	if g.EcosystemDisabled(ctx, principal.TenantID, art.Ecosystem) {
		return &ErrEcosystemDisabled{Ecosystem: art.Ecosystem}
	}
	return nil
}
