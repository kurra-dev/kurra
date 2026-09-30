// Organization Activity queries. Endpoints and keys follow web/src/lib (api.organizations.activity, queries/org-activity.ts).
import { keepPreviousData, useQuery } from "@tanstack/react-query";

import { APIError, request, unwrap } from "../api";
import type {
  ActivityFilters,
  ExportFormat,
  OrgActivityPage,
  OrgMember,
} from "../types-activity";
import { shellApi, shellKeys } from "./shell";

const MINUTE = 60 * 1000;

/** At most one retry, after a short pause, and never for a 4xx: a 403 will not change and must show at once. */
export const ACTIVITY_RETRY_DELAY_MS = 400;
export const retryActivity = (failureCount: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && failureCount < 1;

function queryString(params: object): string {
  const q = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") q.set(key, String(value));
  }
  const qs = q.toString();
  return qs ? `?${qs}` : "";
}

/** The wire's names: the URL says `tenant`, the API says `tenant_id`. */
const wire = (f: ActivityFilters) => ({
  tenant_id: f.tenant,
  actor: f.actor,
  action: f.action,
  from: f.from,
  to: f.to,
});

export const activityApi = {
  activity: (
    orgID: string,
    filters: ActivityFilters,
    page: { cursor?: string; limit?: number },
  ) =>
    request<OrgActivityPage>(
      "GET",
      `/api/v1/organizations/${orgID}/activity${queryString({ ...wire(filters), ...page })}`,
    ),
  members: (orgID: string) =>
    request<{ data: OrgMember[] }>(
      "GET",
      `/api/v1/organizations/${orgID}/members`,
    ).then(unwrap),
  /** enterprise/auditexport: streams every event matching the filters; cursor and limit are ignored server side. */
  exportURL: (orgID: string, filters: ActivityFilters, format: ExportFormat) =>
    `/api/v1/organizations/${orgID}/activity/export${queryString({ ...wire(filters), format })}`,
};

export const activityKey = (
  orgID: string,
  filters: ActivityFilters,
  cursor: string | undefined,
  limit: number,
) => ["org-activity", orgID, filters, cursor ?? null, limit] as const;

/**
 * One page of the feed. The server cursor only moves forward, so a page is a query of its own (keyed on its
 * cursor) and the previous page stays cached; the last page shows while the next one loads.
 */
export function useOrgActivity(
  orgID: string,
  filters: ActivityFilters,
  cursor: string | undefined,
  limit: number,
  enabled = true,
) {
  return useQuery({
    queryKey: activityKey(orgID, filters, cursor, limit),
    queryFn: () => activityApi.activity(orgID, filters, { cursor, limit }),
    placeholderData: keepPreviousData,
    enabled,
    retry: retryActivity,
    retryDelay: ACTIVITY_RETRY_DELAY_MS,
  });
}

export const orgMembersKey = (orgID: string) => ["org-members", orgID] as const;

/** Every person in the organization, to name an event's actor and to fill the User filter. */
export function useOrgMembers(orgID: string, enabled = true) {
  return useQuery({
    queryKey: orgMembersKey(orgID),
    queryFn: () => activityApi.members(orgID),
    staleTime: 5 * MINUTE,
    enabled,
    retry: retryActivity,
    retryDelay: ACTIVITY_RETRY_DELAY_MS,
  });
}

/** Every tenant of the organization (not only mine), to name an event's tenant and to fill the Tenant filter. */
export function useOrgTenantList(orgID: string, enabled = true) {
  return useQuery({
    queryKey: [...shellKeys.myTenants(orgID), "all"] as const,
    queryFn: () => shellApi.orgTenants(orgID),
    staleTime: 5 * MINUTE,
    enabled,
    retry: retryActivity,
    retryDelay: ACTIVITY_RETRY_DELAY_MS,
  });
}
