package rbac

// Permission is a fine-grained, fixed action grant's key — e.g.
// "upstreams:write". See the RBAC model review's
// decision 15: this exists purely for Go-side type safety (a typo in a
// permission string is now a compile error, not a silent always-deny or
// always-allow bug at some call site) — the DB/wire representation
// (decision 9, resource:action) is unchanged, and every constant below's
// value is exactly the seeded permissions.key it names.
type Permission string

// Naming convention (decision 15): PascalCase each `:`/`_`-separated
// segment of the catalog key, concatenate, prefix "Permission" —
// e.g. helm_registries:charts:write -> PermissionHelmRegistriesChartsWrite.
// Grouping and ordering mirrors the audited catalog in
// the RBAC model review (Core, then Enterprise).
const (
	// Core (OSS)
	PermissionUsersRead        Permission = "users:read"
	PermissionUsersWrite       Permission = "users:write"
	PermissionSessionsRevoke   Permission = "sessions:revoke"
	PermissionTokensRead       Permission = "tokens:read"
	PermissionTokensWrite      Permission = "tokens:write"
	PermissionUsageRead        Permission = "usage:read"
	PermissionSettingsRead     Permission = "settings:read"
	PermissionSettingsWrite    Permission = "settings:write"
	PermissionUpstreamsRead    Permission = "upstreams:read"
	PermissionUpstreamsWrite   Permission = "upstreams:write"
	PermissionCredentialsRead  Permission = "credentials:read"
	PermissionCredentialsWrite Permission = "credentials:write"
	PermissionArtifactsRead    Permission = "artifacts:read"
	PermissionOCIImagesRead    Permission = "oci_images:read"
	PermissionBucketRead       Permission = "bucket:read"
	PermissionBucketWrite      Permission = "bucket:write"
	PermissionOrgTenantsRead   Permission = "org_tenants:read"
	PermissionOrgTenantsWrite  Permission = "org_tenants:write"
	PermissionOrgSettingsRead  Permission = "org_settings:read"
	PermissionOrgSettingsWrite Permission = "org_settings:write"
	PermissionEntitlementsRead Permission = "entitlements:read"
	PermissionOCIPush          Permission = "oci:push"
	PermissionNPMPublish       Permission = "npm:publish"
	PermissionMavenPublish     Permission = "maven:publish"
	PermissionNuGetPublish     Permission = "nuget:publish"
	PermissionCargoPublish     Permission = "cargo:publish"
	PermissionPyPIPublish      Permission = "pypi:publish"
	PermissionRubyGemsPublish  Permission = "rubygems:publish"

	// Enterprise
	PermissionGovernanceRead            Permission = "governance:read"
	PermissionGovernanceWrite           Permission = "governance:write"
	PermissionSBOMRead                  Permission = "sbom:read"
	PermissionSBOMRetry                 Permission = "sbom:retry"
	PermissionHelmRegistriesRead        Permission = "helm_registries:read"
	PermissionHelmRegistriesWrite       Permission = "helm_registries:write"
	PermissionHelmRegistriesChartsWrite Permission = "helm_registries:charts:write"
	// PermissionGoModulesWrite gates the admin-API upload endpoint for a
	// tenant's own Go modules (enterprise/gomodpublish) — unlike
	// npm/maven/nuget/cargo/pypi:publish, this isn't an ecosystem
	// adapter route (GOPROXY has no public write protocol to mimic — see
	// the self-hosted publish design's Group B), so it follows this
	// section's ordinary admin-API resource:action shape instead.
	PermissionGoModulesWrite Permission = "go_modules:write"
	// PermissionTerraformModulesWrite gates the admin-API upload
	// endpoints for the modules and providers of a hosted Terraform
	// registry (internal/terraformhosted), like PermissionGoModulesWrite:
	// the registry protocols have no public write API to mimic.
	PermissionTerraformModulesWrite Permission = "terraform_modules:write"
	// PermissionComposerPackagesWrite gates the admin-API upload endpoint
	// for a tenant's own published Composer packages
	// (internal/composerhosted). Composer has no client-initiated push
	// protocol at all — a private repo is just a document Satis/private
	// Packagist regenerates from stored packages — so, like
	// PermissionGoModulesWrite/PermissionTerraformModulesWrite, this
	// follows the ordinary admin-API resource:action naming convention. It
	// gates uploads to a hosted Composer registry.
	PermissionComposerPackagesWrite Permission = "composer_packages:write"
	// PermissionRPMPackagesWrite gates the admin-API upload endpoint for
	// a tenant's own published RPM packages (internal/rpmhosted) —
	// same reasoning and same per-upstream-row (not whole-ecosystem)
	// scoping as PermissionComposerPackagesWrite: yum/dnf has no
	// client-initiated push protocol either, and only some of a tenant's
	// RPM upstreams may be Kind=="published".
	PermissionRPMPackagesWrite Permission = "rpm_packages:write"
	// PermissionAptPackagesWrite gates the admin-API endpoints of a hosted
	// apt registry that publish: uploading a .deb and activating the
	// tenant's signature of a Release file. apt has no push protocol either,
	// so it follows the same resource:action naming.
	PermissionAptPackagesWrite Permission = "apt_packages:write"
	// PermissionApkPackagesWrite gates the admin-API endpoints of a hosted
	// apk registry that publish: uploading an .apk and activating the
	// tenant's signature of an APKINDEX.
	PermissionApkPackagesWrite Permission = "apk_packages:write"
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
	// broad one: decision 14 (the RBAC model review)
	// carves audit-trail visibility out as exactly the kind of
	// compliance-sensitive surface reserved for the auditor persona
	// (plus admin/security_manager), not granted to read_only/member
	// just because the key happens to end in `:read`.
	PermissionAuditRead           Permission = "audit:read"
	PermissionOrgMembershipsWrite Permission = "org_memberships:write"
	PermissionSSOConnectionsWrite Permission = "sso_connections:write"
	PermissionUpstreamAccessWrite Permission = "upstream_access:write"
	// PermissionLicensePolicyRead/Write gate a tenant's SPDX license
	// allow/deny policy (enterprise/licensecompliance) — same restrictive
	// posture as governance:read/write (decision 14): read is admin/
	// security_manager/auditor, write is admin/security_manager only, NOT
	// granted to read_only/member. See
	// 20260923160500_license_policy_permission.
	PermissionLicensePolicyRead  Permission = "license_policy:read"
	PermissionLicensePolicyWrite Permission = "license_policy:write"
	// PermissionNetworkAllowlistRead/Write gate an organization's
	// private-network SSRF-bypass allowlist (enterprise/netallowlist) —
	// own dedicated permission rather than folding into
	// PermissionOrgSettingsWrite, matching PermissionUpstreamAccessWrite's
	// precedent of a dedicated permission per security-relevant
	// capability. Same restrictive posture as license_policy/governance
	// (decision 14): write is admin/security_manager only, read adds
	// auditor — granting an SSRF bypass is not something read_only/member
	// should see configured, let alone change. See
	// the private network allowlist design.
	PermissionNetworkAllowlistRead  Permission = "network_allowlist:read"
	PermissionNetworkAllowlistWrite Permission = "network_allowlist:write"
	// PermissionWorkloadIdentityRead/Write gate an organization's CI
	// workload-identity trust policies (enterprise/workloadidentity) —
	// which repo/ref/environment claims from a provider like GitHub
	// Actions get exchanged for a token, and for which tenant/role. Same
	// restrictive posture as network_allowlist/license_policy/governance
	// (decision 14): write is admin/security_manager only, read adds
	// auditor — a trust policy is functionally "who can self-serve a
	// role grant," the same weight as granting a token directly. Does
	// NOT gate the exchange endpoint itself (unauthenticated by
	// necessity — the whole point is the caller has no kurra credential
	// yet); that's gated by entitlement.FeatureWorkloadIdentity plus
	// whether a trust policy actually matches. See
	// the workload identity design.
	PermissionWorkloadIdentityRead  Permission = "workload_identity:read"
	PermissionWorkloadIdentityWrite Permission = "workload_identity:write"

	// Phase 4 (the RBAC model review) — gates
	// enterprise/customroles' /tenants/:tenant_id/roles admin API (list
	// vs. create/edit/delete a tenant's own custom role); a separate
	// concern from entitlement.FeatureCustomRoles, which gates whether
	// the write half of that API is *licensed*, checked inline in the
	// handler on top of this permission check (see decision 2 — a
	// deliberately stronger gate than most enterprise features get, since
	// an unlicensed tenant creating a working custom role is a real
	// bypass, not just an inert configuration).
	PermissionRolesRead  Permission = "roles:read"
	PermissionRolesWrite Permission = "roles:write"

	// Organization/Tenant CRUD — gates GET/PUT/DELETE on a whole
	// organization or tenant record, distinct from org_settings:*/
	// settings:* (their settings sub-resource) and org_tenants:write
	// (creating a tenant within an organization).
	PermissionOrganizationsRead  Permission = "organizations:read"
	PermissionOrganizationsWrite Permission = "organizations:write"
	PermissionTenantsRead        Permission = "tenants:read"
	PermissionTenantsWrite       Permission = "tenants:write"

	// Registries — a tenant's mirror/hosted registries.
	//
	// PermissionRegistriesAdmin gates creating, configuring and removing
	// registries, and overriding publish guardrails such as name
	// reservations. PermissionRegistriesHardDelete gates the irreversible
	// purge of a removed registry's content, kept apart so it can be
	// withheld from ordinary admins in a custom role.
	PermissionRegistriesAdmin      Permission = "registries:admin"
	PermissionRegistriesHardDelete Permission = "registries:hard_delete"
	// PermissionNPMUnpublish gates removing a published npm version.
	PermissionNPMUnpublish Permission = "npm:unpublish"
	// PermissionOCIPull gates pulling from a Docker/OCI registry (the pull
	// counterpart of oci:push). PermissionHelmRead/Push are the same pair
	// for Helm charts.
	PermissionOCIPull  Permission = "oci:pull"
	PermissionHelmRead Permission = "helm:read"
	PermissionHelmPush Permission = "helm:push"

	// The pull permissions of every other ecosystem, the read counterpart of
	// each one's publish permission. apt and apk have no publish permission
	// of this shape, only a write one.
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
)

// PullPermissions are the ecosystem pull permissions added after oci:pull
// and helm:read, in one place for the migration, the role fixtures and the
// registry resolver.
func PullPermissions() []Permission {
	return []Permission{
		PermissionNPMPull, PermissionPyPIPull, PermissionMavenPull, PermissionNuGetPull,
		PermissionGoPull, PermissionCargoPull, PermissionRubyGemsPull, PermissionComposerPull,
		PermissionTerraformPull, PermissionAptPull, PermissionRPMPull, PermissionApkPull,
	}
}

// RegistryScopedPermissions are the permissions that only ever act on one
// registry, every route that checks them identifying that registry (an
// ecosystem route, a registry hostname, or /registries/:registry_id). A token
// limited to chosen registries may hold only these. registries:admin and
// registries:hard_delete are left out because they also create registries and
// act across the tenant.
func RegistryScopedPermissions() []Permission {
	return append([]Permission{
		PermissionOCIPull, PermissionHelmRead,
		PermissionOCIPush, PermissionHelmPush,
		PermissionNPMPublish, PermissionNPMUnpublish,
		PermissionMavenPublish, PermissionNuGetPublish, PermissionCargoPublish,
		PermissionPyPIPublish, PermissionRubyGemsPublish,
		PermissionGoModulesWrite, PermissionTerraformModulesWrite, PermissionComposerPackagesWrite,
		PermissionRPMPackagesWrite, PermissionAptPackagesWrite, PermissionApkPackagesWrite,
	}, PullPermissions()...)
}

// IsRegistryScoped reports whether key is one of RegistryScopedPermissions',
// checked against the raw wire string like IsOrgScoped.
func IsRegistryScoped(key string) bool {
	for _, p := range RegistryScopedPermissions() {
		if string(p) == key {
			return true
		}
	}
	return false
}

// OrgScopedPermissions are the catalog keys whose route lives under
// /organizations/:org_id — reaching across every tenant in the org, or
// the org's own record, rather than staying inside the one tenant a
// custom role is scoped to — see ErrOrgScopedPermission's doc.
// Everything else in the catalog is fair game for a tenant-scoped
// custom role, including tenants:read/write and settings:read/write
// (both gate only the calling tenant's own record/settings, nested
// under /tenants/:tenant_id like any other tenant-scoped route — org_
// tenants:* is the one that reaches OTHER tenants under the org).
func OrgScopedPermissions() []Permission {
	return []Permission{
		PermissionOrgTenantsRead,
		PermissionOrgTenantsWrite,
		PermissionOrgSettingsRead,
		PermissionOrgSettingsWrite,
		PermissionEntitlementsRead,
		PermissionOrganizationsRead,
		PermissionOrganizationsWrite,
		PermissionOrgMembershipsWrite,
		PermissionSSOConnectionsWrite,
		PermissionNetworkAllowlistRead,
		PermissionNetworkAllowlistWrite,
		PermissionWorkloadIdentityRead,
		PermissionWorkloadIdentityWrite,
	}
}

// IsOrgScoped reports whether key is one of OrgScopedPermissions' —
// checked against the raw wire string, not the typed Permission
// constant, since CreateRole/UpdateRole's permissionKeys arrive as
// caller-supplied strings, not compiled-in constants.
func IsOrgScoped(key string) bool {
	for _, p := range OrgScopedPermissions() {
		if string(p) == key {
			return true
		}
	}
	return false
}

// AllPermissions returns every catalog entry — see
// TestRBACPermissions_GoConstantsMatchSeededCatalog (internal/db) for the
// mechanical check that this list and the DB's seeded permissions.key
// rows agree, both directions.
func AllPermissions() []Permission {
	return append(allPermissionsBeforePull(), PullPermissions()...)
}

func allPermissionsBeforePull() []Permission {
	return []Permission{
		PermissionUsersRead,
		PermissionUsersWrite,
		PermissionSessionsRevoke,
		PermissionTokensRead,
		PermissionTokensWrite,
		PermissionUsageRead,
		PermissionSettingsRead,
		PermissionSettingsWrite,
		PermissionUpstreamsRead,
		PermissionUpstreamsWrite,
		PermissionCredentialsRead,
		PermissionCredentialsWrite,
		PermissionArtifactsRead,
		PermissionOCIImagesRead,
		PermissionBucketRead,
		PermissionBucketWrite,
		PermissionOrgTenantsRead,
		PermissionOrgTenantsWrite,
		PermissionOrgSettingsRead,
		PermissionOrgSettingsWrite,
		PermissionEntitlementsRead,
		PermissionOCIPush,
		PermissionNPMPublish,
		PermissionMavenPublish,
		PermissionNuGetPublish,
		PermissionCargoPublish,
		PermissionPyPIPublish,
		PermissionRubyGemsPublish,
		PermissionGovernanceRead,
		PermissionGovernanceWrite,
		PermissionSBOMRead,
		PermissionSBOMRetry,
		PermissionHelmRegistriesRead,
		PermissionHelmRegistriesWrite,
		PermissionHelmRegistriesChartsWrite,
		PermissionGoModulesWrite,
		PermissionTerraformModulesWrite,
		PermissionComposerPackagesWrite,
		PermissionRPMPackagesWrite,
		PermissionAptPackagesWrite,
		PermissionApkPackagesWrite,
		PermissionProvenanceRead,
		PermissionProvenanceWrite,
		PermissionAuditRead,
		PermissionOrgMembershipsWrite,
		PermissionSSOConnectionsWrite,
		PermissionUpstreamAccessWrite,
		PermissionLicensePolicyRead,
		PermissionLicensePolicyWrite,
		PermissionNetworkAllowlistRead,
		PermissionNetworkAllowlistWrite,
		PermissionWorkloadIdentityRead,
		PermissionWorkloadIdentityWrite,
		PermissionRolesRead,
		PermissionRolesWrite,
		PermissionOrganizationsRead,
		PermissionOrganizationsWrite,
		PermissionTenantsRead,
		PermissionTenantsWrite,
		PermissionRegistriesAdmin,
		PermissionRegistriesHardDelete,
		PermissionNPMUnpublish,
		PermissionOCIPull,
		PermissionHelmRead,
		PermissionHelmPush,
	}
}
