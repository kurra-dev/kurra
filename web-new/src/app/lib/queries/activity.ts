// Organization Activity queries. Endpoints and keys follow web/src/lib (api.organizations.activity, queries/org-activity.ts).
import {
  keepPreviousData,
  queryOptions,
  useQuery,
} from "@tanstack/react-query";

import { request, unwrap } from "../api";
import { queryString } from "../query-string";
import type {
  ActivityRequestFilters,
  ActivityScope,
  ExportFormat,
  OrgActivityPage,
  OrgMember,
} from "../types-activity";
import { shellApi, shellKeys } from "./shell";

const MINUTE = 60 * 1000;

/** The wire's names: the URL says `tenant`, the API says `tenant_id`. */
const wire = (f: ActivityRequestFilters) => ({
  tenant_id: f.tenant,
  actor: f.actor,
  action: f.action,
  from: f.from,
  to: f.to,
});

export const activityApi = {
  activity: (
    orgID: string,
    filters: ActivityRequestFilters,
    page: { cursor?: string; limit?: number },
    signal?: AbortSignal,
  ) =>
    request<OrgActivityPage>(
      "GET",
      `/api/v1/organizations/${orgID}/activity${queryString({ ...wire(filters), ...page })}`,
      undefined,
      { signal },
    ),
  members: (orgID: string, signal?: AbortSignal) =>
    request<{ data: OrgMember[] }>(
      "GET",
      `/api/v1/organizations/${orgID}/members`,
      undefined,
      { signal },
    ).then(unwrap),
  /** enterprise/auditexport: streams every event matching the filters; cursor and limit are ignored server side. */
  exportURL: (
    orgID: string,
    filters: ActivityRequestFilters,
    format: ExportFormat,
  ) =>
    `/api/v1/organizations/${orgID}/activity/export${queryString({ ...wire(filters), format })}`,
};

/** The scope as request filters: a list for more than one value, so it goes out as repeated params. */
export function multiOf(scope: ActivityScope): ActivityRequestFilters {
  const pick = (l: string[]) =>
    l.length === 0 ? undefined : l.length === 1 ? l[0] : l;
  return {
    tenant: pick(scope.tenant),
    actor: pick(scope.actor),
    action: pick(scope.action),
    from: scope.from,
    to: scope.to,
  };
}

export const activityKey = (
  orgID: string,
  filters: ActivityScope,
  cursor: string | undefined,
  limit: number,
) => ["org-activity", orgID, filters, cursor ?? null, limit] as const;

/** One page of the feed, as the page reads it and as the route starts it. */
export const orgActivityOptions = (
  orgID: string,
  filters: ActivityScope,
  cursor: string | undefined,
  limit: number,
) =>
  queryOptions({
    queryKey: activityKey(orgID, filters, cursor, limit),
    queryFn: ({ signal }) =>
      activityApi.activity(orgID, multiOf(filters), { cursor, limit }, signal),
    placeholderData: keepPreviousData,
  });

/**
 * One page of the feed. The server cursor only moves forward, so a page is a query of its own (keyed on its
 * cursor) and the previous page stays cached; the last page shows while the next one loads.
 */
export function useOrgActivity(
  orgID: string,
  filters: ActivityScope,
  cursor: string | undefined,
  limit: number,
  enabled = true,
) {
  return useQuery({
    ...orgActivityOptions(orgID, filters, cursor, limit),
    enabled,
  });
}

export const orgMembersKey = (orgID: string) => ["org-members", orgID] as const;

/** Every person in the organization, to name an event's actor and to fill the User filter. */
export function useOrgMembers(orgID: string, enabled = true) {
  return useQuery({
    queryKey: orgMembersKey(orgID),
    queryFn: ({ signal }) => activityApi.members(orgID, signal),
    staleTime: 5 * MINUTE,
    enabled,
  });
}

/** Every tenant of the organization (not only mine), to name an event's tenant and to fill the Tenant filter. */
export function useOrgTenantList(orgID: string, enabled = true) {
  return useQuery({
    queryKey: [...shellKeys.myTenants(orgID), "all"] as const,
    queryFn: ({ signal }) => shellApi.orgTenants(orgID, signal),
    staleTime: 5 * MINUTE,
    enabled,
  });
}
