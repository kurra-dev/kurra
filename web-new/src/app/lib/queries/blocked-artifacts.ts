// Tenant > Blocked packages queries (internal/api/blocked_artifacts.go). Every key sits under ["blocked-artifacts",
// tenantID], so one invalidation refreshes the list and an open entry.
import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request } from "../api";
import type {
  BlockedEntry,
  BlockedFilters,
  BlockedPage,
} from "../types-blocked";
import { ADVISORIES_RETRY_DELAY_MS, retryAdvisories } from "./advisories";

const base = (tenantID: string) =>
  `/api/v1/tenants/${tenantID}/security/blocked-artifacts`;

function queryString(params: Record<string, string | number | undefined>) {
  const q = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") q.set(key, String(value));
  }
  const qs = q.toString();
  return qs ? `?${qs}` : "";
}

export const blockedApi = {
  list: (
    tenantID: string,
    filters: BlockedFilters,
    page: { cursor?: string; limit?: number },
  ) =>
    request<BlockedPage>(
      "GET",
      `${base(tenantID)}${queryString({
        status: filters.status.join(","),
        gate: filters.gate.join(","),
        decision: filters.decision.join(","),
        ecosystem: filters.ecosystem.join(","),
        q: filters.q,
        cursor: page.cursor,
        limit: page.limit,
      })}`,
    ),
  get: (tenantID: string, id: string) =>
    request<BlockedEntry>("GET", `${base(tenantID)}/${encodeURIComponent(id)}`),
  recheck: (tenantID: string, id: string) =>
    request<BlockedEntry>(
      "POST",
      `${base(tenantID)}/${encodeURIComponent(id)}/recheck`,
    ),
};

export const blockedKeys = {
  prefix: (tenantID: string) => ["blocked-artifacts", tenantID] as const,
  list: (
    tenantID: string,
    filters: BlockedFilters,
    cursor: string | undefined,
    limit: number,
  ) =>
    [
      "blocked-artifacts",
      tenantID,
      "list",
      filters,
      cursor ?? null,
      limit,
    ] as const,
  entry: (tenantID: string, id: string) =>
    ["blocked-artifacts", tenantID, "entry", id] as const,
};

const retryOptions = {
  retry: retryAdvisories,
  retryDelay: ADVISORIES_RETRY_DELAY_MS,
};

/** One page, newest refusal first. The cursor only moves forward; the last page shows while the next loads. */
export function useBlockedArtifacts(
  tenantID: string,
  filters: BlockedFilters,
  cursor: string | undefined,
  limit: number,
  enabled = true,
) {
  return useQuery({
    queryKey: blockedKeys.list(tenantID, filters, cursor, limit),
    queryFn: () => blockedApi.list(tenantID, filters, { cursor, limit }),
    placeholderData: keepPreviousData,
    enabled,
    ...retryOptions,
  });
}

/** Re-runs the gate that refused an entry, then refreshes the list and the entry with its new status. */
export function useRecheckBlockedArtifact(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => blockedApi.recheck(tenantID, id),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: blockedKeys.prefix(tenantID) }),
  });
}

export function useBlockedArtifact(tenantID: string, id: string | undefined) {
  return useQuery({
    queryKey: blockedKeys.entry(tenantID, id ?? ""),
    queryFn: () => blockedApi.get(tenantID, id ?? ""),
    enabled: id !== undefined,
    ...retryOptions,
  });
}
