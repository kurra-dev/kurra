package rbac

import "slices"

// VerbClass is the kind of action a permission grants.
type VerbClass string

const (
	ClassPull    VerbClass = "pull"
	ClassPublish VerbClass = "publish"
	ClassDelete  VerbClass = "delete"
	ClassRead    VerbClass = "read"
	ClassWrite   VerbClass = "write"
	ClassAction  VerbClass = "action"
	ClassAdmin   VerbClass = "admin"
)

// VerbClasses is the closed set of verb classes, matching the CHECK
// constraint on permissions.verb_class.
func VerbClasses() []VerbClass {
	return []VerbClass{ClassPull, ClassPublish, ClassDelete, ClassRead, ClassWrite, ClassAction, ClassAdmin}
}

// Valid reports whether c is one of VerbClasses.
func (c VerbClass) Valid() bool { return slices.Contains(VerbClasses(), c) }

// Scope is what a permission acts on: one registry, the tenant, or the
// whole organization.
type Scope string

const (
	// ScopeRegistry permissions only ever act on one registry, and every
	// route that checks them identifies it (an ecosystem route, a registry
	// hostname, or /registries/:registry_id).
	ScopeRegistry Scope = "registry"
	// ScopeTenant permissions act within one tenant.
	ScopeTenant Scope = "tenant"
	// ScopeOrg permissions are checked on routes under
	// /organizations/:org_id, reaching across every tenant of the org or
	// the org's own record.
	ScopeOrg Scope = "org"
)

// Scopes is the closed set of scopes, matching the CHECK constraint on
// permissions.scope.
func Scopes() []Scope { return []Scope{ScopeRegistry, ScopeTenant, ScopeOrg} }

// Valid reports whether s is one of Scopes.
func (s Scope) Valid() bool { return slices.Contains(Scopes(), s) }

// CatalogEntry classifies one permission key.
type CatalogEntry struct {
	Key   Permission
	Class VerbClass
	Scope Scope
}

// catalog is the source of truth for every permission key and its
// classification; the seeded permissions rows must agree with it.
var catalog = []CatalogEntry{
	{PermissionUsersRead, ClassRead, ScopeTenant},
	{PermissionUsersWrite, ClassWrite, ScopeTenant},
	{PermissionSessionsRevoke, ClassAction, ScopeTenant},
	{PermissionTokensWrite, ClassWrite, ScopeTenant},
	{PermissionUsageRead, ClassRead, ScopeTenant},
	{PermissionSettingsRead, ClassRead, ScopeTenant},
	{PermissionSettingsWrite, ClassWrite, ScopeTenant},
	{PermissionCredentialsRead, ClassRead, ScopeTenant},
	{PermissionCredentialsWrite, ClassWrite, ScopeTenant},
	{PermissionArtifactsRead, ClassRead, ScopeTenant},
	{PermissionOCIImagesRead, ClassRead, ScopeTenant},
	{PermissionBucketRead, ClassRead, ScopeTenant},
	{PermissionBucketWrite, ClassWrite, ScopeTenant},
	{PermissionBucketTest, ClassAction, ScopeTenant},
	{PermissionTokensSelf, ClassWrite, ScopeTenant},
	{PermissionOrgTenantsRead, ClassRead, ScopeOrg},
	{PermissionOrgTenantsWrite, ClassWrite, ScopeOrg},
	{PermissionOrgSettingsRead, ClassRead, ScopeOrg},
	{PermissionOrgSettingsWrite, ClassWrite, ScopeOrg},
	{PermissionEntitlementsRead, ClassRead, ScopeOrg},
	{PermissionOCIPublish, ClassPublish, ScopeRegistry},
	{PermissionNPMPublish, ClassPublish, ScopeRegistry},
	{PermissionMavenPublish, ClassPublish, ScopeRegistry},
	{PermissionNuGetPublish, ClassPublish, ScopeRegistry},
	{PermissionCargoPublish, ClassPublish, ScopeRegistry},
	{PermissionPyPIPublish, ClassPublish, ScopeRegistry},
	{PermissionRubyGemsPublish, ClassPublish, ScopeRegistry},
	{PermissionGovernanceRead, ClassRead, ScopeTenant},
	{PermissionGovernanceWrite, ClassWrite, ScopeTenant},
	{PermissionSBOMRead, ClassRead, ScopeTenant},
	{PermissionSBOMRetry, ClassAction, ScopeTenant},
	{PermissionProvenanceRead, ClassRead, ScopeTenant},
	{PermissionProvenanceWrite, ClassWrite, ScopeTenant},
	{PermissionAuditRead, ClassRead, ScopeTenant},
	{PermissionOrgAuditRead, ClassRead, ScopeOrg},
	{PermissionOrgJobsRead, ClassRead, ScopeOrg},
	{PermissionOrgJobsWrite, ClassWrite, ScopeOrg},
	{PermissionOrgSecurityRead, ClassRead, ScopeOrg},
	{PermissionOrgMembershipsRead, ClassRead, ScopeOrg},
	{PermissionOrgMembershipsWrite, ClassWrite, ScopeOrg},
	{PermissionSSOConnectionsRead, ClassRead, ScopeOrg},
	{PermissionSSOConnectionsWrite, ClassWrite, ScopeOrg},
	{PermissionUpstreamAccessWrite, ClassWrite, ScopeTenant},
	{PermissionLicensePolicyRead, ClassRead, ScopeTenant},
	{PermissionLicensePolicyWrite, ClassWrite, ScopeTenant},
	{PermissionNetworkAllowlistRead, ClassRead, ScopeOrg},
	{PermissionNetworkAllowlistWrite, ClassWrite, ScopeOrg},
	{PermissionWorkloadIdentityRead, ClassRead, ScopeTenant},
	{PermissionWorkloadIdentityWrite, ClassWrite, ScopeTenant},
	{PermissionOrgWorkloadIdentityRead, ClassRead, ScopeOrg},
	{PermissionRolesRead, ClassRead, ScopeTenant},
	{PermissionRolesWrite, ClassWrite, ScopeTenant},
	{PermissionOrganizationsRead, ClassRead, ScopeOrg},
	{PermissionOrganizationsWrite, ClassWrite, ScopeOrg},
	{PermissionTenantsRead, ClassRead, ScopeTenant},
	{PermissionTenantsWrite, ClassWrite, ScopeTenant},
	{PermissionServicePrincipalsRead, ClassRead, ScopeTenant},
	{PermissionServicePrincipalsWrite, ClassWrite, ScopeTenant},
	{PermissionRegistriesRead, ClassRead, ScopeTenant},
	{PermissionRegistriesAdmin, ClassAdmin, ScopeTenant},
	{PermissionRegistriesHardDelete, ClassAdmin, ScopeTenant},
	{PermissionNPMDelete, ClassDelete, ScopeRegistry},
	{PermissionHelmPublish, ClassPublish, ScopeRegistry},
	{PermissionGoPublish, ClassPublish, ScopeRegistry},
	{PermissionTerraformPublish, ClassPublish, ScopeRegistry},
	{PermissionComposerPublish, ClassPublish, ScopeRegistry},
	{PermissionRPMPublish, ClassPublish, ScopeRegistry},
	{PermissionAptPublish, ClassPublish, ScopeRegistry},
	{PermissionApkPublish, ClassPublish, ScopeRegistry},
	{PermissionOCIPull, ClassPull, ScopeRegistry},
	{PermissionHelmPull, ClassPull, ScopeRegistry},
	{PermissionNPMPull, ClassPull, ScopeRegistry},
	{PermissionPyPIPull, ClassPull, ScopeRegistry},
	{PermissionMavenPull, ClassPull, ScopeRegistry},
	{PermissionNuGetPull, ClassPull, ScopeRegistry},
	{PermissionGoPull, ClassPull, ScopeRegistry},
	{PermissionCargoPull, ClassPull, ScopeRegistry},
	{PermissionRubyGemsPull, ClassPull, ScopeRegistry},
	{PermissionComposerPull, ClassPull, ScopeRegistry},
	{PermissionTerraformPull, ClassPull, ScopeRegistry},
	{PermissionAptPull, ClassPull, ScopeRegistry},
	{PermissionRPMPull, ClassPull, ScopeRegistry},
	{PermissionApkPull, ClassPull, ScopeRegistry},
	{PermissionHomebrewPull, ClassPull, ScopeRegistry},
	{PermissionOCIDelete, ClassDelete, ScopeRegistry},
	{PermissionHelmDelete, ClassDelete, ScopeRegistry},
	{PermissionPyPIDelete, ClassDelete, ScopeRegistry},
	{PermissionMavenDelete, ClassDelete, ScopeRegistry},
	{PermissionNuGetDelete, ClassDelete, ScopeRegistry},
	{PermissionGoDelete, ClassDelete, ScopeRegistry},
	{PermissionCargoDelete, ClassDelete, ScopeRegistry},
	{PermissionRubyGemsDelete, ClassDelete, ScopeRegistry},
	{PermissionComposerDelete, ClassDelete, ScopeRegistry},
	{PermissionTerraformDelete, ClassDelete, ScopeRegistry},
	{PermissionAptDelete, ClassDelete, ScopeRegistry},
	{PermissionRPMDelete, ClassDelete, ScopeRegistry},
	{PermissionApkDelete, ClassDelete, ScopeRegistry},
}

var catalogByKey = func() map[string]CatalogEntry {
	m := make(map[string]CatalogEntry, len(catalog))
	for _, e := range catalog {
		m[string(e.Key)] = e
	}
	return m
}()

// Catalog returns every permission with its classification.
func Catalog() []CatalogEntry { return slices.Clone(catalog) }

// Lookup returns key's catalog entry, checked against the raw wire string
// since role and token permission keys arrive as caller-supplied strings.
func Lookup(key string) (CatalogEntry, bool) {
	e, ok := catalogByKey[key]
	return e, ok
}

func permissionsWhere(keep func(CatalogEntry) bool) []Permission {
	var out []Permission
	for _, e := range catalog {
		if keep(e) {
			out = append(out, e.Key)
		}
	}
	return out
}

// AllPermissions returns every catalog key.
func AllPermissions() []Permission {
	return permissionsWhere(func(CatalogEntry) bool { return true })
}

// PullPermissions are the pull permissions of every ecosystem.
func PullPermissions() []Permission {
	return permissionsWhere(func(e CatalogEntry) bool { return e.Class == ClassPull })
}

// PublishPermissions are the publish permissions of every ecosystem.
func PublishPermissions() []Permission {
	return permissionsWhere(func(e CatalogEntry) bool { return e.Class == ClassPublish })
}

// RegistryScopedPermissions are the ScopeRegistry permissions. A token
// limited to chosen registries may hold only these.
func RegistryScopedPermissions() []Permission {
	return permissionsWhere(func(e CatalogEntry) bool { return e.Scope == ScopeRegistry })
}

// IsRegistryScoped reports whether key is one of RegistryScopedPermissions.
func IsRegistryScoped(key string) bool {
	e, ok := Lookup(key)
	return ok && e.Scope == ScopeRegistry
}

// OrgScopedPermissions are the ScopeOrg permissions. Only an organization
// role grants them (internal/orgaccess); no tenant role, system or custom,
// may hold one — see ErrOrgScopedPermission.
func OrgScopedPermissions() []Permission {
	return permissionsWhere(func(e CatalogEntry) bool { return e.Scope == ScopeOrg })
}

// IsOrgScoped reports whether key is one of OrgScopedPermissions.
func IsOrgScoped(key string) bool {
	e, ok := Lookup(key)
	return ok && e.Scope == ScopeOrg
}
