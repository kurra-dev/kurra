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

	// Enterprise
	PermissionGovernanceRead            Permission = "governance:read"
	PermissionGovernanceWrite           Permission = "governance:write"
	PermissionSBOMRead                  Permission = "sbom:read"
	PermissionSBOMRetry                 Permission = "sbom:retry"
	PermissionHelmRegistriesRead        Permission = "helm_registries:read"
	PermissionHelmRegistriesWrite       Permission = "helm_registries:write"
	PermissionHelmRegistriesChartsWrite Permission = "helm_registries:charts:write"
	PermissionOrgMembershipsWrite       Permission = "org_memberships:write"
	PermissionSSOConnectionsWrite       Permission = "sso_connections:write"
	PermissionUpstreamAccessWrite       Permission = "upstream_access:write"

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
)

// AllPermissions returns every catalog entry — see
// TestRBACPermissions_GoConstantsMatchSeededCatalog (internal/db) for the
// mechanical check that this list and the DB's seeded permissions.key
// rows agree, both directions.
func AllPermissions() []Permission {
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
		PermissionGovernanceRead,
		PermissionGovernanceWrite,
		PermissionSBOMRead,
		PermissionSBOMRetry,
		PermissionHelmRegistriesRead,
		PermissionHelmRegistriesWrite,
		PermissionHelmRegistriesChartsWrite,
		PermissionOrgMembershipsWrite,
		PermissionSSOConnectionsWrite,
		PermissionUpstreamAccessWrite,
		PermissionRolesRead,
		PermissionRolesWrite,
		PermissionOrganizationsRead,
		PermissionOrganizationsWrite,
		PermissionTenantsRead,
		PermissionTenantsWrite,
	}
}
