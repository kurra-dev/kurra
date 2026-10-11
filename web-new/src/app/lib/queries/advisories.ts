// Security advisories queries. The endpoint and keys follow web/src/lib (api.tenants.securityAdvisories,
// queries/advisories.ts). The enterprise verdict list is shared with the package detail
// (`useAdvisoryVerdicts` in ./package-detail).
import {
  keepPreviousData,
  queryOptions,
  useQuery,
} from "@tanstack/react-query";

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

export const advisoriesKey = (
  tenantID: string,
  filters: AdvisoriesFilters,
  cursor: string | undefined,
  limit: number,
) => ["security-advisories", tenantID, filters, cursor ?? null, limit] as const;

/** One page of the list, as the page reads it and as the route starts it. */
export const advisoriesOptions = (
  tenantID: string,
  filters: AdvisoriesFilters,
  cursor: string | undefined,
  limit: number,
) =>
  queryOptions({
    queryKey: advisoriesKey(tenantID, filters, cursor, limit),
    queryFn: ({ signal }) =>
      advisoriesApi.list(tenantID, filters, { cursor, limit }, signal),
    placeholderData: keepPreviousData,
  });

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
    ...advisoriesOptions(tenantID, filters, cursor, limit),
    enabled,
  });
}
