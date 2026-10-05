// The signed-in person's own tokens, sessions and activity. Endpoints and shapes match web/src/lib/api.ts
// (api.myAccount); none is tenant scoped in the URL, so none is keyed by tenant.
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { APIError, request, unwrap } from "../api";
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

function queryString(params: object): string {
  const q = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") q.set(key, String(value));
  }
  const qs = q.toString();
  return qs ? `?${qs}` : "";
}

export const accountApi = {
  tokens: () =>
    request<{ data: MyToken[] }>("GET", "/api/v1/me/tokens").then(unwrap),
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
  sessions: () =>
    request<{ data: MySession[] }>("GET", "/api/v1/me/sessions").then(unwrap),
  revokeSession: (id: string) =>
    request<void>("DELETE", `/api/v1/me/sessions/${id}`),
  revokeOtherSessions: () => request<void>("DELETE", "/api/v1/me/sessions"),
  activity: (params: {
    cursor?: string;
    limit?: number;
    action?: string;
    from?: string;
    to?: string;
  }) =>
    request<MyActivityPage>("GET", `/api/v1/me/activity${queryString(params)}`),
};

/** One retry for a server error, none for a 4xx (a 403 or 404 will not change). */
const retry = (count: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && count < 1;

export function useMyTokens() {
  return useQuery({
    queryKey: accountKeys.tokens,
    queryFn: accountApi.tokens,
    retry,
    retryDelay: 400,
  });
}

/** The server omits the sessions routes when it has no session store, so a 404 means "not offered", not a failure. */
export function useMySessions() {
  return useQuery({
    queryKey: accountKeys.sessions,
    queryFn: accountApi.sessions,
    retry,
    retryDelay: 400,
  });
}

export function useMyActivity(filters: {
  action?: string;
  from?: string;
  to?: string;
}) {
  return useInfiniteQuery({
    queryKey: [...accountKeys.activity, filters] as const,
    queryFn: ({ pageParam }) =>
      accountApi.activity({ ...filters, cursor: pageParam, limit: 25 }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) =>
      last.meta.has_more ? last.meta.next_cursor : undefined,
    retry,
    retryDelay: 400,
  });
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
