// Organization Activity queries. Endpoints and keys follow web/src/lib (api.organizations.activity, queries/org-activity.ts).
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { t } from "@lingui/core/macro";

import { APIError, request, unwrap } from "../api";
import type {
  ActivityRequestFilters,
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
    if (Array.isArray(value)) {
      for (const v of value) if (v !== "") q.append(key, String(v));
    } else if (value !== undefined && value !== "") q.set(key, String(value));
  }
  const qs = q.toString();
  return qs ? `?${qs}` : "";
}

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

/** Fallback for a server without `meta.multi_filter`: one stream per combination of the selected values. */
export function streamsOf(scope: ActivityScope): ActivityRequestFilters[] {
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

/** More than one value in some filter. */
export const isMultiValue = (scope: ActivityScope) =>
  scope.tenant.length > 1 || scope.actor.length > 1 || scope.action.length > 1;

/** Beyond this many requests the fallback refuses a multi-value view rather than fanning out. */
export const MAX_STREAMS = 24;

/** Set only by the fallback: the page was merged client side from `streams` requests (no cursor, no paging). */
export interface MergedActivityPage extends OrgActivityPage {
  merged?: { streams: number; truncated: boolean };
}

/**
 * What the server was last seen to support, learned from the first multi-value response (`meta.multi_filter`).
 * An older server ignores repeated params and answers for the first value only, so its page must not be used.
 */
let serverMultiFilter: boolean | undefined;
export const resetMultiFilterDetection = () => {
  serverMultiFilter = undefined;
};

async function fetchMerged(
  orgID: string,
  scope: ActivityScope,
  limit: number,
): Promise<MergedActivityPage> {
  const streams = streamsOf(scope);
  if (streams.length > MAX_STREAMS)
    throw new APIError(
      400,
      "too_many_filters",
      t({
        id: "app-lib-rest.activity-too-many-filters",
        message:
          "Too many filter combinations are selected. Choose fewer values.",
        comment:
          "Secondary detail of an error on the Activity page. Filters here are tenant, member and action values that narrow the list of events. The page can't combine more than 24 combinations at once.",
      }),
    );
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
      multi_filter: false,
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

async function fetchScope(
  orgID: string,
  scope: ActivityScope,
  cursor: string | undefined,
  limit: number,
): Promise<MergedActivityPage> {
  if (!isMultiValue(scope))
    return activityApi.activity(orgID, multiOf(scope), { cursor, limit });
  if (serverMultiFilter !== false) {
    const page = await activityApi.activity(orgID, multiOf(scope), {
      cursor,
      limit,
    });
    if (page.meta.multi_filter === true) {
      serverMultiFilter = true;
      return page;
    }
    serverMultiFilter = false;
  }
  return fetchMerged(orgID, scope, limit);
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
