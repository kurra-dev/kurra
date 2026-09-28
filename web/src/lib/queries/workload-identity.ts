import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export const trustPoliciesKey = (orgID: string) =>
  ["workload-identity-trust-policies", orgID] as const;

// enabled defaults to true; the org settings screen passes false while
// the workload_identity entitlement is locked — same "nothing real to
// fetch either way" reasoning as useNetworkAllowlist.
export function useTrustPolicies(orgID: string, enabled = true) {
  return useQuery({
    queryKey: trustPoliciesKey(orgID),
    queryFn: () => api.organizations.trustPolicies(orgID),
    enabled: enabled && !!orgID,
  });
}

export function useCreateTrustPolicy(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      provider: string;
      repository?: string;
      ref?: string;
      environment?: string;
      tenant_id: string;
      role: string;
    }) => api.organizations.createTrustPolicy(orgID, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: trustPoliciesKey(orgID) }),
  });
}

export function useDeleteTrustPolicy(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (policyID: string) =>
      api.organizations.deleteTrustPolicy(orgID, policyID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: trustPoliciesKey(orgID) }),
  });
}
