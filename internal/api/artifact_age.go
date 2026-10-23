package api

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	apkregistry "github.com/kurra-dev/kurra/internal/registry/apk"
	aptregistry "github.com/kurra-dev/kurra/internal/registry/apt"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
	rpmregistry "github.com/kurra-dev/kurra/internal/registry/rpm"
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
	// FirstSeenAt is when this registry first saw the version; set when
	// Floored.
	FirstSeenAt *time.Time `json:"first_seen_at,omitempty"`
	// Floored is true when the age counts from FirstSeenAt because the
	// upstream's publish time is one a publisher can choose.
	Floored bool `json:"floored,omitempty"`
	// Blocked is true when the policy stops the download.
	Blocked bool `json:"blocked"`
	// Waived says why a too-new version is allowed anyway.
	Waived string `json:"waived,omitempty"`
} //@name ReleaseAgeStatus

// releaseTarget finds the adapter and artifact to ask about a cached
// record's publish time: the mirror registry that fetched it. mirror is false
// for a hosted registry, a since-removed mirror, or a row that names no mirror,
// which the policy has nothing to say about (never the ecosystem's public
// registry: the row did not come from it); a mirror whose ecosystem states no
// release times has mirror true and a nil adapter.
func releaseTarget(ctx context.Context, deps Deps, tenantID string, rec catalog.Record) (adapter registry.Adapter, art registry.Artifact, mirror bool) {
	reg, art, mirror := mirrorRegistry(ctx, deps, tenantID, rec)
	if !mirror {
		return nil, art, false
	}
	adapter, _ = mirrorReleaseAdapter(deps, reg)
	return adapter, art, true
}

// mirrorRegistry finds the mirror registry that fetched a cached record, and
// the artifact to ask its adapter about. mirror is false for a hosted registry,
// a since-removed mirror, or a row that names no mirror.
func mirrorRegistry(ctx context.Context, deps Deps, tenantID string, rec catalog.Record) (reg registries.Registry, art registry.Artifact, mirror bool) {
	art = registry.Artifact{Ecosystem: rec.Ecosystem, Name: rec.Name, Version: rec.Version, Path: rec.Path}
	if rec.MirrorID() == "" || deps.Registries == nil {
		return registries.Registry{}, art, false
	}
	reg, err := deps.Registries.Get(ctx, tenantID, rec.MirrorID())
	if err != nil || reg.Kind != registries.KindMirror {
		return registries.Registry{}, art, false
	}
	art.RegistryID, art.UpstreamCredentialID = reg.ID, reg.UpstreamCredentialID
	return reg, art, true
}

// mirrorVerifierAdapter builds the adapter that judges reg's cached files
// against what its upstream publishes. It is mirrorReleaseAdapter's set plus the
// ecosystems that have no release time but do have something to verify.
func mirrorVerifierAdapter(deps Deps, reg registries.Registry) (registry.Adapter, bool) {
	if a, ok := mirrorReleaseAdapter(deps, reg); ok {
		return a, true
	}
	switch reg.Ecosystem {
	case ecosystem.RPM:
		if strings.TrimSpace(reg.UpstreamURL) == "" {
			return nil, false
		}
		a := rpmregistry.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient)
		a.Keys = mirrorKeyProvider(deps, reg)
		return a, true
	case ecosystem.Docker, ecosystem.Helm:
		if mode, _ := registries.AddressingFor(reg.Ecosystem, reg.Settings); mode != registries.AddressingHostname {
			// A classic Helm repository, not an OCI registry: its chart
			// provenance is verified by the helmrepo adapter, as the wire does.
			if a, ok := helmMirrorAdapter(deps, reg); ok {
				return a, true
			}
			return nil, false
		}
		m, ok := ociMirrorOf(reg)
		if !ok {
			return nil, false
		}
		a := ociAdapterFactory(m.ecosystem, m.host)
		if real, ok := a.(*ociregistry.Adapter); ok {
			if deps.UpstreamHTTPClient != nil {
				real.Client = deps.UpstreamHTTPClient
			}
			real.Scheme = m.scheme
			real.Keys = mirrorKeyProvider(deps, reg)
		}
		return a, true
	case ecosystem.Apt:
		if strings.TrimSpace(reg.UpstreamURL) == "" {
			return nil, false
		}
		// Enough to say whether a cached package has a record; judging one
		// needs the request's gateway access (bindAptVerification).
		a := aptregistry.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient)
		a.Keys = mirrorKeyProvider(deps, reg)
		return a, true
	case ecosystem.Apk:
		if strings.TrimSpace(reg.UpstreamURL) == "" {
			return nil, false
		}
		a := apkregistry.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient)
		a.Keys = mirrorKeyProvider(deps, reg)
		return a, true
	}
	return nil, false
}

// mirrorReleaseAdapter builds reg's mirror adapter the way its handler does.
func mirrorReleaseAdapter(deps Deps, reg registries.Registry) (registry.Adapter, bool) {
	switch reg.Ecosystem {
	case ecosystem.NPM:
		if a, _, ok := npmMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case ecosystem.PyPI:
		if a, ok := pypiMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case ecosystem.Maven:
		if a, ok := mavenMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case ecosystem.Go:
		if a, ok := goMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case ecosystem.Cargo:
		if a, ok := cargoMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case ecosystem.RubyGems:
		if a, ok := rubygemsMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case ecosystem.Composer:
		if a, ok := composerMirrorAdapter(deps, reg); ok {
			return a, true
		}
	case ecosystem.NuGet:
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
	if ex.Floored && !ex.FirstSeenAt.IsZero() {
		at := ex.FirstSeenAt
		s.FirstSeenAt, s.Floored = &at, true
	}
	return s
}
