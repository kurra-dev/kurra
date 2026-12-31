package api

import (
	"context"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/settings"
)

// advisoryCheckStatus is the tenant's advisory blocking policy, so a page can
// say why a version has no advisory verdict.
type advisoryCheckStatus struct {
	// Enabled is whether advisory blocking is on for the tenant. While it is
	// off, a stored verdict is not a check against the tenant's thresholds.
	Enabled bool `json:"enabled"`
	// FirstPull is whether a version is also checked on its first pull,
	// before it is cached; otherwise it is checked on the next periodic pass.
	FirstPull bool `json:"first_pull"`
} //@name AdvisoryCheckStatus

// advisoryCheckForDetail reads the tenant's effective settings; nil when the
// organization is not licensed for advisory blocking, whose settings then
// decide nothing, or when they cannot be read.
func advisoryCheckForDetail(ctx context.Context, deps Deps, principal auth.Principal, tenantID string) *advisoryCheckStatus {
	if deps.Gateway == nil || deps.Gateway.Settings == nil || deps.Entitlement == nil {
		return nil
	}
	licensed, err := deps.Entitlement.HasFeature(ctx, principal.OrganizationID, entitlement.FeatureAdvisoryBlock)
	if err != nil {
		slog.WarnContext(ctx, "advisory check entitlement lookup failed for detail page", "err", err)
		return nil
	}
	if !licensed {
		return nil
	}
	s, err := deps.Gateway.Settings.EffectiveSettings(ctx, tenantID)
	if err != nil {
		slog.WarnContext(ctx, "advisory check settings lookup failed for detail page", "err", err)
		return nil
	}
	enabled, _ := s[settings.KeyAdvisoryBlockEnabled].(bool)
	firstPull, _ := s[settings.KeyAdvisoryBlockFirstPull].(bool)
	return &advisoryCheckStatus{Enabled: enabled, FirstPull: firstPull}
}
