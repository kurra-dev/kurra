// Organization > Blocked packages query (internal/api/blocked_artifacts.go): every tenant's refusals in one list.
import { keepPreviousData, useQuery } from "@tanstack/react-query";

import { request } from "../api";
import type { BlockedFilters, BlockedPage } from "../types-blocked";
import { ADVISORIES_RETRY_DELAY_MS, retryAdvisories } from "./advisories";

/** The tenant list's filters plus the tenants to look at (none means all of them). */
export interface OrgBlockedFilters extends BlockedFilters {
  tenant: string[];
}

export const orgBlockedKeys = {
  prefix: (orgID: string) => ["org-blocked-artifacts", orgID] as const,
  list: (
    orgID: string,
    filters: OrgBlockedFilters,
    cursor: string | undefined,
    limit: number,
  ) =>
    [
      "org-blocked-artifacts",
      orgID,
      "list",
      filters,
      cursor ?? null,
      limit,
    ] as const,
};

function queryString(params: Record<string, string | number | undefined>) {
  const q = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") q.set(key, String(value));
  }
  const qs = q.toString();
  return qs ? `?${qs}` : "";
}

export const orgBlockedApi = {
  list: (
    orgID: string,
    filters: OrgBlockedFilters,
    page: { cursor?: string; limit?: number },
  ) =>
    request<BlockedPage>(
      "GET",
      `/api/v1/organizations/${orgID}/security/blocked-artifacts${queryString({
        status: filters.status.join(","),
        gate: filters.gate.join(","),
        decision: filters.decision.join(","),
        ecosystem: filters.ecosystem.join(","),
        tenant: filters.tenant.join(","),
        q: filters.q,
        cursor: page.cursor,
        limit: page.limit,
      })}`,
    ),
};

/** One page, newest refusal first; the last page shows while the next loads. */
export function useOrgBlockedArtifacts(
  orgID: string,
  filters: OrgBlockedFilters,
  cursor: string | undefined,
  limit: number,
  enabled = true,
) {
  return useQuery({
    queryKey: orgBlockedKeys.list(orgID, filters, cursor, limit),
    queryFn: () => orgBlockedApi.list(orgID, filters, { cursor, limit }),
    placeholderData: keepPreviousData,
    enabled,
    retry: retryAdvisories,
    retryDelay: ADVISORIES_RETRY_DELAY_MS,
  });
}
