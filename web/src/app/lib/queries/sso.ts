// Organization > Settings > Single sign-on queries (enterprise/sso/routes.go). Every route needs sso_connections:read or
// :write on the organization and the `sso` entitlement. Mutations that carry a client secret keep no copy of it in the
// cache (`gcTime: 0`).
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request, unwrap } from "../api";
import type {
  CreateSsoBindingsBody,
  CreateSsoConnectionBody,
  CreateSsoPendingLinkBody,
  SsoBinding,
  SsoConnection,
  SsoOrgRoleRule,
  SsoPendingLink,
  SsoUnclaimedAccount,
  UpdateSsoBindingBody,
  UpdateSsoConnectionBody,
} from "../types-sso";

export const ssoKeys = {
  prefix: (orgId: string) => ["sso", orgId] as const,
  connections: (orgId: string) => ["sso", orgId, "connections"] as const,
  bindings: (orgId: string, connectionId: string) =>
    ["sso", orgId, "bindings", connectionId] as const,
  orgRoleRules: (orgId: string, connectionId: string) =>
    ["sso", orgId, "org-role-rules", connectionId] as const,
  pendingLinks: (orgId: string, connectionId: string) =>
    ["sso", orgId, "pending-links", connectionId] as const,
  unclaimed: (orgId: string) => ["sso", orgId, "unclaimed"] as const,
};

const base = (orgId: string) =>
  `/api/v1/organizations/${encodeURIComponent(orgId)}/sso-connections`;
const one = (orgId: string, id: string) =>
  `${base(orgId)}/${encodeURIComponent(id)}`;
const binding = (orgId: string, id: string, bindingId: string) =>
  `${one(orgId, id)}/bindings/${encodeURIComponent(bindingId)}`;

export const ssoApi = {
  list: (orgId: string, signal?: AbortSignal) =>
    request<{ data: SsoConnection[] }>("GET", base(orgId), undefined, {
      signal,
    }).then(unwrap),
  create: (orgId: string, body: CreateSsoConnectionBody) =>
    request<SsoConnection>("POST", base(orgId), body),
  update: (orgId: string, id: string, body: UpdateSsoConnectionBody) =>
    request<SsoConnection>("PATCH", one(orgId, id), body),
  rotate: (orgId: string, id: string, secret: string) =>
    request<SsoConnection>("POST", `${one(orgId, id)}/rotate-secret`, {
      oidc_client_secret: secret,
    }),
  remove: (orgId: string, id: string) =>
    request<void>("DELETE", one(orgId, id)),
  bindings: (orgId: string, id: string, signal?: AbortSignal) =>
    request<{ data: SsoBinding[] }>(
      "GET",
      `${one(orgId, id)}/bindings`,
      undefined,
      { signal },
    ).then(unwrap),
  orgRoleRules: (orgId: string, id: string, signal?: AbortSignal) =>
    request<{ data: SsoOrgRoleRule[] }>(
      "GET",
      `${one(orgId, id)}/org-role-rules`,
      undefined,
      { signal },
    ).then(unwrap),
  addBindings: (orgId: string, id: string, body: CreateSsoBindingsBody) =>
    request<{ data: SsoBinding[] }>(
      "POST",
      `${one(orgId, id)}/bindings`,
      body,
    ).then(unwrap),
  updateBinding: (
    orgId: string,
    id: string,
    bindingId: string,
    body: UpdateSsoBindingBody,
  ) => request<SsoBinding>("PATCH", binding(orgId, id, bindingId), body),
  removeBinding: (orgId: string, id: string, bindingId: string) =>
    request<void>("DELETE", binding(orgId, id, bindingId)),
  reorderBindings: (
    orgId: string,
    id: string,
    tenantId: string,
    bindingIds: string[],
  ) =>
    request<{ data: SsoBinding[] }>(
      "PUT",
      `${one(orgId, id)}/tenants/${encodeURIComponent(tenantId)}/binding-order`,
      { binding_ids: bindingIds },
    ).then(unwrap),
  pendingLinks: (orgId: string, id: string, signal?: AbortSignal) =>
    request<{ data: SsoPendingLink[] }>(
      "GET",
      `${one(orgId, id)}/pending-links`,
      undefined,
      { signal },
    ).then(unwrap),
  addPendingLink: (orgId: string, id: string, body: CreateSsoPendingLinkBody) =>
    request<SsoPendingLink>("POST", `${one(orgId, id)}/pending-links`, body),
  removePendingLink: (orgId: string, id: string, linkId: string) =>
    request<void>(
      "DELETE",
      `${one(orgId, id)}/pending-links/${encodeURIComponent(linkId)}`,
    ),
  unclaimed: (orgId: string, id: string, signal?: AbortSignal) =>
    request<{ data: SsoUnclaimedAccount[] }>(
      "GET",
      `${one(orgId, id)}/pending-links/unclaimed`,
      undefined,
      { signal },
    ).then(unwrap),
  linkUnclaimed: (orgId: string, id: string) =>
    request<{ data: SsoPendingLink[] }>(
      "POST",
      `${one(orgId, id)}/pending-links/unclaimed`,
      {},
    ).then(unwrap),
};

/** The organization's accounts that have never signed in (the same through any connection). */
export function useSsoUnclaimedAccounts(
  orgId: string,
  connectionId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ssoKeys.unclaimed(orgId),
    queryFn: ({ signal }) => ssoApi.unclaimed(orgId, connectionId, signal),
    enabled,
  });
}

/** Link every account that has never signed in to one connection. */
export function useLinkUnclaimedAccounts(orgId: string, connectionId: string) {
  const refresh = useRefreshPendingLinks(orgId, connectionId);
  return useMutation({
    mutationFn: () => ssoApi.linkUnclaimed(orgId, connectionId),
    onSuccess: refresh,
  });
}

/** One connection's pending account links, newest first (only live, unexpired ones). */
export function useSsoPendingLinks(
  orgId: string,
  connectionId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ssoKeys.pendingLinks(orgId, connectionId),
    queryFn: ({ signal }) => ssoApi.pendingLinks(orgId, connectionId, signal),
    enabled,
  });
}

function useRefreshPendingLinks(orgId: string, connectionId: string) {
  const client = useQueryClient();
  return () =>
    client.invalidateQueries({
      queryKey: ssoKeys.pendingLinks(orgId, connectionId),
    });
}

export function useAddSsoPendingLink(orgId: string, connectionId: string) {
  const refresh = useRefreshPendingLinks(orgId, connectionId);
  return useMutation({
    mutationFn: (body: CreateSsoPendingLinkBody) =>
      ssoApi.addPendingLink(orgId, connectionId, body),
    onSuccess: refresh,
  });
}

export function useRemoveSsoPendingLink(orgId: string, connectionId: string) {
  const refresh = useRefreshPendingLinks(orgId, connectionId);
  return useMutation({
    mutationFn: (linkId: string) =>
      ssoApi.removePendingLink(orgId, connectionId, linkId),
    onSuccess: refresh,
  });
}

/** The organization's SSO connections. */
export const ssoConnectionsOptions = (orgId: string) =>
  queryOptions({
    queryKey: ssoKeys.connections(orgId),
    queryFn: ({ signal }) => ssoApi.list(orgId, signal),
  });

export function useSsoConnections(orgId: string, enabled: boolean) {
  return useQuery({ ...ssoConnectionsOptions(orgId), enabled });
}

/** One connection's tenant bindings: by tenant name, each tenant's in order, its catch-all last. */
export function useSsoBindings(
  orgId: string,
  connectionId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ssoKeys.bindings(orgId, connectionId),
    queryFn: ({ signal }) => ssoApi.bindings(orgId, connectionId, signal),
    enabled,
  });
}

/** One connection's organization role rules (read-only: only the config file sets them). */
export function useSsoOrgRoleRules(
  orgId: string,
  connectionId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ssoKeys.orgRoleRules(orgId, connectionId),
    queryFn: ({ signal }) => ssoApi.orgRoleRules(orgId, connectionId, signal),
    enabled,
  });
}

function useRefreshConnections(orgId: string) {
  const client = useQueryClient();
  return () =>
    client.invalidateQueries({ queryKey: ssoKeys.connections(orgId) });
}

/** Create a connection. The body carries the client secret, so nothing is cached. */
export function useCreateSsoConnection(orgId: string) {
  const refresh = useRefreshConnections(orgId);
  return useMutation({
    mutationFn: (body: CreateSsoConnectionBody) => ssoApi.create(orgId, body),
    onSuccess: refresh,
    gcTime: 0,
  });
}

export function useUpdateSsoConnection(orgId: string) {
  const refresh = useRefreshConnections(orgId);
  return useMutation({
    mutationFn: (v: { id: string; body: UpdateSsoConnectionBody }) =>
      ssoApi.update(orgId, v.id, v.body),
    onSuccess: refresh,
  });
}

/** Replace the client secret. The variables hold the new secret: nothing is cached. */
export function useRotateSsoSecret(orgId: string) {
  const refresh = useRefreshConnections(orgId);
  return useMutation({
    mutationFn: (v: { id: string; secret: string }) =>
      ssoApi.rotate(orgId, v.id, v.secret),
    onSuccess: refresh,
    gcTime: 0,
  });
}

export function useDeleteSsoConnection(orgId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => ssoApi.remove(orgId, id),
    onSuccess: () =>
      client.invalidateQueries({ queryKey: ssoKeys.prefix(orgId) }),
  });
}

function useRefreshBindings(orgId: string, connectionId: string) {
  const client = useQueryClient();
  return () =>
    client.invalidateQueries({
      queryKey: ssoKeys.bindings(orgId, connectionId),
    });
}

export function useAddSsoBindings(orgId: string, connectionId: string) {
  const refresh = useRefreshBindings(orgId, connectionId);
  return useMutation({
    mutationFn: (body: CreateSsoBindingsBody) =>
      ssoApi.addBindings(orgId, connectionId, body),
    onSuccess: refresh,
  });
}

export function useUpdateSsoBinding(orgId: string, connectionId: string) {
  const refresh = useRefreshBindings(orgId, connectionId);
  return useMutation({
    mutationFn: (v: { id: string; body: UpdateSsoBindingBody }) =>
      ssoApi.updateBinding(orgId, connectionId, v.id, v.body),
    onSuccess: refresh,
  });
}

export function useRemoveSsoBinding(orgId: string, connectionId: string) {
  const refresh = useRefreshBindings(orgId, connectionId);
  return useMutation({
    mutationFn: (bindingId: string) =>
      ssoApi.removeBinding(orgId, connectionId, bindingId),
    onSuccess: refresh,
  });
}

/** Set one tenant's order of explicit bindings, first match first. */
export function useReorderSsoBindings(orgId: string, connectionId: string) {
  const refresh = useRefreshBindings(orgId, connectionId);
  return useMutation({
    mutationFn: (v: { tenantId: string; bindingIds: string[] }) =>
      ssoApi.reorderBindings(orgId, connectionId, v.tenantId, v.bindingIds),
    onSuccess: refresh,
  });
}
