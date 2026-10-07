package api

import (
	"context"
	"log/slog"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// detailAgeTimeout bounds what the detail screen waits for an upstream to
// state a publish time: the page is useful without it.
const detailAgeTimeout = 8 * time.Second

// releaseAgeStatus is artifactDetail.ReleaseAge's shape: how the minimum
// release age policy treats this artifact. Omitted for a caller without
// governance:read, since it discloses the organization's policy.
type releaseAgeStatus struct {
	// State is "allowed", "blocked", "unknown", "no_policy", "locked",
	// "not_applicable" or "error".
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	// PolicyDays is the effective minimum age; omitted without a policy.
	PolicyDays  *float64   `json:"policy_days,omitempty"`
	AvailableAt *time.Time `json:"available_at,omitempty"`
	// Blocked is true when the policy stops the download.
	Blocked bool `json:"blocked"`
	// Waived says why a too-new version is allowed anyway.
	Waived string `json:"waived,omitempty"`
} //@name ReleaseAgeStatus

// releaseTarget finds the adapter and artifact to ask about a cached
// record's publish time: the mirror registry that fetched it. mirror is false
// for a hosted registry or a since-removed mirror, which the policy has
// nothing to say about; a mirror whose ecosystem states no release times has
// mirror true and a nil adapter.
func releaseTarget(ctx context.Context, deps Deps, tenantID string, rec catalog.Record) (adapter registry.Adapter, art registry.Artifact, mirror bool) {
	art = registry.Artifact{Ecosystem: rec.Ecosystem, Name: rec.Name, Version: rec.Version, Path: rec.Path}
	if rec.UpstreamID == "" || deps.Registries == nil {
		if deps.Registry == nil {
			return nil, art, false
		}
		adapter, _ = deps.Registry.Adapter(rec.Ecosystem)
		return adapter, art, adapter != nil
	}
	reg, err := deps.Registries.Get(ctx, tenantID, rec.UpstreamID)
	if err != nil || reg.Kind != registries.KindMirror {
		return nil, art, false
	}
	art.RegistryID, art.UpstreamCredentialID = reg.ID, reg.UpstreamCredentialID
	adapter, _ = mirrorReleaseAdapter(deps, reg)
	return adapter, art, true
}

// mirrorReleaseAdapter builds reg's mirror adapter the way its handler does.
func mirrorReleaseAdapter(deps Deps, reg registries.Registry) (registry.Adapter, bool) {
	switch reg.Ecosystem {
	case registries.NPM:
		if a, _, ok := npmMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case registries.PyPI:
		if a, ok := pypiMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case registries.Maven:
		if a, ok := mavenMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case registries.Go:
		if a, ok := goMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case registries.Cargo:
		if a, ok := cargoMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case registries.RubyGems:
		if a, ok := rubygemsMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case registries.Composer:
		if a, ok := composerMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case registries.NuGet:
		if a, ok := newNugetMirror(deps).adapter(auth.Principal{}, reg); ok {
			return a, true
		}
	}
	return nil, false
}

// releaseAgeForDetail is artifactDetail.ReleaseAge's builder, and releasedAt
// the upstream publish time for artifactDetail.ReleasedAt (zero when it is
// not known). The time is shown to every caller and needs no licence, so when
// the policy checker did not read it (no policy, unlicensed) it is read here.
// Neither fails the page: a lookup that cannot finish is "error" and no date.
func releaseAgeForDetail(ctx context.Context, deps Deps, principal auth.Principal, tenantID string, rec catalog.Record, withPolicy bool) (status *releaseAgeStatus, releasedAt time.Time) {
	if deps.Gateway == nil {
		return nil, time.Time{}
	}
	adapter, art, mirror := releaseTarget(ctx, deps, tenantID, rec)
	if !mirror {
		return nil, time.Time{}
	}
	if adapter == nil {
		if withPolicy {
			return &releaseAgeStatus{State: string(cache.AgeNotApplicable)}, time.Time{}
		}
		return nil, time.Time{}
	}
	ctx, cancel := context.WithTimeout(ctx, detailAgeTimeout)
	defer cancel()
	principal.TenantID = tenantID

	var ex cache.AgeExplanation
	if withPolicy {
		var err error
		ex, err = deps.Gateway.ExplainAge(ctx, principal, art, adapter)
		if err != nil {
			slog.WarnContext(ctx, "release age check failed for detail page", "ecosystem", rec.Ecosystem, "name", rec.Name, "err", err)
			status = &releaseAgeStatus{State: "error", Reason: "release age check temporarily unavailable"}
		} else {
			status = explanationStatus(ex)
		}
	}
	releasedAt = ex.ReleasedAt
	if releasedAt.IsZero() && ctx.Err() == nil {
		if at, found := deps.Gateway.ReleasedAt(ctx, principal, art, adapter); found {
			releasedAt = at
		}
	}
	return status, releasedAt
}

func explanationStatus(ex cache.AgeExplanation) *releaseAgeStatus {
	s := &releaseAgeStatus{State: string(ex.State), Reason: ex.Reason, Blocked: ex.Blocked, Waived: ex.Waived}
	if ex.PolicyAge > 0 {
		days := ex.PolicyAge.Hours() / 24
		s.PolicyDays = &days
	}
	if !ex.AvailableAt.IsZero() && ex.State == cache.AgeBlocked {
		at := ex.AvailableAt
		s.AvailableAt = &at
	}
	return s
}
