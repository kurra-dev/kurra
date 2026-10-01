// Security advisories queries. The endpoint and keys follow web/src/lib (api.tenants.securityAdvisories,
// queries/advisories.ts). The enterprise verdict list is shared with the package detail
// (`useAdvisoryQuarantineVerdicts` in ./package-detail).
import { keepPreviousData, useQuery } from "@tanstack/react-query";

import { APIError, request } from "../api";
import type { AdvisoriesFilters, AdvisoriesPage } from "../types-advisories";

/** At most one retry, after a short pause, and never for a 4xx: a 403 will not change and must show at once. */
export const ADVISORIES_RETRY_DELAY_MS = 400;
export const retryAdvisories = (failureCount: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && failureCount < 1;

function queryString(params: object): string {
  const q = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") q.set(key, String(value));
  }
  const qs = q.toString();
  return qs ? `?${qs}` : "";
}

export const advisoriesApi = {
  list: (
    tenantID: string,
    filters: AdvisoriesFilters,
    page: { cursor?: string; limit?: number },
  ) =>
    request<AdvisoriesPage>(
      "GET",
      `/api/v1/tenants/${tenantID}/security/advisories${queryString({ ...filters, ...page })}`,
    ),
};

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
    queryFn: () => advisoriesApi.list(tenantID, filters, { cursor, limit }),
    placeholderData: keepPreviousData,
    enabled,
    retry: retryAdvisories,
    retryDelay: ADVISORIES_RETRY_DELAY_MS,
  });
}
