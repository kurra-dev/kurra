// Everything the application shell reads: scope switcher, entitlements and menu counts. Endpoints and
// shapes match web/src/lib/api.ts.
import { useQueries, useQuery } from "@tanstack/react-query";

import { APIError, isOutage, request, unwrap } from "../api";
import { useAuth } from "../auth";
import { countOrgTenants } from "./org-tenants-api";
import { registriesApi, registryKeys } from "./registries";
import type { ShellSectionId } from "@/components/shell";
import type { Me } from "../types";
import type {
  Entitlements,
  GovernanceListMeta,
  GovernanceOverride,
  IdRow,
  ListMeta,
  Organization,
  ShellCounts,
  Tenant,
  TenantSession,
} from "../types-shell";

const PAGE_LIMIT = 200; // pagination.MaxLimit

const pageQuery = (cursor?: string) =>
  `?limit=${PAGE_LIMIT}${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`;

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
  organizations: () =>
    request<{ data: Organization[] }>("GET", "/api/v1/organizations").then(
      unwrap,
    ),
  myTenants: (orgId: string) =>
    request<{ data: Tenant[] }>(
      "GET",
      `/api/v1/organizations/${orgId}/tenants/mine`,
    ).then(unwrap),
  orgTenants: (orgId: string) =>
    request<{ data: Tenant[] }>(
      "GET",
      `/api/v1/organizations/${orgId}/tenants`,
    ).then(unwrap),
  entitlements: (orgId: string) =>
    request<Entitlements>("GET", `/api/v1/organizations/${orgId}/entitlements`),
  /** The tenant's view of the plan: the flags and max_upstreams, never seats (they belong to the organization route). */
  tenantEntitlements: (tenantId: string) =>
    request<Entitlements>("GET", tenantPath(tenantId, "entitlements")).then(
      withoutOrganizationFields,
    ),
  credentials: (tenantId: string) =>
    request<{ data: IdRow[] }>(
      "GET",
      tenantPath(tenantId, "upstream-credentials"),
    ).then(unwrap),
  // One cursor page (contributing/api.md section 9); the server clamps limit to 200.
  users: (tenantId: string, cursor?: string) =>
    request<{ data: IdRow[]; meta: ListMeta }>(
      "GET",
      tenantPath(tenantId, `users${pageQuery(cursor)}`),
    ),
  tokens: (tenantId: string, cursor?: string) =>
    request<{ data: IdRow[]; meta: ListMeta }>(
      "GET",
      tenantPath(tenantId, `tokens${pageQuery(cursor)}`),
    ),
  /** Every override of the tenant. `meta` is only there on a server with the filtered list (docs: GET .../governance). */
  governance: (tenantId: string) =>
    request<{ data: GovernanceOverride[]; meta?: GovernanceListMeta }>(
      "GET",
      tenantPath(tenantId, "artifacts/governance"),
    ),
  /** The Isolated total for the menu: one cheap row plus `meta.total` where the server has it. */
  governanceIsolated: async (tenantId: string): Promise<number> => {
    const res = await request<{
      data: GovernanceOverride[];
      meta?: GovernanceListMeta;
    }>(
      "GET",
      tenantPath(tenantId, "artifacts/governance?decision=quarantine&limit=1"),
    );
    // An older server ignores the params and sends the whole list: count it here.
    return typeof res.meta?.total === "number"
      ? res.meta.total
      : res.data.filter((o) => o.decision === "quarantine").length;
  },
  // Re-scopes the session cookie to another tenant; the caller then reloads.
  switchTenant: (tenantId: string) =>
    request<TenantSession>("POST", tenantPath(tenantId, "sessions")),
  me: () => request<Me>("GET", "/api/v1/me"),
};

export const shellKeys = {
  organizations: ["organizations"] as const,
  myTenants: (orgId: string) => ["my-tenants", orgId] as const,
  entitlements: (orgId: string) => ["entitlements", orgId] as const,
  tenantEntitlements: (orgId: string, tenantId: string) =>
    ["entitlements", orgId, "tenant", tenantId] as const,
  counts: (tenantId: string, name: string) =>
    ["shell-count", tenantId, name] as const,
};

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
    queryFn: shellApi.organizations,
    staleTime: 5 * MINUTE,
    retry: shellRetry,
  });
}

/** Tenants of `orgId` the caller can switch into. */
export function useMyTenantsInOrg(orgId: string) {
  return useQuery({
    queryKey: shellKeys.myTenants(orgId),
    queryFn: () => shellApi.myTenants(orgId),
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
  queryFn: () => Promise<Entitlements | null>;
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
        queryFn: () => shellApi.entitlements(orgId),
        readable: true,
      };
    case "tenant":
      return {
        queryKey: shellKeys.tenantEntitlements(orgId, tenantId),
        queryFn: () =>
          shellApi.tenantEntitlements(tenantId).catch(unknownWhenRefused),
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

/** Whether the caller can read a count source: the permission, and (Governance) the entitlement. */
export interface CountAccess {
  permissions: readonly string[];
  entitlements?: Entitlements;
}

/** What the menu shows right now: only visible counts are fetched. */
export interface CountVisibility {
  /** Sections whose sub-links (and their counts) are on screen: expanded and the full menu or open drawer showing. */
  sections: readonly ShellSectionId[];
  /** The Governance attention count also shows on a collapsed heading and the rail dot, so it needs a visible menu of any form. */
  attention: boolean;
}

const can = (a: CountAccess, permission: string) =>
  a.permissions.includes(permission);

/** One cursor page as a count: exact only when the first page is the whole list, else unknown (null). */
export async function firstPageCount(
  page: () => Promise<{ data: readonly unknown[]; meta: ListMeta }>,
): Promise<number | null> {
  const res = await page();
  return res.meta.has_more ? null : res.data.length;
}

const base = { staleTime: COUNT_STALE, refetchOnWindowFocus: false } as const;

/**
 * The count queries the menu needs now. Lists that pages already load (mirrors, hosted registries, credentials, governance,
 * organization tenants) reuse the pages' query keys and fetchers, so a page load and a count share one request (Governance is the exception: its count asks the server for just the total);
 * Members and Tokens read one page of 200 and stay unknown when there is more, never following cursors.
 * A source is fetched only when its section is visible and the caller may read it (no 403 noise).
 */
export function shellCountQueries(
  scope: { tenantId: string; orgId: string },
  access: CountAccess,
  visible: CountVisibility,
) {
  const { tenantId, orgId } = scope;
  const shown = (section: ShellSectionId) => visible.sections.includes(section);
  const governanceOn =
    visible.attention &&
    can(access, "governance:read") &&
    access.entitlements?.artifact_governance === true;
  return {
    // The active registries of each kind: the same key and fetcher as the Mirrors and Hosted pages, so one request serves both.
    mirrors: {
      ...base,
      queryKey: registryKeys.list(tenantId, "mirror", "active"),
      queryFn: () => registriesApi.list(tenantId, "mirror", "active"),
      enabled: shown("registry") && can(access, "registries:read"),
    },
    hosted: {
      ...base,
      queryKey: registryKeys.list(tenantId, "hosted", "active"),
      queryFn: () => registriesApi.list(tenantId, "hosted", "active"),
      enabled: shown("registry") && can(access, "registries:read"),
    },
    credentials: {
      ...base,
      queryKey: ["credentials", tenantId] as const,
      queryFn: () => shellApi.credentials(tenantId),
      enabled: shown("registry") && can(access, "credentials:read"),
    },
    members: {
      ...base,
      queryKey: shellKeys.counts(tenantId, "members"),
      queryFn: () => firstPageCount(() => shellApi.users(tenantId)),
      enabled: shown("access") && can(access, "users:read"),
    },
    tokens: {
      ...base,
      queryKey: shellKeys.counts(tenantId, "tokens"),
      queryFn: () => firstPageCount(() => shellApi.tokens(tenantId)),
      enabled: shown("access") && can(access, "tokens:read"),
    },
    governance: {
      ...base,
      // Under the overrides key's prefix, so every governance write (here or on a package page) refreshes it.
      queryKey: ["governance-overrides", tenantId, "isolated-count"] as const,
      queryFn: () => shellApi.governanceIsolated(tenantId),
      enabled: governanceOn,
    },
    tenants: {
      ...base,
      queryKey: ["org-tenants", orgId] as const,
      queryFn: () => countOrgTenants(orgId),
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
  const [mirrors, hosted, credentials, members, tokens, governance, tenants] =
    useQueries({
      queries: [
        q.mirrors,
        q.hosted,
        q.credentials,
        q.members,
        q.tokens,
        q.governance,
        q.tenants,
      ],
    });
  const known = (n: number | null | undefined) => n ?? undefined;
  return {
    mirrors: mirrors.data?.length,
    // A plan without hosted registries and none to show: no count (0 would only be noise).
    hosted:
      hosted.data &&
      (hosted.data.length > 0 || access.entitlements?.hosted_registry)
        ? hosted.data.length
        : undefined,
    credentials: credentials.data?.length,
    members: known(members.data),
    tokens: known(tokens.data),
    governance: governance.data,
    tenants: tenants.data,
  };
}
