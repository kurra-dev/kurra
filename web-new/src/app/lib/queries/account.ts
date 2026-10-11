// The signed-in person's own tokens, sessions and activity. Endpoints and shapes match web/src/lib/api.ts
// (api.myAccount); none is tenant scoped in the URL, so none is keyed by tenant.
import {
  infiniteQueryOptions,
  queryOptions,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request, unwrap } from "../api";
import { queryString } from "../query-string";
import type { MyActivityPage, MySession, MyToken } from "../types-account";

/** What a personal token is created with. `days` and `neverExpires` are exclusive; neither means the server's default. */
export interface CreateTokenInput {
  name: string;
  permissions: readonly string[];
  /** Empty means every registry of the tenant. */
  registryIds: readonly string[];
  days?: number | undefined;
  neverExpires?: boolean | undefined;
}

export const accountKeys = {
  tokens: ["me", "tokens"] as const,
  sessions: ["me", "sessions"] as const,
  activity: ["me", "activity"] as const,
};

export const accountApi = {
  tokens: (signal?: AbortSignal) =>
    request<{ data: MyToken[] }>("GET", "/api/v1/me/tokens", undefined, {
      signal,
    }).then(unwrap),
  // No registries means every registry of the tenant. No lifetime means the server's default.
  createToken: (input: CreateTokenInput) =>
    request<MyToken>("POST", "/api/v1/me/tokens", {
      name: input.name,
      permissions: input.permissions,
      ...(input.registryIds.length > 0
        ? { registry_ids: input.registryIds }
        : {}),
      ...(input.neverExpires
        ? { never_expires: true }
        : input.days === undefined
          ? {}
          : { expires_in_days: input.days }),
    }),
  revokeToken: (id: string) =>
    request<void>("DELETE", `/api/v1/me/tokens/${id}`),
  sessions: (signal?: AbortSignal) =>
    request<{ data: MySession[] }>("GET", "/api/v1/me/sessions", undefined, {
      signal,
    }).then(unwrap),
  revokeSession: (id: string) =>
    request<void>("DELETE", `/api/v1/me/sessions/${id}`),
  revokeOtherSessions: () => request<void>("DELETE", "/api/v1/me/sessions"),
  activity: (
    params: {
      cursor?: string;
      limit?: number;
      action?: string;
      from?: string;
      to?: string;
    },
    signal?: AbortSignal,
  ) =>
    request<MyActivityPage>(
      "GET",
      `/api/v1/me/activity${queryString(params)}`,
      undefined,
      { signal },
    ),
};

export const myTokensOptions = () =>
  queryOptions({
    queryKey: accountKeys.tokens,
    queryFn: ({ signal }) => accountApi.tokens(signal),
  });

export function useMyTokens() {
  return useQuery(myTokensOptions());
}

export const mySessionsOptions = () =>
  queryOptions({
    queryKey: accountKeys.sessions,
    queryFn: ({ signal }) => accountApi.sessions(signal),
  });

/** The server omits the sessions routes when it has no session store, so a 404 means "not offered", not a failure. */
export function useMySessions() {
  return useQuery(mySessionsOptions());
}

type ActivityFilters = { action?: string; from?: string; to?: string };

export const myActivityOptions = (filters: ActivityFilters) =>
  infiniteQueryOptions({
    queryKey: [...accountKeys.activity, filters] as const,
    queryFn: ({ pageParam, signal }) =>
      accountApi.activity({ ...filters, cursor: pageParam, limit: 25 }, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) =>
      last.meta.has_more ? last.meta.next_cursor : undefined,
  });

export function useMyActivity(filters: ActivityFilters) {
  return useInfiniteQuery(myActivityOptions(filters));
}

export function useCreateMyToken() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: accountApi.createToken,
    onSuccess: () => client.invalidateQueries({ queryKey: accountKeys.tokens }),
  });
}

export function useRevokeMyToken() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: accountApi.revokeToken,
    onSuccess: () => client.invalidateQueries({ queryKey: accountKeys.tokens }),
  });
}

export function useRevokeMySession() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: accountApi.revokeSession,
    onSuccess: () =>
      client.invalidateQueries({ queryKey: accountKeys.sessions }),
  });
}

export function useRevokeMyOtherSessions() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: accountApi.revokeOtherSessions,
    onSuccess: () =>
      client.invalidateQueries({ queryKey: accountKeys.sessions }),
  });
}
