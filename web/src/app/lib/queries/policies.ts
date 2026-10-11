// Policies queries. Endpoints follow web/src/lib/api.ts (api.organizations.settings, putSettings, tenants.putSettings).
// PUT replaces the tenant's own map, so writing a merged read back would copy the organization's values into the tenant.
// The own (unmerged) map comes from GET /tenants/{id}/settings?include=own (settings:read), which answers {effective, own}.
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request, unwrap } from "../api";
import { diffSettings, type SettingsPatch } from "../settings-patch";
import type {
  SettingsMap,
  TenantSettingsView,
  TenantWithSettings,
} from "../types-policies";

export const policyKeys = {
  orgSettings: (orgId: string) => ["policy-org-settings", orgId] as const,
  orgTenants: (orgId: string) => ["policy-org-tenants", orgId] as const,
  tenantSettings: (tenantId: string) =>
    ["policy-tenant-settings", tenantId] as const,
};

export const policyApi = {
  orgSettings: (orgId: string, signal?: AbortSignal) =>
    request<SettingsMap>(
      "GET",
      `/api/v1/organizations/${orgId}/settings`,
      undefined,
      { signal },
    ),
  putOrgSettings: (orgId: string, settings: SettingsMap) =>
    request<void>("PUT", `/api/v1/organizations/${orgId}/settings`, {
      settings,
    }),
  /**
   * Merge `patch` into the organization's settings (a null value removes a key, absent keys are untouched) and answer
   * the map as stored.
   */
  patchOrgSettings: (orgId: string, patch: SettingsPatch) =>
    request<SettingsMap>("PATCH", `/api/v1/organizations/${orgId}/settings`, {
      settings: patch,
    }),
  orgTenants: (orgId: string, signal?: AbortSignal) =>
    request<{ data: TenantWithSettings[] }>(
      "GET",
      `/api/v1/organizations/${orgId}/tenants`,
      undefined,
      { signal },
    ).then(unwrap),
  tenantSettings: (tenantId: string, signal?: AbortSignal) =>
    request<TenantSettingsView>(
      "GET",
      `/api/v1/tenants/${tenantId}/settings?include=own`,
      undefined,
      { signal },
    ),
  putTenantSettings: (tenantId: string, settings: SettingsMap) =>
    request<void>("PUT", `/api/v1/tenants/${tenantId}/settings`, { settings }),
};

/** The organization's own settings (floors and ecosystem denylist). Needs org_settings:read. */
export const orgPolicySettingsOptions = (orgId: string) =>
  queryOptions({
    queryKey: policyKeys.orgSettings(orgId),
    queryFn: ({ signal }) => policyApi.orgSettings(orgId, signal),
  });

export function useOrgPolicySettings(orgId: string, enabled: boolean) {
  return useQuery({ ...orgPolicySettingsOptions(orgId), enabled });
}

/** Every tenant of the organization with its own settings. Needs org_tenants:read. */
export const orgPolicyTenantsOptions = (orgId: string) =>
  queryOptions({
    queryKey: policyKeys.orgTenants(orgId),
    queryFn: ({ signal }) => policyApi.orgTenants(orgId, signal),
  });

export function useOrgPolicyTenants(orgId: string, enabled: boolean) {
  return useQuery({ ...orgPolicyTenantsOptions(orgId), enabled });
}

/** The tenant's effective settings and, from a server that supports it, its own unmerged map. Needs settings:read. */
export const tenantSettingsOptions = (tenantId: string) =>
  queryOptions({
    queryKey: policyKeys.tenantSettings(tenantId),
    queryFn: ({ signal }) => policyApi.tenantSettings(tenantId, signal),
  });

export function useTenantSettings(tenantId: string, enabled: boolean) {
  return useQuery({ ...tenantSettingsOptions(tenantId), enabled });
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
      queryClient.setQueryData<TenantSettingsView>(
        policyKeys.tenantSettings(tenantId),
        (view) => (view ? { ...view, own: settings } : view),
      );
      void queryClient.invalidateQueries({
        queryKey: policyKeys.tenantSettings(tenantId),
      });
    },
  });
}

/**
 * Save the organization's own map (needs org_settings:write and the owner role). Only the keys that differ from the map
 * the page showed are sent, as a PATCH, so a save never overwrites a key another page (Settings) changed meanwhile.
 */
export function usePutOrgPolicy(orgId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (settings: SettingsMap) => {
      const shown = queryClient.getQueryData<SettingsMap>(
        policyKeys.orgSettings(orgId),
      );
      return policyApi.patchOrgSettings(
        orgId,
        diffSettings(shown ?? {}, settings),
      );
    },
    onSuccess: (stored) => {
      queryClient.setQueryData(policyKeys.orgSettings(orgId), stored);
      void queryClient.invalidateQueries({
        queryKey: ["policy-tenant-settings"],
      });
    },
  });
}
