// Policies queries. Endpoints follow web/src/lib/api.ts (api.organizations.settings, putSettings, tenants.putSettings).
// A tenant's own (unmerged) settings come off the organization's tenant list: GET /tenants/{id}/settings answers with the
// organization-merged view, and PUT replaces the tenant's own map, so writing a merged read back would copy the
// organization's values into the tenant.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { APIError, request, unwrap } from "../api";
import type { SettingsMap, TenantWithSettings } from "../types-policies";

export const policyKeys = {
  orgSettings: (orgId: string) => ["policy-org-settings", orgId] as const,
  orgTenants: (orgId: string) => ["policy-org-tenants", orgId] as const,
  tenantSettings: (tenantId: string) =>
    ["policy-tenant-settings", tenantId] as const,
};

export const policyApi = {
  orgSettings: (orgId: string) =>
    request<SettingsMap>("GET", `/api/v1/organizations/${orgId}/settings`),
  putOrgSettings: (orgId: string, settings: SettingsMap) =>
    request<void>("PUT", `/api/v1/organizations/${orgId}/settings`, {
      settings,
    }),
  orgTenants: (orgId: string) =>
    request<{ data: TenantWithSettings[] }>(
      "GET",
      `/api/v1/organizations/${orgId}/tenants`,
    ).then(unwrap),
  tenantSettings: (tenantId: string) =>
    request<SettingsMap>("GET", `/api/v1/tenants/${tenantId}/settings`),
  putTenantSettings: (tenantId: string, settings: SettingsMap) =>
    request<void>("PUT", `/api/v1/tenants/${tenantId}/settings`, { settings }),
};

/** One retry for a server error, none for a 4xx (a 403 will not change). */
const retry = (count: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && count < 1;

/** The organization's own settings (floors and ecosystem denylist). Needs org_settings:read. */
export function useOrgPolicySettings(orgId: string, enabled: boolean) {
  return useQuery({
    queryKey: policyKeys.orgSettings(orgId),
    queryFn: () => policyApi.orgSettings(orgId),
    enabled,
    retry,
  });
}

/** Every tenant of the organization with its own settings. Needs org_tenants:read. */
export function useOrgPolicyTenants(orgId: string, enabled: boolean) {
  return useQuery({
    queryKey: policyKeys.orgTenants(orgId),
    queryFn: () => policyApi.orgTenants(orgId),
    enabled,
    retry,
  });
}

/** The tenant's settings as the API merges them. Used read-only when the unmerged map is not readable. */
export function useTenantEffectiveSettings(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: policyKeys.tenantSettings(tenantId),
    queryFn: () => policyApi.tenantSettings(tenantId),
    enabled,
    retry,
  });
}

/** PUT the tenant's whole own map; the cached tenant list is updated in place so the page never shows stale rows. */
export function usePutTenantPolicy(orgId: string, tenantId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (settings: SettingsMap) =>
      policyApi.putTenantSettings(tenantId, settings),
    onSuccess: (_void, settings) => {
      queryClient.setQueryData<TenantWithSettings[]>(
        policyKeys.orgTenants(orgId),
        (rows) =>
          rows?.map((x) => (x.id === tenantId ? { ...x, settings } : x)),
      );
      void queryClient.invalidateQueries({
        queryKey: policyKeys.tenantSettings(tenantId),
      });
    },
  });
}

/** PUT the organization's whole own map (needs org_settings:write and the owner role). */
export function usePutOrgPolicy(orgId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (settings: SettingsMap) =>
      policyApi.putOrgSettings(orgId, settings),
    onSuccess: (_void, settings) => {
      queryClient.setQueryData(policyKeys.orgSettings(orgId), settings);
      void queryClient.invalidateQueries({
        queryKey: ["policy-tenant-settings"],
      });
    },
  });
}
