// Compliance > Governance: the tenant's manual overrides. The key and fetcher are the shell's (queries/shell.ts), so the
// page and the menu's attention count are one request and one cache entry; a change here refreshes the count.
import { useMemo } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { APIError } from "../api";
import { detailApi } from "./package-detail";
import { shellApi } from "./shell";
import type { GovernanceOverride } from "../types-shell";

const retryOnce = (failureCount: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && failureCount < 1;

export const overridesKey = (tenantID: string) =>
  ["governance-overrides", tenantID] as const;

/** Every override of the tenant (GET .../artifacts/governance has no filters and no cursor). */
export function useGovernanceOverrides(tenantID: string, enabled: boolean) {
  return useQuery({
    queryKey: overridesKey(tenantID),
    queryFn: () => shellApi.governance(tenantID),
    enabled,
    // The shell's count query shares this key with a five minute window; the queue is the working surface.
    staleTime: 30_000,
    // One retry for a server error, none for a 4xx: a 403 or a 404 (no enterprise routes) will not change and must show at once.
    retry: retryOnce,
    retryDelay: 400,
  });
}

export interface OverrideRef {
  ecosystem: string;
  name: string;
  version?: string;
}

export interface OverrideInput extends OverrideRef {
  decision: GovernanceOverride["decision"];
  reason?: string;
}

/**
 * The writes of the queue. They do not invalidate by themselves: a bulk change is many calls and one refresh, so the
 * caller decides when (`refresh`). The artifact detail queries are refreshed too (the detail inlines the verdict).
 */
export function useGovernanceWrites(tenantID: string) {
  const queryClient = useQueryClient();
  const set = useMutation({
    mutationFn: (body: OverrideInput) =>
      detailApi.setGovernance(tenantID, body),
  });
  const clear = useMutation({
    mutationFn: (ref: OverrideRef) => detailApi.clearGovernance(tenantID, ref),
  });
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: ["artifact", tenantID] }),
      queryClient.invalidateQueries({ queryKey: overridesKey(tenantID) }),
    ]);
  return useMemo(
    () => ({ set: set.mutateAsync, clear: clear.mutateAsync, refresh }),
    // mutateAsync is stable; refresh only closes over the client and the tenant.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [set.mutateAsync, clear.mutateAsync, queryClient, tenantID],
  );
}
