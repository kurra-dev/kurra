package rbac

// Permission is a fine-grained, fixed action grant's key — e.g.
// "users:write". This exists purely for Go-side type safety (a typo in a
// permission string is a compile error, not a silent always-deny or
// always-allow bug at some call site; a string literal is not covered by
// the compiler, so TestNoCatalogKeyLiterals rejects one) — the DB/wire representation
// (resource:action) is the same string, and every constant below's value
// is exactly the seeded permissions.key it names.
type Permission string

// String returns the key, so a constant formats and converts to a plain
// string where the auth types want one (messages, token scopes, fixtures).
func (p Permission) String() string { return string(p) }

// Naming convention: PascalCase each `:`/`_`-separated segment of the
// catalog key, concatenate, prefix "Permission" — e.g.
// registries:hard_delete -> PermissionRegistriesHardDelete. Each key's
// classification lives in catalog.go.
const (
	// Core (OSS)
	PermissionUsersRead      Permission = "users:read"
	PermissionUsersWrite     Permission = "users:write"
	PermissionSessionsRevoke Permission = "sessions:revoke"
	PermissionTokensWrite    Permission = "tokens:write"
	// PermissionTokensSelf gates minting one's own personal tokens.
	PermissionTokensSelf       Permission = "tokens:self"
	PermissionUsageRead        Permission = "usage:read"
	PermissionSettingsRead     Permission = "settings:read"
	PermissionSettingsWrite    Permission = "settings:write"
	PermissionCredentialsRead  Permission = "credentials:read"
	PermissionCredentialsWrite Permission = "credentials:write"
	PermissionArtifactsRead    Permission = "artifacts:read"
	PermissionOCIImagesRead    Permission = "oci_images:read"
	PermissionBucketRead       Permission = "bucket:read"
	PermissionBucketWrite      Permission = "bucket:write"
	// PermissionBucketTest gates testing the stored bucket credentials,
	// which makes an outbound request.
	PermissionBucketTest       Permission = "bucket:test"
	PermissionOrgTenantsRead   Permission = "org_tenants:read"
	PermissionOrgTenantsWrite  Permission = "org_tenants:write"
	PermissionOrgSettingsRead  Permission = "org_settings:read"
	PermissionOrgSettingsWrite Permission = "org_settings:write"
	PermissionEntitlementsRead Permission = "entitlements:read"
	PermissionOCIPublish       Permission = "oci:publish"
	PermissionNPMPublish       Permission = "npm:publish"
	PermissionMavenPublish     Permission = "maven:publish"
	PermissionNuGetPublish     Permission = "nuget:publish"
	PermissionCargoPublish     Permission = "cargo:publish"
	PermissionPyPIPublish      Permission = "pypi:publish"
	PermissionRubyGemsPublish  Permission = "rubygems:publish"

	// Enterprise
	PermissionGovernanceRead  Permission = "governance:read"
	PermissionGovernanceWrite Permission = "governance:write"
	PermissionSBOMRead        Permission = "sbom:read"
	PermissionSBOMRetry       Permission = "sbom:retry"
	// PermissionProvenanceRead/Write gate SLSA/in-toto build-provenance
	// verification for a tenant's self-produced artifacts
	// (enterprise/provenance) — read is granted broadly (informational,
	// like sbom:read, not an enforcement decision the way governance:read
	// is), write only to security_manager/admin, like sbom:retry.
	PermissionProvenanceRead  Permission = "provenance:read"
	PermissionProvenanceWrite Permission = "provenance:write"
	// PermissionAuditRead gates read access to a tenant's durable audit
	// trail (internal/audit) — GET .../audit-events. Follows
	// governance:read's restrictive posture, not provenance:read's
	// broad one: audit-trail visibility is a compliance-sensitive surface
	// reserved for auditor (plus admin/security_manager), not granted to
	// reader/publisher just because the key happens to end in `:read`.
	PermissionAuditRead Permission = "audit:read"
	// PermissionOrgAuditRead gates the organization's audit trail and
	// activity feed, and their exports; audit:read covers one tenant's.
	PermissionOrgAuditRead Permission = "org_audit:read"
	// PermissionOrgJobsRead/Write gate the background job admin routes:
	// inspecting queues and jobs, and retrying, cancelling, running or
	// pausing them.
	PermissionOrgJobsRead  Permission = "org_jobs:read"
	PermissionOrgJobsWrite Permission = "org_jobs:write"
	// PermissionOrgSecurityRead gates the organization-wide security views,
	// such as every tenant's blocked packages.
	PermissionOrgSecurityRead     Permission = "org_security:read"
	PermissionOrgMembershipsRead  Permission = "org_memberships:read"
	PermissionOrgMembershipsWrite Permission = "org_memberships:write"
	PermissionSSOConnectionsRead  Permission = "sso_connections:read"
	PermissionSSOConnectionsWrite Permission = "sso_connections:write"
	PermissionUpstreamAccessWrite Permission = "upstream_access:write"
	// PermissionLicensePolicyRead/Write gate a tenant's SPDX license
	// allow/deny policy (enterprise/licensecompliance) — same restrictive
	// posture as governance:read/write: read is admin/security_manager/
	// auditor, write is admin/security_manager only, NOT granted to
	// reader/publisher.
	PermissionLicensePolicyRead  Permission = "license_policy:read"
	PermissionLicensePolicyWrite Permission = "license_policy:write"
	// PermissionNetworkAllowlistRead/Write gate an organization's
	// private-network SSRF-bypass allowlist (internal/netallowlist) —
	// own dedicated permission rather than folding into
	// PermissionOrgSettingsWrite, matching PermissionUpstreamAccessWrite's
	// precedent of a dedicated permission per security-relevant
	// capability. Org-scoped, so only an organization role grants it:
	// owner writes, auditor reads, and no tenant role sees an SSRF bypass
	// configured, let alone changes it.
	PermissionNetworkAllowlistRead  Permission = "network_allowlist:read"
	PermissionNetworkAllowlistWrite Permission = "network_allowlist:write"
	// PermissionWorkloadIdentityRead/Write gate a tenant's CI
	// workload-identity trust policies (enterprise workloadidentity): which
	// repo/ref/environment claims from a provider like GitHub Actions are
	// exchanged for a token of one of the tenant's service principals.
	// Admin writes; admin, security_manager and auditor read. Writing also
	// needs service_principals:write, since a policy mints that principal's
	// tokens. Neither gates the exchange endpoint itself, which is
	// unauthenticated by necessity and gated by
	// entitlement.FeatureWorkloadIdentity plus a matching policy.
	PermissionWorkloadIdentityRead  Permission = "workload_identity:read"
	PermissionWorkloadIdentityWrite Permission = "workload_identity:write"
	// PermissionOrgWorkloadIdentityRead lists every tenant's trust policies
	// across the organization, read-only; held by the owner and auditor
	// organization roles.
	PermissionOrgWorkloadIdentityRead Permission = "org_workload_identity:read"

	// Gates enterprise/customroles' /tenants/:tenant_id/roles admin API
	// (list vs. create/edit/delete a tenant's own custom role); a separate
	// concern from entitlement.FeatureCustomRoles, which gates whether the
	// write half of that API is *licensed*, checked inline in the handler
	// on top of this permission check — a deliberately stronger gate than
	// most enterprise features get, since an unlicensed tenant creating a
	// working custom role is a real bypass, not just an inert
	// configuration.
	PermissionRolesRead  Permission = "roles:read"
	PermissionRolesWrite Permission = "roles:write"

	// Organization/Tenant CRUD — gates GET/PUT on an
	// organization record and GET/PUT/DELETE on a tenant record, distinct from org_settings:*/
	// settings:* (their settings sub-resource) and org_tenants:write
	// (creating a tenant within an organization).
	PermissionOrganizationsRead  Permission = "organizations:read"
	PermissionOrganizationsWrite Permission = "organizations:write"
	PermissionTenantsRead        Permission = "tenants:read"
	PermissionTenantsWrite       Permission = "tenants:write"

	// Registries — a tenant's mirror/hosted registries.
	//
	// PermissionRegistriesRead gates listing and viewing registries.
	// PermissionRegistriesAdmin gates creating, configuring and removing
	// registries, and overriding publish guardrails such as name
	// reservations. PermissionRegistriesHardDelete gates the irreversible
	// purge of a removed registry's content, kept apart so it can be
	// withheld from ordinary admins in a custom role.
	// PermissionServicePrincipalsRead/Write gate a tenant's service
	// principals (machine identities whose tokens belong to no person) and
	// their tokens: listing them, and creating, changing, disabling,
	// deleting them and minting or revoking their tokens.
	PermissionServicePrincipalsRead  Permission = "service_principals:read"
	PermissionServicePrincipalsWrite Permission = "service_principals:write"

	PermissionRegistriesRead       Permission = "registries:read"
	PermissionRegistriesAdmin      Permission = "registries:admin"
	PermissionRegistriesHardDelete Permission = "registries:hard_delete"
	// The delete permission of each ecosystem: the only permission that
	// removes content from a registry of that ecosystem or undoes a yank or
	// unlist (unpublish, yank/unyank, unlist/relist, protocol delete,
	// admin-API removal). <eco>:publish does not imply it. Restoring removed
	// content stays registries:admin; purging stays registries:hard_delete.
	PermissionNPMDelete       Permission = "npm:delete"
	PermissionOCIDelete       Permission = "oci:delete"
	PermissionHelmDelete      Permission = "helm:delete"
	PermissionPyPIDelete      Permission = "pypi:delete"
	PermissionMavenDelete     Permission = "maven:delete"
	PermissionNuGetDelete     Permission = "nuget:delete"
	PermissionGoDelete        Permission = "go:delete"
	PermissionCargoDelete     Permission = "cargo:delete"
	PermissionRubyGemsDelete  Permission = "rubygems:delete"
	PermissionComposerDelete  Permission = "composer:delete"
	PermissionTerraformDelete Permission = "terraform:delete"
	PermissionAptDelete       Permission = "apt:delete"
	PermissionRPMDelete       Permission = "rpm:delete"
	PermissionApkDelete       Permission = "apk:delete"

	// The publish permissions of the remaining ecosystems. Go, Terraform,
	// Composer, RPM, apt and apk clients have no push protocol, so theirs
	// gate admin-API upload endpoints; rpm, apt and apk also gate activating
	// the tenant's signature of the registry's index.
	PermissionHelmPublish      Permission = "helm:publish"
	PermissionGoPublish        Permission = "go:publish"
	PermissionTerraformPublish Permission = "terraform:publish"
	PermissionComposerPublish  Permission = "composer:publish"
	PermissionRPMPublish       Permission = "rpm:publish"
	PermissionAptPublish       Permission = "apt:publish"
	PermissionApkPublish       Permission = "apk:publish"

	// The pull permission of each ecosystem.
	PermissionOCIPull       Permission = "oci:pull"
	PermissionHelmPull      Permission = "helm:pull"
	PermissionNPMPull       Permission = "npm:pull"
	PermissionPyPIPull      Permission = "pypi:pull"
	PermissionMavenPull     Permission = "maven:pull"
	PermissionNuGetPull     Permission = "nuget:pull"
	PermissionGoPull        Permission = "go:pull"
	PermissionCargoPull     Permission = "cargo:pull"
	PermissionRubyGemsPull  Permission = "rubygems:pull"
	PermissionComposerPull  Permission = "composer:pull"
	PermissionTerraformPull Permission = "terraform:pull"
	PermissionAptPull       Permission = "apt:pull"
	PermissionRPMPull       Permission = "rpm:pull"
	PermissionApkPull       Permission = "apk:pull"
	PermissionHomebrewPull  Permission = "homebrew:pull"
)
