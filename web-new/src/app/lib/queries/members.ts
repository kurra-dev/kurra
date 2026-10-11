// Access > Members queries. Endpoints follow web/src/lib/api.ts and internal/api (admin.go, invites.go, members.go).
//
// The server filters, sorts and pages the list itself: the query goes in the request and `meta.total` is the filtered count.
import {
  infiniteQueryOptions,
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useCallback, useMemo } from "react";

import { request } from "../api";
import { queryString } from "../query-string";
import type {
  MemberInvite,
  MembersQuery,
  MemberSession,
  MemberToken,
  PageMeta,
  TenantUser,
} from "../types-members";
import { roleKeys } from "./roles";

/** The role POST .../users grants without one: the least privilege, so the Add dialog starts there. */
export const BASELINE_ROLE = "reader";

export const memberKeys = {
  all: (tenantId: string) => ["members", tenantId] as const,
  list: (tenantId: string) => ["members", tenantId, "list"] as const,
  invites: (tenantId: string) => ["members", tenantId, "invites"] as const,
  tokens: (tenantId: string) => ["members", tenantId, "tokens"] as const,
  userTokens: (tenantId: string, userId: string) =>
    ["members", tenantId, "tokens", userId] as const,
  sessions: (tenantId: string, userId: string) =>
    ["members", tenantId, "sessions", userId] as const,
};

/** A page of the list; more are asked for with Load more. */
const PAGE_LIMIT = 100;

interface Page<T> {
  data: T[];
  meta: PageMeta;
}

interface TokenPage {
  data: MemberToken[];
  meta: { has_more: boolean };
}

const listQuery = (query: MembersQuery, cursor: string | undefined) =>
  queryString({
    limit: PAGE_LIMIT,
    q: query.q,
    role: query.roles,
    activity: query.activity,
    sort: query.sort,
    dir: query.dir,
    cursor,
  });

export const membersApi = {
  page: (
    tenantId: string,
    query: MembersQuery,
    cursor?: string,
    signal?: AbortSignal,
  ) =>
    request<Page<TenantUser>>(
      "GET",
      `/api/v1/tenants/${tenantId}/users${listQuery(query, cursor)}`,
      undefined,
      { signal },
    ),
  create: (tenantId: string, email: string, role: string) =>
    request<{ id: string; email: string; role?: string }>(
      "POST",
      `/api/v1/tenants/${tenantId}/users`,
      { email, role },
    ),
  setRole: (tenantId: string, userId: string, role: string) =>
    request<unknown>(
      "PUT",
      `/api/v1/tenants/${tenantId}/users/${userId}/role`,
      { role },
    ),
  revokeSessions: (tenantId: string, userId: string) =>
    request<void>(
      "DELETE",
      `/api/v1/tenants/${tenantId}/users/${userId}/sessions`,
    ),
  sessions: (tenantId: string, userId: string, signal?: AbortSignal) =>
    request<{ data: MemberSession[] }>(
      "GET",
      `/api/v1/tenants/${tenantId}/users/${userId}/sessions`,
      undefined,
      { signal },
    ),
  revokeSession: (tenantId: string, userId: string, sessionId: string) =>
    request<void>(
      "DELETE",
      `/api/v1/tenants/${tenantId}/users/${userId}/sessions/${sessionId}`,
    ),
  remove: (tenantId: string, userId: string) =>
    request<void>("DELETE", `/api/v1/tenants/${tenantId}/users/${userId}`),
  invites: (tenantId: string, signal?: AbortSignal) =>
    request<MemberInvite[]>(
      "GET",
      `/api/v1/tenants/${tenantId}/invites`,
      undefined,
      { signal },
    ),
  createInvite: (tenantId: string, githubLogin: string, role: string) =>
    request<MemberInvite>("POST", `/api/v1/tenants/${tenantId}/invites`, {
      github_login: githubLogin,
      role,
    }),
  revokeInvite: (tenantId: string, inviteId: string) =>
    request<void>("DELETE", `/api/v1/tenants/${tenantId}/invites/${inviteId}`),
  /** One member's tokens: the server filters on `created_by`. */
  userTokens: (tenantId: string, userId: string, signal?: AbortSignal) =>
    request<TokenPage>(
      "GET",
      `/api/v1/tenants/${tenantId}/tokens${queryString({ limit: 200, created_by: userId })}`,
      undefined,
      { signal },
    ),
};

/** One cursor-paginated read of the members list, filtered and sorted by the server. */
const membersOptions = (tenantId: string, query: MembersQuery) =>
  infiniteQueryOptions({
    queryKey: [...memberKeys.list(tenantId), query] as const,
    queryFn: ({ pageParam, signal }) =>
      membersApi.page(tenantId, query, pageParam, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last: Page<TenantUser>) =>
      last.meta.has_more && last.meta.next_cursor
        ? last.meta.next_cursor
        : undefined,
    placeholderData: keepPreviousData,
  });

/** The tenant's members: the rows of the pages read so far, and `total`, the count matching the filters. */
export function useMembersLedger(
  tenantId: string,
  enabled: boolean,
  query: MembersQuery,
) {
  const q = useInfiniteQuery({
    ...membersOptions(tenantId, query),
    enabled,
  });

  const last = q.data?.pages[q.data.pages.length - 1];
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = q;

  const rows = useMemo(
    () => q.data?.pages.flatMap((p) => p.data) ?? [],
    [q.data],
  );
  return {
    rows,
    /** Members matching the filters; undefined until the first page is read. */
    total: last?.meta.total,
    isPending: q.isPending,
    isError: q.isError,
    error: q.error,
    isFetching: q.isFetching,
    isSuccess: q.isSuccess,
    hasMore: hasNextPage,
    isFetchingNextPage,
    loadMore: useCallback(() => void fetchNextPage(), [fetchNextPage]),
    refetch: () => q.refetch(),
  };
}

/** Pending invites (users:read). A bare array, not paginated. */
export function usePendingInvites(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: memberKeys.invites(tenantId),
    queryFn: ({ signal }) => membersApi.invites(tenantId, signal),
    enabled,
  });
}

/** One member's tokens (tokens:read), filtered by the server: a single request. */
export function useUserTokens(
  tenantId: string,
  userId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: memberKeys.userTokens(tenantId, userId),
    queryFn: async ({
      signal,
    }): Promise<{ rows: MemberToken[]; truncated: boolean }> => {
      const res = await membersApi.userTokens(tenantId, userId, signal);
      return { rows: res.data, truncated: res.meta.has_more };
    },
    enabled,
  });
}

/** A member's live sessions in this tenant. A 404 means the deployment keeps none to list. */
export function useMemberSessions(
  tenantId: string,
  userId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: memberKeys.sessions(tenantId, userId),
    queryFn: ({ signal }) =>
      membersApi.sessions(tenantId, userId, signal).then((r) => r.data),
    enabled,
    staleTime: 10_000,
  });
}

function useRefreshMembers(tenantId: string) {
  const client = useQueryClient();
  return () =>
    Promise.all([
      client.invalidateQueries({ queryKey: memberKeys.list(tenantId) }),
      // Role holders change: the Roles page counts them.
      client.invalidateQueries({ queryKey: roleKeys.members(tenantId) }),
      client.invalidateQueries({ queryKey: roleKeys.roles(tenantId) }),
      // The seat count in the header.
      client.invalidateQueries({ queryKey: ["entitlements"] }),
    ]);
}

/** Add by email: the member is created with the chosen role in the one POST .../users call. */
export function useAddMemberByEmail(tenantId: string) {
  const refresh = useRefreshMembers(tenantId);
  return useMutation({
    mutationFn: ({ email, role }: { email: string; role: string }) =>
      membersApi.create(tenantId, email, role),
    onSettled: refresh,
  });
}

export function useSetMemberRole(tenantId: string) {
  const refresh = useRefreshMembers(tenantId);
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ userId, role }: { userId: string; role: string }) =>
      membersApi.setRole(tenantId, userId, role),
    onSuccess: () => {
      // A demotion revokes tokens that outrank the new role.
      void client.invalidateQueries({ queryKey: memberKeys.tokens(tenantId) });
      return refresh();
    },
  });
}

export function useRevokeMemberSessions(tenantId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (userId: string) => membersApi.revokeSessions(tenantId, userId),
    onSuccess: () => {
      void client.invalidateQueries({
        queryKey: [...memberKeys.all(tenantId), "sessions"],
      });
      void client.invalidateQueries({ queryKey: memberKeys.list(tenantId) });
    },
  });
}

export function useRevokeMemberSession(tenantId: string, userId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (sessionId: string) =>
      membersApi.revokeSession(tenantId, userId, sessionId),
    onSuccess: () => {
      void client.invalidateQueries({
        queryKey: memberKeys.sessions(tenantId, userId),
      });
      void client.invalidateQueries({ queryKey: memberKeys.list(tenantId) });
    },
  });
}

export function useRemoveMember(tenantId: string) {
  const refresh = useRefreshMembers(tenantId);
  const client = useQueryClient();
  return useMutation({
    mutationFn: (userId: string) => membersApi.remove(tenantId, userId),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: memberKeys.tokens(tenantId) });
      return refresh();
    },
  });
}

export function useCreateMemberInvite(tenantId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ login, role }: { login: string; role: string }) =>
      membersApi.createInvite(tenantId, login, role),
    onSuccess: () =>
      Promise.all([
        client.invalidateQueries({ queryKey: memberKeys.invites(tenantId) }),
        // A live invite holds a seat.
        client.invalidateQueries({ queryKey: ["entitlements"] }),
      ]),
  });
}

export function useRevokeMemberInvite(tenantId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (inviteId: string) =>
      membersApi.revokeInvite(tenantId, inviteId),
    onSuccess: () =>
      Promise.all([
        client.invalidateQueries({ queryKey: memberKeys.invites(tenantId) }),
        client.invalidateQueries({ queryKey: ["entitlements"] }),
      ]),
  });
}
