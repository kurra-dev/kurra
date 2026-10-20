package api

import (
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// A record's settings are policy: a response carries them only for a caller
// that could read them from the settings endpoint. The whole blob is dropped,
// never single keys, because settings may hold keys kurra does not define.
// Every helper returns a copy; the store's record is never modified.

// tenantWithoutSettings returns t with its settings dropped.
func tenantWithoutSettings(t tenancy.Tenant) tenancy.Tenant {
	t.Settings = nil
	return t
}

// tenantsWithoutSettings returns a copy of ts with every settings dropped.
func tenantsWithoutSettings(ts []tenancy.Tenant) []tenancy.Tenant {
	out := make([]tenancy.Tenant, len(ts))
	for i, t := range ts {
		out[i] = tenantWithoutSettings(t)
	}
	return out
}

// organizationWithoutSettings returns o with its settings dropped.
func organizationWithoutSettings(o org.Organization) org.Organization {
	o.Settings = nil
	return o
}

// organizationsWithoutSettings returns a copy of os with every settings dropped.
func organizationsWithoutSettings(os []org.Organization) []org.Organization {
	out := make([]org.Organization, len(os))
	for i, o := range os {
		out[i] = organizationWithoutSettings(o)
	}
	return out
}

// tenantFor keeps t's settings when the caller may read its tenant's settings.
func tenantFor(p auth.Principal, t tenancy.Tenant) tenancy.Tenant {
	if HasPermission(p, rbac.PermissionSettingsRead) {
		return t
	}
	return tenantWithoutSettings(t)
}

// orgTenantFor keeps t's settings when the caller may read organization settings.
func orgTenantFor(p auth.Principal, t tenancy.Tenant) tenancy.Tenant {
	if HasPermission(p, rbac.PermissionOrgSettingsRead) {
		return t
	}
	return tenantWithoutSettings(t)
}

// orgTenantsFor is orgTenantFor over a list of an organization's tenants.
func orgTenantsFor(p auth.Principal, ts []tenancy.OrgTenant) []tenancy.OrgTenant {
	if HasPermission(p, rbac.PermissionOrgSettingsRead) {
		return ts
	}
	out := make([]tenancy.OrgTenant, len(ts))
	for i, t := range ts {
		t.Tenant = tenantWithoutSettings(t.Tenant)
		out[i] = t
	}
	return out
}

// orgTenantRecordsFor is orgTenantFor over a plain tenant list.
func orgTenantRecordsFor(p auth.Principal, ts []tenancy.Tenant) []tenancy.Tenant {
	if HasPermission(p, rbac.PermissionOrgSettingsRead) {
		return ts
	}
	return tenantsWithoutSettings(ts)
}

// organizationFor keeps o's settings when the caller may read organization settings.
func organizationFor(p auth.Principal, o org.Organization) org.Organization {
	if HasPermission(p, rbac.PermissionOrgSettingsRead) {
		return o
	}
	return organizationWithoutSettings(o)
}
