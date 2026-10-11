// Tenant > Blocked packages queries (internal/api/blocked_artifacts.go). Every key sits under ["blocked-artifacts",
// tenantID], so one invalidation refreshes the list and an open entry.
import {
  keepPreviousData,
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request } from "../api";
import { queryString } from "../query-string";
import type {
  BlockedEntry,
  BlockedFilters,
  BlockedPage,
} from "../types-blocked";

const base = (tenantID: string) =>
  `/api/v1/tenants/${tenantID}/security/blocked-artifacts`;

export const blockedApi = {
  list: (
    tenantID: string,
    filters: BlockedFilters,
    page: { cursor?: string; limit?: number },
    signal?: AbortSignal,
  ) =>
    request<BlockedPage>(
      "GET",
      `${base(tenantID)}${queryString({
        status: filters.status.join(","),
        gate: filters.gate.join(","),
        ecosystem: filters.ecosystem.join(","),
        q: filters.q,
        cursor: page.cursor,
        limit: page.limit,
      })}`,
      undefined,
      { signal },
    ),
  get: (tenantID: string, id: string, signal?: AbortSignal) =>
    request<BlockedEntry>(
      "GET",
      `${base(tenantID)}/${encodeURIComponent(id)}`,
      undefined,
      { signal },
    ),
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

/** One page, newest refusal first. The cursor only moves forward; the last page shows while the next loads. */
export const blockedListOptions = (
  tenantID: string,
  filters: BlockedFilters,
  cursor: string | undefined,
  limit: number,
) =>
  queryOptions({
    queryKey: blockedKeys.list(tenantID, filters, cursor, limit),
    queryFn: ({ signal }) =>
      blockedApi.list(tenantID, filters, { cursor, limit }, signal),
    placeholderData: keepPreviousData,
  });

export function useBlockedArtifacts(
  tenantID: string,
  filters: BlockedFilters,
  cursor: string | undefined,
  limit: number,
  enabled = true,
) {
  return useQuery({
    ...blockedListOptions(tenantID, filters, cursor, limit),
    enabled,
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
    queryFn: ({ signal }) => blockedApi.get(tenantID, id ?? "", signal),
    enabled: id !== undefined,
  });
}
