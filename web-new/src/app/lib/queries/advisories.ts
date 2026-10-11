// Security advisories queries. The endpoint and keys follow web/src/lib (api.tenants.securityAdvisories,
// queries/advisories.ts). The enterprise verdict list is shared with the package detail
// (`useAdvisoryVerdicts` in ./package-detail).
import { keepPreviousData, useQuery } from "@tanstack/react-query";

import { request } from "../api";
import { queryString } from "../query-string";
import type { AdvisoriesFilters, AdvisoriesPage } from "../types-advisories";

export const advisoriesApi = {
  list: (
    tenantID: string,
    filters: AdvisoriesFilters,
    page: { cursor?: string; limit?: number },
    signal?: AbortSignal,
  ) =>
    request<AdvisoriesPage>(
      "GET",
      `/api/v1/tenants/${tenantID}/security/advisories${queryString({ ...filters, ...page })}`,
      undefined,
      { signal },
    ),
};

/**
 * What the server was last seen to support, learned from the first multi-value response (`meta.multi_filter`). An
 * older server reads one value per filter (the first), so its page for several values must not be shown as the answer.
 */
let serverMultiFilter: boolean | undefined;
export const resetMultiFilterDetection = () => {
  serverMultiFilter = undefined;
};

const first = (l: string[] | undefined) => (l && l.length > 0 ? [l[0]!] : l);

async function fetchPage(
  tenantID: string,
  filters: AdvisoriesFilters,
  page: { cursor?: string; limit?: number },
  signal?: AbortSignal,
): Promise<AdvisoriesPage> {
  const multi =
    (filters.ecosystem?.length ?? 0) > 1 || (filters.decision?.length ?? 0) > 1;
  if (!multi) return advisoriesApi.list(tenantID, filters, page, signal);
  if (serverMultiFilter !== false) {
    const result = await advisoriesApi.list(tenantID, filters, page, signal);
    if (result.meta.multi_filter === true) {
      serverMultiFilter = true;
      return result;
    }
    serverMultiFilter = false;
  }
  // An older server: ask for the first value of each filter only, and say which filters were cut.
  const singleValueOnly: ("ecosystem" | "decision")[] = [];
  if ((filters.ecosystem?.length ?? 0) > 1) singleValueOnly.push("ecosystem");
  if ((filters.decision?.length ?? 0) > 1) singleValueOnly.push("decision");
  const result = await advisoriesApi.list(
    tenantID,
    {
      ...filters,
      ecosystem: first(filters.ecosystem),
      decision: first(filters.decision),
    },
    page,
    signal,
  );
  return { ...result, singleValueOnly };
}

export const advisoriesKey = (
  tenantID: string,
  filters: AdvisoriesFilters,
  cursor: string | undefined,
  limit: number,
) => ["security-advisories", tenantID, filters, cursor ?? null, limit] as const;

/**
 * One page of the list. The server cursor only moves forward, so a page is a query of its own (keyed on its
 * cursor) and the last page shows while the next one loads.
 */
export function useAdvisories(
  tenantID: string,
  filters: AdvisoriesFilters,
  cursor: string | undefined,
  limit: number,
  enabled = true,
) {
  return useQuery({
    queryKey: advisoriesKey(tenantID, filters, cursor, limit),
    queryFn: ({ signal }) =>
      fetchPage(tenantID, filters, { cursor, limit }, signal),
    placeholderData: keepPreviousData,
    enabled,
  });
}
