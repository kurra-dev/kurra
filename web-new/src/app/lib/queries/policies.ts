// Policies queries. Endpoints follow web/src/lib/api.ts (api.organizations.settings, putSettings, tenants.putSettings).
// PUT replaces the tenant's own map, so writing a merged read back would copy the organization's values into the tenant.
// The own (unmerged) map comes from GET /tenants/{id}/settings?include=own (settings:read), which answers
// {effective, own}; a server that predates it answers the flat merged map, and the own map then comes off the
// organization's tenant list (org_tenants:read), or is unknown (the form is read-only).
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { APIError, request, unwrap } from "../api";
import type {
  SettingsMap,
  TenantSettingsView,
  TenantWithSettings,
} from "../types-policies";

const isMap = (v: unknown): v is SettingsMap =>
  typeof v === "object" && v !== null && !Array.isArray(v);

/** `{effective, own}` from a new server; the flat merged map from an older one (own unknown). */
export function normalizeTenantSettings(body: unknown): TenantSettingsView {
  if (isMap(body) && isMap(body.effective) && isMap(body.own))
    return { effective: body.effective, own: body.own };
  return { effective: isMap(body) ? body : {}, own: undefined };
}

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
    request<unknown>(
      "GET",
      `/api/v1/tenants/${tenantId}/settings?include=own`,
    ).then(normalizeTenantSettings),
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

/** The tenant's effective settings and, from a server that supports it, its own unmerged map. Needs settings:read. */
export function useTenantSettings(tenantId: string, enabled: boolean) {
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
