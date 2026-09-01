import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";
import type { SettingsMap } from "../types";

export const orgSettingsKey = (orgID: string) => ["org-settings", orgID] as const;
export const entitlementsKey = (orgID: string) => ["entitlements", orgID] as const;

export function useOrgSettings(orgID: string) {
  return useQuery({ queryKey: orgSettingsKey(orgID), queryFn: () => api.organizations.settings(orgID) });
}

export function usePutOrgSettings(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (settings: SettingsMap) => api.organizations.putSettings(orgID, settings),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: orgSettingsKey(orgID) }),
  });
}

export function useEntitlements(orgID: string) {
  return useQuery({
    queryKey: entitlementsKey(orgID),
    queryFn: () => api.organizations.entitlements(orgID),
  });
}
