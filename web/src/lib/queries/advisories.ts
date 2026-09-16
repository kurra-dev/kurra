import { useInfiniteQuery, useQuery } from "@tanstack/react-query";

import { api } from "../api";

// AdvisoriesFilter is the wire-level filter api.tenants.securityAdvisories
// takes — see that method's doc.
export interface AdvisoriesFilter {
  ecosystem?: string;
  min_severity?: string;
}

export const advisoriesKey = (tenantID: string, filter: AdvisoriesFilter) =>
  ["security-advisories", tenantID, filter] as const;

// useAdvisories backs the Security advisories screen — cursor-paginated
// (see api.tenants.securityAdvisories), same useInfiniteQuery shape
// usePackages (lib/queries/packages.ts) already uses.
export function useAdvisories(tenantID: string, filter: AdvisoriesFilter) {
  return useInfiniteQuery({
    queryKey: advisoriesKey(tenantID, filter),
    queryFn: ({ pageParam }) =>
      api.tenants.securityAdvisories(tenantID, { ...filter, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) =>
      lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined,
  });
}

export const advisoryQuarantineVerdictsKey = (tenantID: string) =>
  ["advisory-quarantine-verdicts", tenantID] as const;

// useAdvisoryQuarantineVerdicts backs the package-detail auto-quarantine
// panel — every verdict this tenant has ever computed (enterprise/
// advisoryquarantine/routes.go's listVerdictsHandler), not scoped to one
// artifact server-side; callers filter client-side to the one artifact
// they need (see AdvisoryQuarantinePanel), the same "no per-artifact
// lookup route exists yet" tradeoff the plan calls out.
export function useAdvisoryQuarantineVerdicts(tenantID: string, enabled = true) {
  return useQuery({
    queryKey: advisoryQuarantineVerdictsKey(tenantID),
    // ?? [] guards a test double (or a genuinely empty response missing
    // its envelope) that doesn't know about this route yet — React
    // Query itself refuses a query function that resolves to undefined.
    queryFn: () => api.tenants.listAdvisoryQuarantineVerdicts(tenantID).then((data) => data ?? []),
    enabled,
  });
}
