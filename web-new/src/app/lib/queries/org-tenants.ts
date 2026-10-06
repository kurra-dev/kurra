// Organization > Tenants queries (internal/api/tenants.go and admin.go): the organization's tenants and the lifecycle calls.
// The menu's tenant count lives under the same ["org-tenants", orgId] prefix, so a write here refreshes it too.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { APIError, request } from "../api";
import { meQueryKey } from "../auth";
import type { Tenant } from "../types-shell";
import { shellKeys } from "./shell";

/** Server page size (the most it allows); the ledger reads every page. */
const PAGE = 200;
/** A guard against a cursor that never ends: 5,000 tenants is far beyond any organization. */
const MAX_PAGES = 25;

export const orgTenantKeys = {
  prefix: (orgId: string) => ["org-tenants", orgId] as const,
  ledger: (orgId: string) => ["org-tenants", orgId, "ledger"] as const,
};

const base = (orgId: string) => `/api/v1/organizations/${orgId}/tenants`;

interface Page {
  data: Tenant[];
  meta?: { has_more?: boolean; next_cursor?: string };
}

export const orgTenantsApi = {
  /** Every tenant of the organization, by name (the server's order), reading each page. */
  listAll: async (orgId: string): Promise<Tenant[]> => {
    const all: Tenant[] = [];
    let cursor: string | undefined;
    for (let i = 0; i < MAX_PAGES; i++) {
      const query = `?limit=${PAGE}${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`;
      const page = await request<Page>("GET", `${base(orgId)}${query}`);
      all.push(...page.data);
      cursor = page.meta?.has_more ? page.meta.next_cursor : undefined;
      if (!cursor) break;
    }
    return all;
  },
  /** The server derives nothing: the slug is the caller's (unique among live tenants, immutable). */
  create: (orgId: string, body: { name: string; slug: string }) =>
    request<Tenant>("POST", base(orgId), body),
  rename: (orgId: string, tenantId: string, name: string) =>
    request<Tenant>("PUT", `${base(orgId)}/${encodeURIComponent(tenantId)}`, {
      name,
    }),
  remove: (orgId: string, tenantId: string) =>
    request<void>("DELETE", `${base(orgId)}/${encodeURIComponent(tenantId)}`),
  /** Gives an organization member a role in the tenant (an upsert). */
  grant: (
    orgId: string,
    tenantId: string,
    body: { email: string; role: string },
  ) =>
    request<unknown>(
      "POST",
      `${base(orgId)}/${encodeURIComponent(tenantId)}/members`,
      body,
    ),
};

/** One retry for a server error, none for a 4xx (a 403 will not change). */
const retry = (count: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && count < 1;

/** Every tenant of the organization. Needs org_tenants:read. */
export function useOrgTenantsLedger(orgId: string, enabled: boolean) {
  return useQuery({
    queryKey: orgTenantKeys.ledger(orgId),
    queryFn: () => orgTenantsApi.listAll(orgId),
    enabled,
    retry,
    staleTime: 30_000,
  });
}

/** What every write refreshes: this ledger, the menu count, the switcher and the people (their tenant accounts). */
function useRefresh(orgId: string) {
  const client = useQueryClient();
  return () =>
    Promise.all([
      client.invalidateQueries({ queryKey: orgTenantKeys.prefix(orgId) }),
      client.invalidateQueries({ queryKey: shellKeys.myTenants(orgId) }),
      client.invalidateQueries({ queryKey: ["org-members", orgId] }),
    ]);
}

export function useCreateOrgTenant(orgId: string) {
  const refresh = useRefresh(orgId);
  return useMutation({
    mutationFn: (body: { name: string; slug: string }) =>
      orgTenantsApi.create(orgId, body),
    onSuccess: () => refresh(),
  });
}

export function useRenameOrgTenant(orgId: string) {
  const client = useQueryClient();
  const refresh = useRefresh(orgId);
  return useMutation({
    mutationFn: ({ tenantId, name }: { tenantId: string; name: string }) =>
      orgTenantsApi.rename(orgId, tenantId, name),
    // The current tenant's name is part of the identity (the scope switcher shows it).
    onSuccess: () =>
      Promise.all([
        refresh(),
        client.invalidateQueries({ queryKey: meQueryKey }),
      ]),
  });
}

export function useDeleteOrgTenant(orgId: string) {
  const refresh = useRefresh(orgId);
  return useMutation({
    mutationFn: (tenantId: string) => orgTenantsApi.remove(orgId, tenantId),
    onSuccess: () => refresh(),
  });
}

export function useGrantTenantAccess(orgId: string) {
  const refresh = useRefresh(orgId);
  return useMutation({
    mutationFn: ({
      tenantId,
      ...body
    }: {
      tenantId: string;
      email: string;
      role: string;
    }) => orgTenantsApi.grant(orgId, tenantId, body),
    onSuccess: () => refresh(),
  });
}
