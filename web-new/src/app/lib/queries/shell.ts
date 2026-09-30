// Everything the application shell reads: scope switcher, entitlements and menu counts. Endpoints and
// shapes match web/src/lib/api.ts.
import { useQueries, useQuery } from "@tanstack/react-query";

import { request, unwrap } from "../api";
import type { Me } from "../types";
import type {
  Entitlements,
  GovernanceOverride,
  IdRow,
  ListMeta,
  Organization,
  ShellCounts,
  Tenant,
  TenantSession,
} from "../types-shell";

const tenantPath = (tenantId: string, tail: string) =>
  `/api/v1/tenants/${tenantId}/${tail}`;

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
  upstreams: (tenantId: string) =>
    request<{ data: IdRow[] }>("GET", tenantPath(tenantId, "upstreams")).then(
      unwrap,
    ),
  aptUpstreams: (tenantId: string) =>
    request<{ data: IdRow[] }>(
      "GET",
      tenantPath(tenantId, "apt-upstreams"),
    ).then(unwrap),
  credentials: (tenantId: string) =>
    request<{ data: IdRow[] }>("GET", tenantPath(tenantId, "credentials")).then(
      unwrap,
    ),
  users: (tenantId: string) =>
    request<{ data: IdRow[]; meta: ListMeta }>(
      "GET",
      tenantPath(tenantId, "users"),
    ),
  tokens: (tenantId: string) =>
    request<{ data: IdRow[]; meta: ListMeta }>(
      "GET",
      tenantPath(tenantId, "tokens"),
    ),
  governance: (tenantId: string) =>
    request<{ data: GovernanceOverride[] }>(
      "GET",
      tenantPath(tenantId, "artifacts/governance"),
    ).then(unwrap),
  // Re-scopes the session cookie to another tenant; the caller then reloads.
  switchTenant: (tenantId: string) =>
    request<TenantSession>("POST", tenantPath(tenantId, "sessions")),
  me: () => request<Me>("GET", "/api/v1/me"),
};

export const shellKeys = {
  organizations: ["organizations"] as const,
  myTenants: (orgId: string) => ["my-tenants", orgId] as const,
  entitlements: (orgId: string) => ["entitlements", orgId] as const,
  counts: (tenantId: string, name: string) =>
    ["shell-count", tenantId, name] as const,
};

const MINUTE = 60 * 1000;

/** Every organization the caller belongs to. */
export function useMyOrganizations() {
  return useQuery({
    queryKey: shellKeys.organizations,
    queryFn: shellApi.organizations,
    staleTime: 5 * MINUTE,
  });
}

/** Tenants of `orgId` the caller can switch into. */
export function useMyTenantsInOrg(orgId: string) {
  return useQuery({
    queryKey: shellKeys.myTenants(orgId),
    queryFn: () => shellApi.myTenants(orgId),
    staleTime: 5 * MINUTE,
  });
}

export function useEntitlements(orgId: string) {
  return useQuery({
    queryKey: shellKeys.entitlements(orgId),
    queryFn: () => shellApi.entitlements(orgId),
    staleTime: 5 * MINUTE,
  });
}

/** Whether the caller can read a count source: the permission, and (Governance) the entitlement. */
export interface CountAccess {
  permissions: readonly string[];
  entitlements?: Entitlements;
}

const can = (a: CountAccess, permission: string) =>
  a.permissions.includes(permission);

/**
 * Counts for the menu. Each source is fetched only when the caller may read it (no 403 noise); a source that
 * fails or is paged past its first page stays unknown, so the menu shows no count rather than a wrong one.
 */
export function useShellCounts(
  scope: { tenantId: string; orgId: string },
  access: CountAccess,
) {
  const { tenantId, orgId } = scope;
  const governanceOn =
    can(access, "governance:read") &&
    access.entitlements?.artifact_governance === true;
  const results = useQueries({
    queries: [
      {
        queryKey: shellKeys.counts(tenantId, "upstreams"),
        queryFn: async () => {
          const [oci, apt] = await Promise.all([
            shellApi.upstreams(tenantId),
            shellApi.aptUpstreams(tenantId),
          ]);
          return oci.length + apt.length;
        },
        enabled: can(access, "upstreams:read"),
        staleTime: MINUTE,
      },
      {
        queryKey: shellKeys.counts(tenantId, "credentials"),
        queryFn: async () => (await shellApi.credentials(tenantId)).length,
        enabled: can(access, "credentials:read"),
        staleTime: MINUTE,
      },
      {
        queryKey: shellKeys.counts(tenantId, "members"),
        queryFn: async () => pagedCount(await shellApi.users(tenantId)),
        enabled: can(access, "users:read"),
        staleTime: MINUTE,
      },
      {
        queryKey: shellKeys.counts(tenantId, "tokens"),
        queryFn: async () => pagedCount(await shellApi.tokens(tenantId)),
        enabled: can(access, "tokens:read"),
        staleTime: MINUTE,
      },
      {
        queryKey: shellKeys.counts(tenantId, "governance"),
        queryFn: async () =>
          (await shellApi.governance(tenantId)).filter(
            (o) => o.decision === "quarantine",
          ).length,
        enabled: governanceOn,
        staleTime: MINUTE,
      },
      {
        queryKey: ["shell-count", "org-tenants", orgId],
        queryFn: async () => (await shellApi.orgTenants(orgId)).length,
        enabled: can(access, "org_tenants:read"),
        staleTime: MINUTE,
      },
    ],
  });
  const value = (i: number): number | undefined =>
    results[i]?.data ?? undefined;
  const counts: ShellCounts = {
    upstreams: value(0),
    credentials: value(1),
    members: value(2),
    tokens: value(3),
    governance: value(4),
    tenants: value(5),
  };
  return counts;
}

/** A cursor list gives its size only when it fits on the first page (null: unknown; a query cannot return undefined). */
export function pagedCount(page: {
  data: readonly unknown[];
  meta: ListMeta;
}): number | null {
  return page.meta.has_more ? null : page.data.length;
}
