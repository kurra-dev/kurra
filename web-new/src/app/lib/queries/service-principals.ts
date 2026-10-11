// Access > Service principals queries (internal/api/service_principals.go). Every route is tenant scoped: reads need
// service_principals:read, writes and minting need service_principals:write.
import {
  infiniteQueryOptions,
  queryOptions,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { APIError, request } from "../api";
import { queryString } from "../query-string";
import type {
  CreateServicePrincipalInput,
  CursorPage,
  MintTokenInput,
  ServicePrincipal,
  ServicePrincipalToken,
  UpdateServicePrincipalInput,
} from "../types-service-principals";

export const servicePrincipalKeys = {
  all: (tenantId: string) => ["service-principals", tenantId] as const,
  list: (tenantId: string) =>
    [...servicePrincipalKeys.all(tenantId), "list"] as const,
  names: (tenantId: string) =>
    [...servicePrincipalKeys.all(tenantId), "names"] as const,
  one: (tenantId: string, id: string) =>
    [...servicePrincipalKeys.all(tenantId), "one", id] as const,
  tokens: (tenantId: string, id: string) =>
    [...servicePrincipalKeys.all(tenantId), "tokens", id] as const,
};

const base = (tenantId: string) =>
  `/api/v1/tenants/${encodeURIComponent(tenantId)}/service-principals`;
const one = (tenantId: string, id: string) =>
  `${base(tenantId)}/${encodeURIComponent(id)}`;

/** The list's page size; the names lookup reads the server's largest page. */
export const PAGE_SIZE = 50;
const NAME_PAGE_SIZE = 200;
/** The names lookup reads at most this many pages: a bounded read, never "all". */
export const NAME_PAGES = 5;

const page = (path: string, limit: number, cursor?: string) =>
  `${path}${queryString({ limit, cursor })}`;

export const servicePrincipalsApi = {
  list: (
    tenantId: string,
    cursor?: string,
    limit = PAGE_SIZE,
    signal?: AbortSignal,
  ) =>
    request<CursorPage<ServicePrincipal>>(
      "GET",
      page(base(tenantId), limit, cursor),
      undefined,
      { signal },
    ),
  get: (tenantId: string, id: string, signal?: AbortSignal) =>
    request<ServicePrincipal>("GET", one(tenantId, id), undefined, { signal }),
  create: (tenantId: string, body: CreateServicePrincipalInput) =>
    request<ServicePrincipal>("POST", base(tenantId), body),
  update: (tenantId: string, id: string, body: UpdateServicePrincipalInput) =>
    request<ServicePrincipal>("PATCH", one(tenantId, id), body),
  remove: (tenantId: string, id: string) =>
    request<void>("DELETE", one(tenantId, id)),
  tokens: (
    tenantId: string,
    id: string,
    cursor?: string,
    signal?: AbortSignal,
  ) =>
    request<CursorPage<ServicePrincipalToken>>(
      "GET",
      page(`${one(tenantId, id)}/tokens`, PAGE_SIZE, cursor),
      undefined,
      { signal },
    ),
  // No registries is registry_scope "all"; the server needs the scope said out loud.
  mint: (tenantId: string, id: string, input: MintTokenInput) =>
    request<ServicePrincipalToken>("POST", `${one(tenantId, id)}/tokens`, {
      name: input.name,
      permissions: input.permissions,
      ...(input.registryIds.length > 0
        ? { registry_scope: "selected", registry_ids: input.registryIds }
        : { registry_scope: "all" }),
      ...(input.neverExpires
        ? { never_expires: true }
        : input.days === undefined
          ? {}
          : { expires_in_days: input.days }),
    }),
  revoke: (tenantId: string, id: string, tokenId: string) =>
    request<void>(
      "DELETE",
      `${one(tenantId, id)}/tokens/${encodeURIComponent(tokenId)}`,
    ),
};

/** One retry for a server error, none for a 4xx or a 501 (neither will change). */
const retry = (count: number, error: unknown) =>
  !(
    error instanceof APIError &&
    (error.status < 500 || error.status === 501)
  ) && count < 1;

/** The tenant's service principals, oldest first, a page at a time. */
export const servicePrincipalsOptions = (tenantId: string) =>
  infiniteQueryOptions({
    queryKey: servicePrincipalKeys.list(tenantId),
    queryFn: ({ pageParam, signal }) =>
      servicePrincipalsApi.list(tenantId, pageParam, PAGE_SIZE, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) =>
      last.meta.has_more ? last.meta.next_cursor : undefined,
    retry,
  });

/** The tenant's service principals, oldest first, a page at a time (service_principals:read). */
export function useServicePrincipals(tenantId: string, enabled: boolean) {
  return useInfiniteQuery({ ...servicePrincipalsOptions(tenantId), enabled });
}

export const servicePrincipalOptions = (tenantId: string, id: string) =>
  queryOptions({
    queryKey: servicePrincipalKeys.one(tenantId, id),
    queryFn: ({ signal }) => servicePrincipalsApi.get(tenantId, id, signal),
    retry,
  });

/** One service principal (service_principals:read). */
export function useServicePrincipal(
  tenantId: string,
  id: string,
  enabled: boolean,
) {
  return useQuery({ ...servicePrincipalOptions(tenantId, id), enabled });
}

/**
 * Service principal id to name, for naming actors elsewhere (Activity). A bounded read of the tenant's live principals:
 * a deleted one, or one past the bound, has no name here.
 */
export function useServicePrincipalNames(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: servicePrincipalKeys.names(tenantId),
    queryFn: async ({ signal }): Promise<Map<string, string>> => {
      const names = new Map<string, string>();
      let cursor: string | undefined;
      for (let n = 0; n < NAME_PAGES; n += 1) {
        const res = await servicePrincipalsApi.list(
          tenantId,
          cursor,
          NAME_PAGE_SIZE,
          signal,
        );
        for (const sp of res.data) names.set(sp.id, sp.name);
        cursor = res.meta.has_more ? res.meta.next_cursor : undefined;
        if (!cursor) break;
      }
      return names;
    },
    enabled,
    retry: false,
    staleTime: 60_000,
  });
}

/** A service principal's live tokens, a page at a time (service_principals:read). */
export function useServicePrincipalTokens(
  tenantId: string,
  id: string,
  enabled: boolean,
) {
  return useInfiniteQuery({
    queryKey: servicePrincipalKeys.tokens(tenantId, id),
    queryFn: ({ pageParam, signal }) =>
      servicePrincipalsApi.tokens(tenantId, id, pageParam, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) =>
      last.meta.has_more ? last.meta.next_cursor : undefined,
    enabled,
    retry,
  });
}

function useInvalidate(tenantId: string) {
  const queryClient = useQueryClient();
  return () =>
    queryClient.invalidateQueries({
      queryKey: servicePrincipalKeys.all(tenantId),
    });
}

export function useCreateServicePrincipal(tenantId: string) {
  const invalidate = useInvalidate(tenantId);
  return useMutation({
    mutationFn: (body: CreateServicePrincipalInput) =>
      servicePrincipalsApi.create(tenantId, body),
    onSuccess: invalidate,
  });
}

export function useUpdateServicePrincipal(tenantId: string) {
  const invalidate = useInvalidate(tenantId);
  return useMutation({
    mutationFn: ({
      id,
      body,
    }: {
      id: string;
      body: UpdateServicePrincipalInput;
    }) => servicePrincipalsApi.update(tenantId, id, body),
    onSettled: invalidate,
  });
}

/** Delete: the server revokes every token of the principal in the same step. */
export function useDeleteServicePrincipal(tenantId: string) {
  const invalidate = useInvalidate(tenantId);
  return useMutation({
    mutationFn: (id: string) => servicePrincipalsApi.remove(tenantId, id),
    onSettled: invalidate,
  });
}

/** After a mint or revoke: the principal's tokens, and its `token_count` on its page and in the list. */
function useInvalidateTokens(tenantId: string, id: string) {
  const queryClient = useQueryClient();
  return () =>
    Promise.all(
      [
        servicePrincipalKeys.tokens(tenantId, id),
        servicePrincipalKeys.one(tenantId, id),
        servicePrincipalKeys.list(tenantId),
      ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
    );
}

export function useMintServicePrincipalToken(tenantId: string, id: string) {
  const invalidate = useInvalidateTokens(tenantId, id);
  return useMutation({
    mutationFn: (input: MintTokenInput) =>
      servicePrincipalsApi.mint(tenantId, id, input),
    onSuccess: invalidate,
  });
}

export function useRevokeServicePrincipalToken(tenantId: string, id: string) {
  const invalidate = useInvalidateTokens(tenantId, id);
  return useMutation({
    mutationFn: (tokenId: string) =>
      servicePrincipalsApi.revoke(tenantId, id, tokenId),
    onSettled: invalidate,
  });
}
