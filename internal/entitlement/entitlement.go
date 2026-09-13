// Package entitlement is the seam between what a deployment is configured
// to allow (Organization.MaxTenants, Tenant.MaxUpstreams, and which
// enterprise-only features are wired in) and what it's actually licensed
// to use. OSS never has anything to check against — Static is the only
// implementation here. A real, license-key-checked Checker is an
// enterprise-only capability — see the architecture doc's "Extending
// kurra" section.
package entitlement

import "context"

// Feature names an enterprise-only capability that can be turned on or
// off per license, independent of whether the code for it is compiled in
// (an unlicensed enterprise binary still has the code — HasFeature is
// what stops it acting on it).
type Feature string

const (
	// FeatureSSO gates SAML/OIDC login (enterprise/sso). See
	// the architecture doc.
	FeatureSSO Feature = "sso"
	// FeatureAdvancedRBAC gates org-level roles (enterprise/orgrbac) and
	// per-upstream RBAC/IP allowlisting (enterprise/upstreamaccess).
	FeatureAdvancedRBAC Feature = "advanced_rbac"
	// FeatureArtifactGovernance gates manual artifact block/quarantine
	// overrides (enterprise/artifactgovernance) — see
	// cache.BlocklistChecker's doc.
	FeatureArtifactGovernance Feature = "artifact_governance"
	// FeatureSBOM gates automatic SBOM generation for docker/helm
	// artifacts (enterprise/sbom) — see the SBOM design and
	// cache.SBOMTrigger's doc.
	FeatureSBOM Feature = "sbom"
	// FeatureCustomRoles gates a tenant creating, editing, or deleting its
	// own custom RBAC role (enterprise/customroles) — see
	// the RBAC model review's decision 11. Deliberately
	// separate from FeatureAdvancedRBAC: they gate genuinely different
	// capabilities (org-level roles + per-upstream IP/token scoping, vs.
	// tenant-defined permission bundles), and starting as two
	// independently-licensable flags is the reversible direction.
	FeatureCustomRoles Feature = "custom_roles"
	// FeatureTyposquatDetection gates fast-path typo-squatting/name-abuse
	// detection on package requests (enterprise/typosquat) — see
	// the typosquatting design. Unlike FeatureAdvancedRBAC's (used by
	// enterprise/upstreamaccess.Checker) "always wired in, gate lives
	// inside the Checker" posture, this one
	// also decides whether cmd/kurra wires cache.Gateway.Reputation in at
	// all (see cmd/kurra/typosquat_enterprise.go) — but the same
	// per-organization HasFeature check still runs inside
	// enterprise/typosquat.Checker.Check on every request, since a single
	// process serves many organizations and only some may be licensed for
	// it.
	FeatureTyposquatDetection Feature = "typosquat_detection"
	// FeaturePrivateRegistry gates kurra acting as origin for a tenant's
	// own packages — npm publish (enterprise/npmpublish) and the virtual
	// Helm registry (enterprise/helmvirtual) — as opposed to the
	// pull-through cache, which every tier gets regardless of license.
	// Gates only the mutating half of each (publish/unpublish, create/
	// delete/push): a downgraded organization keeps serving whatever it
	// already published while licensed, same posture as FeatureSBOM
	// leaving already-generated documents visible. See
	// the edition tiering plan.
	FeaturePrivateRegistry Feature = "private_registry"
)

// Limits are ceilings a license offers, overriding the Organization/
// Tenant row's own configured value. Zero means "no override — defer to
// whatever's already configured on the row" — a Checker only overrides
// when it has a licensed value to offer, so an unlicensed deployment
// behaves exactly as if entitlement didn't exist.
type Limits struct {
	MaxTenants   int
	MaxUpstreams int
}

// Checker resolves what a deployment is currently entitled to for a
// given organization. Every method must be safe to call on every
// request — implementations that parse/verify a license do so once and
// cache the result, not per call.
type Checker interface {
	// LimitsFor returns the license's override for organizationID, if
	// any. A zero field means "no override."
	LimitsFor(ctx context.Context, organizationID string) (Limits, error)
	// HasFeature reports whether organizationID's license includes
	// feature. Always false under Static.
	HasFeature(ctx context.Context, organizationID string, feature Feature) (bool, error)
}

// Static is the OSS default: there is no license to check, ever.
// LimitsFor always defers (returns a zero Limits); HasFeature always
// returns false. Callers can treat entitlement.Checker as never nil —
// this exists so they never need to.
type Static struct{}

func (Static) LimitsFor(ctx context.Context, organizationID string) (Limits, error) {
	return Limits{}, nil
}

func (Static) HasFeature(ctx context.Context, organizationID string, feature Feature) (bool, error) {
	return false, nil
}

var _ Checker = Static{}
