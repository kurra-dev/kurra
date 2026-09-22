import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";
import type { SettingsMap } from "../types";
import { orgTenantsKey } from "./org-tenants";

export const tenantSettingsKey = (tenantID: string) =>
  ["tenant-settings", tenantID] as const;

export function useTenantSettings(tenantID: string) {
  return useQuery({
    queryKey: tenantSettingsKey(tenantID),
    queryFn: () => api.tenants.settings(tenantID),
  });
}

// orgID is optional: only Organization -> Tenants -> TenantSettings
// reads a tenant's settings off useOrgTenants (its own settings map,
// unmerged, per the comment on that screen) rather than
// useTenantSettings — so that's also the only caller whose view of a
// just-saved toggle needs orgTenantsKey invalidated to pick it up
// without a manual reload.
export function usePutTenantSettings(tenantID: string, orgID?: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (settings: SettingsMap) =>
      api.tenants.putSettings(tenantID, settings),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: tenantSettingsKey(tenantID) });
      if (orgID) {
        queryClient.invalidateQueries({ queryKey: orgTenantsKey(orgID) });
      }
    },
  });
}
