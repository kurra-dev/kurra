// Organization > Tenants queries (internal/api/tenants.go and admin.go): the organization's tenants and the lifecycle calls.
// The menu's tenant count lives under the same ["org-tenants", orgId] prefix, so a write here refreshes it too.
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request } from "../api";
import { meQueryKey } from "../auth";
import type { PurgeTenantResponse, Tenant } from "../types-shell";
import { listOrgTenants, orgTenantsPath } from "./org-tenants-api";
import { shellKeys } from "./shell";

export const orgTenantKeys = {
  prefix: (orgId: string) => ["org-tenants", orgId] as const,
  ledger: (orgId: string, includeDeleted = false) =>
    ["org-tenants", orgId, "ledger", includeDeleted] as const,
};

const base = orgTenantsPath;

/** How often the removed list is read while a purge is running. */
export const PURGE_POLL_MS = 5000;

/** A created or restored tenant. `creator_role` is echoed when `grant_creator` was honoured. */
export type SavedTenant = Tenant & { creator_role?: string };

export interface CreateBody {
  name: string;
  /** Omitted, the server derives it from the name. */
  slug?: string;
  /** A system role to add the caller with, in the same request. */
  grant_creator?: string;
}

export const orgTenantsApi = {
  create: (orgId: string, body: CreateBody) =>
    request<SavedTenant>("POST", base(orgId), body),
  rename: (orgId: string, tenantId: string, name: string) =>
    request<Tenant>("PUT", `${base(orgId)}/${encodeURIComponent(tenantId)}`, {
      name,
    }),
  remove: (orgId: string, tenantId: string) =>
    request<void>("DELETE", `${base(orgId)}/${encodeURIComponent(tenantId)}`),
  /** Brings a removed tenant back (access is not restored); optionally adds the caller in the same request. */
  restore: (orgId: string, tenantId: string, grantCreator?: string) =>
    request<SavedTenant>(
      "POST",
      `${base(orgId)}/${encodeURIComponent(tenantId)}/restore`,
      grantCreator ? { grant_creator: grantCreator } : undefined,
    ),
  /** Starts the irreversible purge of a removed tenant (202): it finishes in the background and then frees the slug. */
  purge: (orgId: string, tenantId: string) =>
    request<PurgeTenantResponse>(
      "POST",
      `${base(orgId)}/${encodeURIComponent(tenantId)}/purge`,
    ),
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

/** Every tenant of the organization, and with `includeDeleted` the removed ones too. */
export const orgTenantsLedgerOptions = (
  orgId: string,
  includeDeleted = false,
) =>
  queryOptions({
    queryKey: orgTenantKeys.ledger(orgId, includeDeleted),
    queryFn: ({ signal }) => listOrgTenants(orgId, { includeDeleted }, signal),
  });

/** Every tenant of the organization, and with `includeDeleted` the removed ones too. Needs org_tenants:read. */
export function useOrgTenantsLedger(
  orgId: string,
  enabled: boolean,
  includeDeleted = false,
) {
  return useQuery({
    ...orgTenantsLedgerOptions(orgId, includeDeleted),
    enabled,
    // A purge finishes in the background: read the removed list again until no tenant is still purging.
    // The default of not refetching in a hidden tab pauses it.
    refetchInterval: includeDeleted
      ? (query) =>
          query.state.data?.tenants.some((t) => t.purge_started_at)
            ? PURGE_POLL_MS
            : false
      : false,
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
    mutationFn: (body: CreateBody) => orgTenantsApi.create(orgId, body),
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

export function useRestoreOrgTenant(orgId: string) {
  const refresh = useRefresh(orgId);
  return useMutation({
    mutationFn: ({
      tenantId,
      grantCreator,
    }: {
      tenantId: string;
      grantCreator?: string;
    }) => orgTenantsApi.restore(orgId, tenantId, grantCreator),
    onSuccess: () => refresh(),
  });
}

export function usePurgeOrgTenant(orgId: string) {
  const refresh = useRefresh(orgId);
  return useMutation({
    mutationFn: (tenantId: string) => orgTenantsApi.purge(orgId, tenantId),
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
