import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export const networkAllowlistKey = (orgID: string) =>
  ["network-allowlist", orgID] as const;

// enabled defaults to true; the org settings screen passes false while
// the private_network_allowlist entitlement is locked — there's nothing
// real to fetch either way, since the route behaves as unlicensed
// (not merely a 404) on both an unlicensed build and kurra's own SaaS —
// see NetworkAllowlistEntry's doc.
export function useNetworkAllowlist(orgID: string, enabled = true) {
  return useQuery({
    queryKey: networkAllowlistKey(orgID),
    queryFn: () => api.organizations.networkAllowlist(orgID),
    enabled: enabled && !!orgID,
  });
}

export function useAddNetworkAllowlistEntry(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: { prefix: string; description?: string }) =>
      api.organizations.addNetworkAllowlistEntry(orgID, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: networkAllowlistKey(orgID) }),
  });
}

export function useRemoveNetworkAllowlistEntry(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (entryID: string) =>
      api.organizations.removeNetworkAllowlistEntry(orgID, entryID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: networkAllowlistKey(orgID) }),
  });
}
