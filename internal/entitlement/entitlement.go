// Package entitlement is the seam between what a deployment is configured
// to allow (Organization.MaxTenants, Tenant.MaxUpstreams, and which
// enterprise-only features are wired in) and what it's actually licensed
// to use. OSS never has anything to check against — Static is the only
// implementation here. A real, license-key-checked Checker is an
// enterprise-only capability.
package entitlement

import "context"

// Feature names an enterprise-only capability that can be turned on or
// off per license, independent of whether the code for it is compiled in
// (an unlicensed enterprise binary still has the code — HasFeature is
// what stops it acting on it).
type Feature string

const (
	// FeatureSSO gates SAML/OIDC login (enterprise/sso).
	FeatureSSO Feature = "sso"
	// FeatureAdvancedRBAC gates assigning the auditor and viewer
	// organization roles (internal/orgaccess; owner needs no licence) and
	// per-upstream RBAC/IP allowlisting (enterprise/upstreamaccess).
	FeatureAdvancedRBAC Feature = "advanced_rbac"
	// FeatureArtifactGovernance gates manual artifact block
	// overrides (enterprise/artifactgovernance) — see
	// cache.BlocklistChecker's doc.
	FeatureArtifactGovernance Feature = "artifact_governance"
	// FeatureAdvisoryBlock gates automatic advisory-driven
	// block verdicts (enterprise/advisoryblock), computed
	// from npm's own advisory data against a tenant's configured severity
	// thresholds. Deliberately a separate flag from
	// FeatureArtifactGovernance — same "why separate" reasoning as
	// FeatureCustomRoles/FeatureAdvancedRBAC just above: this is an
	// automated, criteria-driven verdict computed off advisory data, while
	// FeatureArtifactGovernance is a manual admin decision with nothing to
	// do with scanning; an organization may license one without the
	// other, and both cache.BlocklistChecker implementations can be
	// composed together regardless.
	FeatureAdvisoryBlock Feature = "advisory_block"
	// FeatureOSVProactiveSync gates the background OSV
	// (https://osv.dev) ingestion engine (enterprise/osvingest) — the
	// bootstrap/delta-sync River jobs that proactively keep
	// internal/osv.Store populated for an ecosystem, independent of any
	// pull-through traffic. Deliberately separate from
	// internal/osv itself, which is OSS-core: this flag gates only the
	// background fetch/write volume (bandwidth, DB writes with no
	// per-request trigger), not the underlying data model or Store,
	// which every organization reads from once populated. The synced data
	// is shared by the whole deployment, so the engine runs only when
	// DeploymentHasFeature grants this, and then for every supported
	// ecosystem; an organization's own HasFeature answer does not switch it
	// on.
	FeatureOSVProactiveSync Feature = "osv_proactive_sync"
	// FeatureSBOM gates automatic SBOM generation for docker/helm
	// artifacts (enterprise/sbom).
	FeatureSBOM Feature = "sbom"
	// FeatureCustomRoles gates a tenant creating, editing, or deleting its
	// own custom RBAC role (enterprise/customroles). Deliberately
	// separate from FeatureAdvancedRBAC: they gate genuinely different
	// capabilities (org-level roles + per-upstream IP/token scoping, vs.
	// tenant-defined permission bundles).
	FeatureCustomRoles Feature = "custom_roles"
	// FeatureTyposquatDetection gates fast-path typo-squatting/name-abuse
	// detection on package requests (enterprise/typosquat). Unlike
	// FeatureAdvancedRBAC's (used by enterprise/upstreamaccess.Checker)
	// "always wired in, gate lives inside the Checker" posture, this one
	// also decides whether cmd/kurra wires cache.Gateway.Reputation in at
	// all (see cmd/kurra/typosquat_enterprise.go) — but the same
	// per-organization HasFeature check still runs inside
	// enterprise/typosquat.Checker.Check on every request, since a single
	// process serves many organizations and only some may be licensed for
	// it.
	FeatureTyposquatDetection Feature = "typosquat_detection"
	// FeaturePrivateRegistry gates kurra acting as origin for a tenant's
	// own packages — the enterprise publish paths — as opposed to the
	// pull-through cache, which every tier gets regardless of license.
	// Gates only the mutating half of each (publish/unpublish, create/
	// delete/push): a downgraded organization keeps serving whatever it
	// already published while licensed, same posture as FeatureSBOM
	// leaving already-generated documents visible.
	FeaturePrivateRegistry Feature = "private_registry"
	// FeatureHostedRegistry gates creating a hosted registry (kurra as the
	// origin of a tenant's own packages) and publishing to or deleting
	// from one. Reading, removing, restoring and purging hosted
	// registries stay available when the license lapses, so a downgraded
	// organization can still serve and clean up what it already has.
	FeatureHostedRegistry Feature = "hosted_registry"
	// FeatureDistributedRuntime gates whether an organization's tenant
	// rate limiting (enterprise/ratelimit) and Docker Hub quota tracking
	// (enterprise/quota) get the Valkey-backed implementation — correct
	// across every HA replica instead of the always-present in-process
	// fallback (each replica enforces its own view; weaker
	// under multi-replica HA, but never absent). Deliberately does NOT
	// cover two adjacent things that look similar but aren't org-scoped
	// resources: upstream rate limiting protects a shared third-party
	// registry from kurra's aggregate traffic across every tenant at
	// once, not any one organization's own budget; session storage
	// (enterprise/session) can't know which organization a cookie
	// belongs to until after the very lookup that would need gating —
	// the plaintext session id is opaque, org id is a lookup result, not
	// an input. Both stay a deployment-wide KURRA_VALKEY_ADDR choice,
	// same as before this flag existed.
	FeatureDistributedRuntime Feature = "distributed_runtime"
	// FeatureSLSAProvenance gates verifying a tenant-supplied SLSA/in-toto
	// build-provenance bundle for the tenant's own self-produced artifacts
	// (enterprise/provenance) — the tenant's own CI already produced this
	// (a GitHub Actions attestation, `npm publish --provenance`, `twine
	// upload` under PEP 740, a Maven `.sigstore.json` sibling); kurra only
	// verifies it, never signs a build itself. Gates only the write half
	// (ingesting/verifying a new bundle): a downgraded organization keeps
	// serving whatever was already recorded while licensed, same posture
	// as FeatureSBOM/FeaturePrivateRegistry leaving already-generated/
	// published content visible.
	FeatureSLSAProvenance Feature = "slsa_provenance"
	// FeatureLicenseCompliance gates per-tenant SPDX license allow/deny
	// enforcement (enterprise/licensecompliance).
	FeatureLicenseCompliance Feature = "license_compliance"
	// FeaturePrivateNetworkAllowlist gates an organization defining
	// private-network CIDR/hostname prefixes excluded from
	// internal/netguard's default SSRF block (enterprise/netallowlist).
	// Self-hosted only: unlike every other feature in this list, a Checker
	// granting an SSRF bypass rather than gating a feature/limit must fail
	// CLOSED when unlicensed, and enterprise/saas's Checker hard-denies
	// this one unconditionally regardless of subscription tier. On
	// kurra's own SaaS the private address space in scope is kurra-dev's
	// own shared VPC, not the customer's, so the premise this feature
	// exists for ("except your own private network") doesn't hold there.
	FeaturePrivateNetworkAllowlist Feature = "private_network_allowlist"
	// FeatureAuditExport gates bulk CSV/NDJSON download of a tenant's or
	// organization's durable audit trail (enterprise/auditexport) — the
	// "give the auditor a file" capability. Deliberately separate from
	// ordinary audit-trail visibility (the paginated GET .../audit-events
	// read path is OSS-core, gated only by the audit:read RBAC
	// permission, unconditionally): every tier can already see its own
	// audit trail in the console; this flag gates only the bulk-export
	// capability compliance evidence-gathering needs.
	FeatureAuditExport Feature = "audit_export"
	// FeatureWorkloadIdentity gates CI workload-identity token exchange
	// (enterprise/workloadidentity) — a GitHub Actions workflow trading
	// its GitHub-issued OIDC id_token for a short-lived, org-trust-
	// -policy-scoped kurra token, with no long-lived kurra credential
	// ever stored in CI. Gates the whole feature, not just additional
	// providers beyond GitHub Actions: unlike FeatureSSO (an OSS
	// baseline of "Sign in with GitHub" that enterprise layers more
	// IdPs on top of), there is no OSS-tier workload-identity provider —
	// "expiring, audience-bound, audit-logged CI credentials" is itself
	// the compliance sell this feature exists for, not a baseline-tier
	// convenience. See the workload identity design's "Product
	// decision" section.
	FeatureWorkloadIdentity Feature = "workload_identity"
	// FeatureMinimumAge gates the minimum release age policy
	// (enterprise/minage): an organization or tenant refuses a version
	// until it has been published for a configured number of days. Like
	// FeatureTyposquatDetection, the check runs per organization inside
	// the enterprise Checker on every request, since one process serves
	// organizations with different licenses. The settings keys live in
	// OSS (internal/tenancy) but have no effect without this feature.
	FeatureMinimumAge Feature = "minimum_age"
	// FeatureRegistrySignatures gates the registry signature policy
	// (enterprise/registrysignature): an organization or tenant verifies the
	// signatures an upstream registry attaches to its metadata before
	// serving a version. Checked per organization inside the enterprise
	// Checker on every request, like FeatureMinimumAge. The settings keys
	// live in OSS (internal/tenancy) but have no effect without this
	// feature.
	FeatureRegistrySignatures Feature = "registry_signatures"
)

// Limits are ceilings a license offers, overriding the Organization/
// Tenant row's own configured value. Zero means "no override — defer to
// whatever's already configured on the row" — a Checker only overrides
// when it has a licensed value to offer, so an unlicensed deployment
// behaves exactly as if entitlement didn't exist.
type Limits struct {
	MaxTenants   int
	MaxUpstreams int
	// MaxMembers is the seat limit across an organization's tenants (see
	// Organization.MaxMembers). Zero defers to the organization row,
	// whose own zero means unlimited.
	MaxMembers int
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

// DeploymentChecker is implemented by a Checker that can say whether the
// deployment as a whole is licensed for a feature, as opposed to one
// organization in it. Work with one shared effect for every organization
// (such as proactive OSV sync) checks this, never HasFeature for some
// organization.
type DeploymentChecker interface {
	DeploymentHasFeature(ctx context.Context, feature Feature) (bool, error)
}

// DeploymentHasFeature reports whether c licenses feature for the whole
// deployment. A Checker that does not implement DeploymentChecker is
// treated as unlicensed.
func DeploymentHasFeature(ctx context.Context, c Checker, feature Feature) (bool, error) {
	dc, ok := c.(DeploymentChecker)
	if !ok {
		return false, nil
	}
	return dc.DeploymentHasFeature(ctx, feature)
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

func (Static) DeploymentHasFeature(ctx context.Context, feature Feature) (bool, error) {
	return false, nil
}

var (
	_ Checker           = Static{}
	_ DeploymentChecker = Static{}
)
