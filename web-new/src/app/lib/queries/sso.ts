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
  CreateSsoConnectionBody,
  SsoConnection,
  SsoMappingPreview,
  SsoMappingRule,
  SsoMappingTarget,
  UpdateSsoConnectionBody,
} from "../types-sso";

export const ssoKeys = {
  prefix: (orgId: string) => ["sso", orgId] as const,
  connections: (orgId: string) => ["sso", orgId, "connections"] as const,
  rules: (orgId: string, connectionId: string) =>
    ["sso", orgId, "rules", connectionId] as const,
};

const base = (orgId: string) =>
  `/api/v1/organizations/${encodeURIComponent(orgId)}/sso-connections`;
const one = (orgId: string, id: string) =>
  `${base(orgId)}/${encodeURIComponent(id)}`;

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
  rules: (orgId: string, id: string, signal?: AbortSignal) =>
    request<{ data: SsoMappingRule[] }>(
      "GET",
      `${one(orgId, id)}/mapping-rules`,
      undefined,
      { signal },
    ).then(unwrap),
  addRules: (
    orgId: string,
    id: string,
    body: { attribute: string; value: string; targets: SsoMappingTarget[] },
  ) =>
    request<{ data: SsoMappingRule[] }>(
      "POST",
      `${one(orgId, id)}/mapping-rules`,
      body,
    ).then(unwrap),
  removeRule: (orgId: string, id: string, ruleId: string) =>
    request<void>(
      "DELETE",
      `${one(orgId, id)}/mapping-rules/${encodeURIComponent(ruleId)}`,
    ),
  preview: (orgId: string, id: string, attributes: Record<string, string[]>) =>
    request<SsoMappingPreview>("POST", `${one(orgId, id)}/mapping-preview`, {
      attributes,
    }),
};

/** The organization's SSO connections. */
export const ssoConnectionsOptions = (orgId: string) =>
  queryOptions({
    queryKey: ssoKeys.connections(orgId),
    queryFn: ({ signal }) => ssoApi.list(orgId, signal),
  });

export function useSsoConnections(orgId: string, enabled: boolean) {
  return useQuery({ ...ssoConnectionsOptions(orgId), enabled });
}

/** One connection's mapping rules. */
export function useSsoRules(
  orgId: string,
  connectionId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ssoKeys.rules(orgId, connectionId),
    queryFn: ({ signal }) => ssoApi.rules(orgId, connectionId, signal),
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

export function useAddSsoRules(orgId: string, connectionId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      attribute: string;
      value: string;
      targets: SsoMappingTarget[];
    }) => ssoApi.addRules(orgId, connectionId, body),
    onSuccess: () =>
      client.invalidateQueries({
        queryKey: ssoKeys.rules(orgId, connectionId),
      }),
  });
}

export function useRemoveSsoRule(orgId: string, connectionId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (ruleId: string) =>
      ssoApi.removeRule(orgId, connectionId, ruleId),
    onSuccess: () =>
      client.invalidateQueries({
        queryKey: ssoKeys.rules(orgId, connectionId),
      }),
  });
}

/** "What would this person get?": evaluates sample attributes without changing anything. */
export function usePreviewSsoMapping(orgId: string, connectionId: string) {
  return useMutation({
    mutationFn: (attributes: Record<string, string[]>) =>
      ssoApi.preview(orgId, connectionId, attributes),
  });
}
