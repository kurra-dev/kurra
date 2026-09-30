// Organization Activity queries. Endpoints and keys follow web/src/lib (api.organizations.activity, queries/org-activity.ts).
import { keepPreviousData, useQuery } from "@tanstack/react-query";

import { APIError, request, unwrap } from "../api";
import type {
  ActivityFilters,
  ActivityScope,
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

/** The API takes one value per filter, so a multi-value scope is the product of its lists (one request each). */
export function streamsOf(scope: ActivityScope): ActivityFilters[] {
  const one = (l: string[]) => (l.length > 0 ? l : [undefined]);
  return one(scope.tenant).flatMap((tenant) =>
    one(scope.actor).flatMap((actor) =>
      one(scope.action).map((action) => ({
        tenant,
        actor,
        action,
        from: scope.from,
        to: scope.to,
      })),
    ),
  );
}

/** Beyond this many requests a multi-value view is refused rather than fanned out. */
export const MAX_STREAMS = 24;

/** More than one value in a filter: the API cannot do it, so the page is merged from one request per stream. */
export interface MergedActivityPage extends OrgActivityPage {
  merged?: { streams: number; truncated: boolean };
}

async function fetchScope(
  orgID: string,
  scope: ActivityScope,
  cursor: string | undefined,
  limit: number,
): Promise<MergedActivityPage> {
  const streams = streamsOf(scope);
  if (streams.length === 1)
    return activityApi.activity(orgID, streams[0]!, { cursor, limit });
  if (streams.length > MAX_STREAMS)
    throw new APIError(400, "too_many_filters", "Too many filter combinations");
  const pages = await Promise.all(
    streams.map((f) => activityApi.activity(orgID, f, { limit })),
  );
  const all = pages
    .flatMap((p) => p.data)
    .sort((a, b) =>
      a.created_at < b.created_at ? 1 : a.created_at > b.created_at ? -1 : 0,
    );
  const anyMore = pages.some((p) => p.meta.has_more);
  return {
    data: all.slice(0, limit),
    meta: {
      // No cursor: a server cursor belongs to one stream, so the merged view cannot page.
      has_more: false,
      available_actions: [
        ...new Set(pages.flatMap((p) => p.meta.available_actions)),
      ].sort(),
    },
    merged: {
      streams: streams.length,
      truncated: anyMore || all.length > limit,
    },
  };
}

export const activityKey = (
  orgID: string,
  filters: ActivityScope,
  cursor: string | undefined,
  limit: number,
) => ["org-activity", orgID, filters, cursor ?? null, limit] as const;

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
    queryKey: activityKey(orgID, filters, cursor, limit),
    queryFn: () => fetchScope(orgID, filters, cursor, limit),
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
