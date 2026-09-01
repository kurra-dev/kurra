import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";
import type { SettingsMap } from "../types";

export const tenantSettingsKey = (tenantID: string) =>
  ["tenant-settings", tenantID] as const;

export function useTenantSettings(tenantID: string) {
  return useQuery({
    queryKey: tenantSettingsKey(tenantID),
    queryFn: () => api.tenants.settings(tenantID),
  });
}

export function usePutTenantSettings(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (settings: SettingsMap) =>
      api.tenants.putSettings(tenantID, settings),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: tenantSettingsKey(tenantID) }),
  });
}
