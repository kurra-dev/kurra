import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";
import type { GovernanceDecision } from "../types";

// Both mutations invalidate every open artifact-detail query for this
// tenant (the ["artifact", tenantID] prefix — see packages.ts's
// artifactKey) rather than a governance-specific key: the detail
// response already inlines the current governance status (see
// lookupArtifactHandler), so refetching the artifact is all a set/clear
// action needs to do. They also invalidate overridesKey (below) so the
// Governance queue screen (screens/governance.tsx) picks up a
// release/escalate/isolate/blacklist done from either surface.
function invalidateArtifacts(
  queryClient: ReturnType<typeof useQueryClient>,
  tenantID: string,
) {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: ["artifact", tenantID] }),
    queryClient.invalidateQueries({ queryKey: overridesKey(tenantID) }),
  ]);
}

export const overridesKey = (tenantID: string) =>
  ["governance-overrides", tenantID] as const;

// useGovernanceOverrides backs the Governance queue screen — every
// override set for the tenant, not just one artifact.
export function useGovernanceOverrides(tenantID: string) {
  return useQuery({
    queryKey: overridesKey(tenantID),
    queryFn: () => api.tenants.listArtifactGovernance(tenantID),
  });
}

export function useSetGovernanceOverride(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      ecosystem: string;
      name: string;
      version?: string;
      decision: GovernanceDecision;
      reason?: string;
    }) => api.tenants.setArtifactGovernance(tenantID, body),
    onSuccess: () => invalidateArtifacts(queryClient, tenantID),
  });
}

export function useClearGovernanceOverride(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (params: {
      ecosystem: string;
      name: string;
      version?: string;
    }) => api.tenants.clearArtifactGovernance(tenantID, params),
    onSuccess: () => invalidateArtifacts(queryClient, tenantID),
  });
}
