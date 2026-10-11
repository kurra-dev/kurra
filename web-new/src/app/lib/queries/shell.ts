// Everything the application shell reads: scope switcher, entitlements and menu counts. Endpoints and
// shapes match web/src/lib/api.ts.
import { useQueries, useQuery } from "@tanstack/react-query";

import { APIError, isOutage, request, unwrap } from "../api";
import type { Schema } from "../api-types";
import { useAuth } from "../auth";
import { TENANT_COUNTS_KEY } from "../query-client";
import { queryString } from "../query-string";
import { countOrgTenants } from "./org-tenants-api";
import type { ShellSectionId } from "@/components/shell";
import type { Me } from "../types";
import type {
  Entitlements,
  GovernanceListMeta,
  GovernanceOverride,
  Organization,
  ShellCounts,
  Tenant,
  TenantSession,
} from "../types-shell";

type TenantCounts = Schema<"TenantCounts">;

const tenantPath = (tenantId: string, tail: string) =>
  `/api/v1/tenants/${tenantId}/${tail}`;

function withoutOrganizationFields(plan: Entitlements): Entitlements {
  const rest = { ...plan };
  delete rest.max_tenants;
  delete rest.max_members;
  delete rest.member_count;
  return rest;
}

export const shellApi = {
  organizations: (signal?: AbortSignal) =>
    request<{ data: Organization[] }>(
      "GET",
      "/api/v1/organizations",
      undefined,
      { signal },
    ).then(unwrap),
  myTenants: (orgId: string, signal?: AbortSignal) =>
    request<{ data: Tenant[] }>(
      "GET",
      `/api/v1/organizations/${orgId}/tenants/mine`,
      undefined,
      { signal },
    ).then(unwrap),
  orgTenants: (orgId: string, signal?: AbortSignal) =>
    request<{ data: Tenant[] }>(
      "GET",
      `/api/v1/organizations/${orgId}/tenants`,
      undefined,
      { signal },
    ).then(unwrap),
  entitlements: (orgId: string, signal?: AbortSignal) =>
    request<Entitlements>(
      "GET",
      `/api/v1/organizations/${orgId}/entitlements`,
      undefined,
      { signal },
    ),
  /** The tenant's view of the plan: the flags and max_upstreams, never seats (they belong to the organization route). */
  tenantEntitlements: (tenantId: string, signal?: AbortSignal) =>
    request<Entitlements>(
      "GET",
      tenantPath(tenantId, "entitlements"),
      undefined,
      { signal },
    ).then(withoutOrganizationFields),
  /** How many registries, credentials, members and tokens the tenant has: only the ones the caller may list. */
  counts: (tenantId: string, signal?: AbortSignal) =>
    request<TenantCounts>("GET", tenantPath(tenantId, "counts"), undefined, {
      signal,
    }),
  /** The tenant's overrides, only those of one decision when given. `meta` is only there on a server with the filtered list. */
  governance: (
    tenantId: string,
    decision?: "block" | "allow",
    signal?: AbortSignal,
  ) =>
    request<{ data: GovernanceOverride[]; meta?: GovernanceListMeta }>(
      "GET",
      tenantPath(tenantId, `artifacts/governance${queryString({ decision })}`),
      undefined,
      { signal },
    ),
  // Re-scopes the session cookie to another tenant; the caller then reloads.
  switchTenant: (tenantId: string) =>
    request<TenantSession>("POST", tenantPath(tenantId, "sessions")),
  me: (signal?: AbortSignal) =>
    request<Me>("GET", "/api/v1/me", undefined, { signal }),
};

export const shellKeys = {
  organizations: ["organizations"] as const,
  myTenants: (orgId: string) => ["my-tenants", orgId] as const,
  entitlements: (orgId: string) => ["entitlements", orgId] as const,
  tenantEntitlements: (orgId: string, tenantId: string) =>
    ["entitlements", orgId, "tenant", tenantId] as const,
};

export const tenantCountsKey = (tenantId: string) =>
  [TENANT_COUNTS_KEY, tenantId] as const;

const MINUTE = 60 * 1000;
// Counts are decoration: fetched once per load, kept for five minutes (web/'s long-lived queries), never on focus.
const COUNT_STALE = 5 * MINUTE;

/** Every organization the caller belongs to. */
// The frame shows the unavailable page when these two fail because the backend is down, so one retry is enough
// there; any other failure keeps the default.
const shellRetry = (count: number, error: unknown) =>
  count < (isOutage(error) ? 1 : 3);

export function useMyOrganizations() {
  return useQuery({
    queryKey: shellKeys.organizations,
    queryFn: ({ signal }) => shellApi.organizations(signal),
    staleTime: 5 * MINUTE,
    retry: shellRetry,
  });
}

/** Tenants of `orgId` the caller can switch into. */
export function useMyTenantsInOrg(orgId: string) {
  return useQuery({
    queryKey: shellKeys.myTenants(orgId),
    queryFn: ({ signal }) => shellApi.myTenants(orgId, signal),
    staleTime: 5 * MINUTE,
    retry: shellRetry,
  });
}

/** The organization permission that reads the plan with its seats; it comes only from an organization role. */
export const ENTITLEMENTS_READ = "entitlements:read";
/** The tenant permission that reads the tenant's view of the plan (no seats); every system role holds it. */
export const TENANTS_READ = "tenants:read";

/** Where the caller can read the plan: the organization route (with seats), the tenant's view, or nowhere. */
export type PlanRoute = "organization" | "tenant" | null;

export function planRoute(permissions: readonly string[]): PlanRoute {
  if (permissions.includes(ENTITLEMENTS_READ)) return "organization";
  if (permissions.includes(TENANTS_READ)) return "tenant";
  return null;
}

// A tenant view that is refused or missing (an older server has no such route) leaves the plan unknown.
function unknownWhenRefused(error: unknown): null {
  if (
    error instanceof APIError &&
    (error.status === 403 || error.status === 404)
  )
    return null;
  throw error;
}

export interface PlanQuery {
  queryKey: readonly unknown[];
  queryFn: (context?: { signal?: AbortSignal }) => Promise<Entitlements | null>;
  /** False: nothing is requested and the plan is null at once. */
  readable: boolean;
}

/** How to read the plan by `route`; the shell and the package page share it so they share one cache entry. */
export function entitlementsQuery(
  route: PlanRoute,
  orgId: string,
  tenantId: string,
): PlanQuery {
  switch (route) {
    case "organization":
      return {
        queryKey: shellKeys.entitlements(orgId),
        queryFn: (context) => shellApi.entitlements(orgId, context?.signal),
        readable: true,
      };
    case "tenant":
      return {
        queryKey: shellKeys.tenantEntitlements(orgId, tenantId),
        queryFn: (context) =>
          shellApi
            .tenantEntitlements(tenantId, context?.signal)
            .catch(unknownWhenRefused),
        readable: true,
      };
    default:
      return {
        queryKey: [...shellKeys.entitlements(orgId), "unreadable"],
        queryFn: () => Promise.resolve(null),
        readable: false,
      };
  }
}

/**
 * The plan: the organization route with `entitlements:read` (it also carries seats and max_tenants), else the tenant's
 * view with `tenants:read` (flags and max_upstreams only). `null` when neither is readable (settled at once, nothing is
 * requested) or the tenant view is refused or missing. Null means unknown, not unlicensed, so pages treat it as unlocked
 * and let the server decide.
 */
export function useEntitlements(orgId: string) {
  const { me } = useAuth();
  const q = entitlementsQuery(planRoute(me.permissions), orgId, me.tenant.id);
  return useQuery<Entitlements | null>({
    queryKey: q.queryKey,
    queryFn: q.queryFn,
    initialData: q.readable ? undefined : null,
    staleTime: q.readable ? 5 * MINUTE : Infinity,
  });
}

/** Known to lack `flag`: false while loading, after a failure and when the plan is unknown (null). */
export function planLacks(
  plan: Entitlements | null | undefined,
  flag: keyof Entitlements,
): boolean {
  return plan !== null && plan !== undefined && plan[flag] !== true;
}

/** May use `flag`: licensed, or the plan is unknown to this caller (the server still decides). */
export function planAllows(
  plan: Entitlements | null | undefined,
  flag: keyof Entitlements,
): boolean {
  return plan === null || plan?.[flag] === true;
}

/** Whether the caller can read a count source: the permission and, where a plan gates it, the entitlement. */
export interface CountAccess {
  permissions: readonly string[];
  entitlements?: Entitlements;
}

/** What the menu shows right now: only visible counts are fetched. */
export interface CountVisibility {
  /** Sections whose sub-links (and their counts) are on screen: expanded and the full menu or open drawer showing. */
  sections: readonly ShellSectionId[];
}

const can = (a: CountAccess, permission: string) =>
  a.permissions.includes(permission);

const base = { staleTime: COUNT_STALE, refetchOnWindowFocus: false } as const;

/**
 * The count queries the menu needs now: one request for everything the tenant counts (the server leaves out what the
 * caller may not list), and the organization's tenant count, which is the organization's to give. Each is asked for only
 * while a section that shows it is on screen, and only by a caller allowed to read it (no 403 noise).
 */
export function shellCountQueries(
  scope: { tenantId: string; orgId: string },
  access: CountAccess,
  visible: CountVisibility,
) {
  const { tenantId, orgId } = scope;
  const shown = (section: ShellSectionId) => visible.sections.includes(section);
  return {
    counts: {
      ...base,
      queryKey: tenantCountsKey(tenantId),
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        shellApi.counts(tenantId, signal),
      enabled:
        (shown("registry") || shown("access")) && can(access, TENANTS_READ),
    },
    tenants: {
      ...base,
      queryKey: ["org-tenants", orgId] as const,
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        countOrgTenants(orgId, signal),
      enabled: shown("organization") && can(access, "org_tenants:read"),
    },
  };
}

/** Counts for the menu; a source that is not loaded, failed or is unknown stays undefined (no count shown). */
export function useShellCounts(
  scope: { tenantId: string; orgId: string },
  access: CountAccess,
  visible: CountVisibility,
): ShellCounts {
  const q = shellCountQueries(scope, access, visible);
  const [counts, tenants] = useQueries({ queries: [q.counts, q.tenants] });
  return toShellCounts(counts.data, tenants.data, access.entitlements);
}

/** The menu's counts from what the server sent; a count it left out stays undefined (none is shown). */
export function toShellCounts(
  counts: TenantCounts | undefined,
  tenants: number | undefined,
  plan: Entitlements | undefined,
): ShellCounts {
  return {
    mirrors: counts?.mirrors,
    // A plan without hosted registries and none to show: no count (0 would only be noise).
    hosted:
      counts?.hosted !== undefined &&
      (counts.hosted > 0 || plan?.hosted_registry)
        ? counts.hosted
        : undefined,
    credentials: counts?.credentials,
    members: counts?.members,
    tokens: counts?.tokens,
    tenants,
  };
}
