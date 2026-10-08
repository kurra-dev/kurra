// Blocked packages > Exceptions and Manual blocks: the tenant's overrides, read whole per decision (filters, selection
// and counts are client side) and written with set, clear and the batch route.
import { useMemo } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { APIError, request } from "../api";
import { detailApi } from "./package-detail";
import { shellApi } from "./shell";

const retryOnce = (failureCount: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && failureCount < 1;

export const overridesKey = (tenantID: string) =>
  ["governance-overrides", tenantID] as const;
const listKey = (tenantID: string, decision: "block" | "allow") =>
  [...overridesKey(tenantID), "list", decision] as const;

function useList<T>(
  tenantID: string,
  decision: "block" | "allow",
  enabled: boolean,
  select: (r: Awaited<ReturnType<typeof shellApi.governance>>) => T,
) {
  return useQuery({
    queryKey: listKey(tenantID, decision),
    queryFn: () => shellApi.governance(tenantID, decision),
    select,
    enabled,
    staleTime: 30_000,
    // One retry for a server error, none for a 4xx: a 403 or a 404 (no enterprise routes) will not change and must show at once.
    retry: retryOnce,
    retryDelay: 400,
  });
}

/** Every override of one decision (`block`: manual blocks, `allow`: exceptions). */
export function useGovernanceOverrides(
  tenantID: string,
  decision: "block" | "allow",
  enabled: boolean,
) {
  return useList(tenantID, decision, enabled, (r) => r.data);
}

/**
 * What the server advertises in the list's `meta`: `batch` is true when POST .../governance/batch exists. An older
 * server sends no `meta`, so this is false and the page falls back to one call per row. Unknown (false) until loaded.
 */
export function useGovernanceBatchSupport(tenantID: string, enabled: boolean) {
  return (
    useList(tenantID, "block", enabled, (r) => r.meta?.batch === true).data ??
    false
  );
}

export interface OverrideRef {
  ecosystem: string;
  name: string;
  version?: string;
}

/** A manual block; setting one again replaces what was there. */
export interface OverrideInput extends OverrideRef {
  decision: "block";
  reason?: string;
}

/** One entry of the batch route: Clear is `clear`, Undo is `set`. */
export type BatchEntry =
  | {
      action: "clear";
      ecosystem: string;
      name: string;
      version?: string;
      reason?: string;
    }
  | ({ action: "set" } & OverrideInput);

/**
 * The writes of the manual-blocks list. They do not invalidate by themselves: a bulk change is many calls and one
 * refresh, so the caller decides when (`refresh`). The artifact detail queries are refreshed too (the detail inlines
 * the verdict). `batch` is all or nothing (one transaction): an error means nothing changed.
 */
export function useGovernanceWrites(tenantID: string) {
  const queryClient = useQueryClient();
  const set = useMutation({
    mutationFn: (body: OverrideInput) =>
      detailApi.setGovernance(tenantID, body),
  });
  const clear = useMutation({
    mutationFn: (ref: OverrideRef & { reason?: string }) =>
      detailApi.clearGovernance(tenantID, ref),
  });
  const batch = useMutation({
    mutationFn: (entries: readonly BatchEntry[]) =>
      request<unknown>(
        "POST",
        `/api/v1/tenants/${tenantID}/artifacts/governance/batch`,
        { entries },
      ),
  });
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: ["artifact", tenantID] }),
      queryClient.invalidateQueries({ queryKey: overridesKey(tenantID) }),
      queryClient.invalidateQueries({
        queryKey: ["blocked-artifacts", tenantID],
      }),
    ]);
  return useMemo(
    () => ({
      set: set.mutateAsync,
      clear: clear.mutateAsync,
      batch: batch.mutateAsync,
      refresh,
    }),
    // mutateAsync is stable; refresh only closes over the client and the tenant.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [
      set.mutateAsync,
      clear.mutateAsync,
      batch.mutateAsync,
      queryClient,
      tenantID,
    ],
  );
}
