// Access > Members queries. Endpoints follow web/src/lib/api.ts and internal/api (admin.go, invites.go, members.go).
//
// A newer server filters, sorts and pages the list itself (its `meta.total` is the sign); an older one ignores those
// parameters and sends pages of everything, so the page filters and sorts them here instead. The ledger hook detects which
// it is talking to from the first response.
import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useState } from "react";

import { APIError, request } from "../api";
import type {
  MemberInvite,
  MembersQuery,
  MemberSession,
  MemberToken,
  PageMeta,
  TenantUser,
} from "../types-members";
import { roleKeys } from "./roles";

/** The role POST .../users grants without one: the least privilege, so adding by email never widens access. */
export const BASELINE_ROLE = "reader";

export const memberKeys = {
  all: (tenantId: string) => ["members", tenantId] as const,
  list: (tenantId: string) => ["members", tenantId, "list"] as const,
  /** Remembers that this tenant's server does not filter the list itself. */
  legacy: (tenantId: string) => ["members", tenantId, "legacy"] as const,
  invites: (tenantId: string) => ["members", tenantId, "invites"] as const,
  tokens: (tenantId: string) => ["members", tenantId, "tokens"] as const,
  userTokens: (tenantId: string, userId: string) =>
    ["members", tenantId, "tokens", userId] as const,
  sessions: (tenantId: string, userId: string) =>
    ["members", tenantId, "sessions", userId] as const,
};

/** A page of the list. An older server reads all of them (see MAX_PAGES); a newer one asks for more with Load more. */
export const PAGE_LIMIT = 100;
/** On an older server, a search or filter reads at most this many pages (a bounded read, never "all"). */
export const MAX_PAGES = 50;
const STALE = 30_000;

/** One retry for a server error, none for a 4xx (a 403 or 404 will not change). */
const retry = (count: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && count < 1;

interface Page<T> {
  data: T[];
  meta?: PageMeta;
}

const listQuery = (query: MembersQuery, cursor: string | undefined) => {
  const p = new URLSearchParams({ limit: String(PAGE_LIMIT) });
  if (query.q) p.set("q", query.q);
  for (const r of query.roles) p.append("role", r);
  for (const a of query.activity) p.append("activity", a);
  p.set("sort", query.sort);
  p.set("dir", query.dir);
  if (cursor) p.set("cursor", cursor);
  return `?${p.toString()}`;
};

const tokensQuery = (cursor: string | undefined) =>
  `?limit=200${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`;

export const membersApi = {
  page: (tenantId: string, query: MembersQuery, cursor?: string) =>
    request<Page<TenantUser>>(
      "GET",
      `/api/v1/tenants/${tenantId}/users${listQuery(query, cursor)}`,
    ),
  /** `role` is sent in the same call; an older server ignores it and grants the baseline role (see useAddMemberByEmail). */
  create: (tenantId: string, email: string, role?: string) =>
    request<{ id: string; email: string; role?: string }>(
      "POST",
      `/api/v1/tenants/${tenantId}/users`,
      role ? { email, role } : { email },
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
  sessions: (tenantId: string, userId: string) =>
    request<{ data: MemberSession[] }>(
      "GET",
      `/api/v1/tenants/${tenantId}/users/${userId}/sessions`,
    ),
  revokeSession: (tenantId: string, userId: string, sessionId: string) =>
    request<void>(
      "DELETE",
      `/api/v1/tenants/${tenantId}/users/${userId}/sessions/${sessionId}`,
    ),
  remove: (tenantId: string, userId: string) =>
    request<void>("DELETE", `/api/v1/tenants/${tenantId}/users/${userId}`),
  invites: (tenantId: string) =>
    request<MemberInvite[]>("GET", `/api/v1/tenants/${tenantId}/invites`),
  createInvite: (tenantId: string, githubLogin: string, role: string) =>
    request<MemberInvite>("POST", `/api/v1/tenants/${tenantId}/invites`, {
      github_login: githubLogin,
      role,
    }),
  revokeInvite: (tenantId: string, inviteId: string) =>
    request<void>("DELETE", `/api/v1/tenants/${tenantId}/invites/${inviteId}`),
  tokensPage: (tenantId: string, cursor?: string) =>
    request<Page<MemberToken>>(
      "GET",
      `/api/v1/tenants/${tenantId}/tokens${tokensQuery(cursor)}`,
    ),
  /** One member's tokens: the server filters (`created_by`) on a newer server. */
  userTokens: (tenantId: string, userId: string) =>
    request<Page<MemberToken>>(
      "GET",
      `/api/v1/tenants/${tenantId}/tokens?limit=200&created_by=${encodeURIComponent(userId)}`,
    ),
};

/**
 * The tenant's members. A newer server filters, sorts and pages by `query` itself (`enhanced`): rows are the pages read so
 * far, `total` the filtered count. An older server ignores the query and sends everything in 100-row pages: `readAll`
 * (a search, filter or sort is active) then keeps reading pages, up to MAX_PAGES, and the page works over what is loaded.
 */
export function useMembersLedger(
  tenantId: string,
  enabled: boolean,
  query: MembersQuery,
  readAll: boolean,
) {
  const client = useQueryClient();
  const [legacy, setLegacy] = useState(
    () => client.getQueryData<boolean>(memberKeys.legacy(tenantId)) === true,
  );
  // An older server returns the same rows whatever the query, so its cache entry does not depend on it.
  const queryKey = legacy
    ? memberKeys.list(tenantId)
    : ([...memberKeys.list(tenantId), query] as const);
  const q = useInfiniteQuery({
    queryKey,
    enabled,
    queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
      membersApi.page(tenantId, query, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last: Page<TenantUser>) =>
      last.meta?.has_more && last.meta.next_cursor
        ? last.meta.next_cursor
        : undefined,
    staleTime: STALE,
    placeholderData: keepPreviousData,
    retry,
    retryDelay: 400,
  });

  const first = q.data?.pages[0];
  const last = q.data?.pages[q.data.pages.length - 1];
  const enhanced = !legacy && typeof first?.meta?.total === "number";

  // The first answer without a total is an older server: remember it, and keep what was read under the plain key.
  useEffect(() => {
    if (legacy || !q.isSuccess || q.isPlaceholderData || !q.data) return;
    if (typeof q.data.pages[0]?.meta?.total === "number") return;
    client.setQueryData(memberKeys.legacy(tenantId), true);
    client.setQueryData(memberKeys.list(tenantId), q.data);
    setLegacy(true);
  }, [legacy, q.isSuccess, q.isPlaceholderData, q.data, client, tenantId]);

  const { hasNextPage, isFetchingNextPage, fetchNextPage } = q;
  const loaded = q.data?.pages.length ?? 0;
  useEffect(() => {
    if (
      legacy &&
      readAll &&
      hasNextPage &&
      !isFetchingNextPage &&
      loaded < MAX_PAGES
    )
      void fetchNextPage();
  }, [legacy, readAll, hasNextPage, isFetchingNextPage, loaded, fetchNextPage]);

  const rows = useMemo(
    () => q.data?.pages.flatMap((p) => p.data) ?? [],
    [q.data],
  );
  return {
    rows,
    /** The server filters, sorts and pages itself. False while loading and on an older server. */
    enhanced,
    /** Members matching the filters, on a newer server. */
    total: enhanced ? last?.meta?.total : undefined,
    isPending: q.isPending,
    isError: q.isError,
    error: q.error,
    isFetching: q.isFetching,
    isSuccess: q.isSuccess,
    hasMore: hasNextPage,
    isFetchingNextPage,
    /** More pages exist than this page will read on its own (an older server only). */
    truncated: legacy && hasNextPage && loaded >= MAX_PAGES,
    loadMore: useCallback(() => void fetchNextPage(), [fetchNextPage]),
    refetch: () => q.refetch(),
  };
}

/** Pending invites (users:read). A bare array, not paginated. */
export function usePendingInvites(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: memberKeys.invites(tenantId),
    queryFn: () => membersApi.invites(tenantId),
    enabled,
    staleTime: STALE,
    retry,
    retryDelay: 400,
  });
}

/** The tenant's live tokens (tokens:read), read for the ones attributed to a member. Bounded to a few pages. */
export function useTenantTokens(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: memberKeys.tokens(tenantId),
    queryFn: async (): Promise<{ rows: MemberToken[]; truncated: boolean }> => {
      const rows: MemberToken[] = [];
      let cursor: string | undefined;
      for (let page = 0; page < 5; page += 1) {
        const res = await membersApi.tokensPage(tenantId, cursor);
        rows.push(...res.data);
        cursor = res.meta?.has_more ? res.meta.next_cursor : undefined;
        if (!cursor) return { rows, truncated: false };
      }
      return { rows, truncated: true };
    },
    enabled,
    staleTime: STALE,
    retry,
    retryDelay: 400,
  });
}

/** One member's tokens, filtered by the server (newer servers): a single request instead of reading the tenant's. */
export function useUserTokens(
  tenantId: string,
  userId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: memberKeys.userTokens(tenantId, userId),
    queryFn: async (): Promise<{ rows: MemberToken[]; truncated: boolean }> => {
      const res = await membersApi.userTokens(tenantId, userId);
      return { rows: res.data, truncated: res.meta?.has_more === true };
    },
    enabled,
    staleTime: STALE,
    retry,
    retryDelay: 400,
  });
}

/** A member's live sessions in this tenant (newer servers that keep sessions). A 404 means there is nothing to list. */
export function useMemberSessions(
  tenantId: string,
  userId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: memberKeys.sessions(tenantId, userId),
    queryFn: () => membersApi.sessions(tenantId, userId).then((r) => r.data),
    enabled,
    staleTime: 10_000,
    retry,
    retryDelay: 400,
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

/** Thrown when the member was created but giving them the chosen role failed (the baseline role stays). */
export class RoleNotSetError extends Error {
  constructor(
    readonly reason: unknown,
    readonly email: string,
  ) {
    super("created, role not set");
    // eslint-disable-next-line lingui/no-unlocalized-strings -- the class name, never shown
    this.name = "RoleNotSetError";
  }
}

/**
 * Add by email. A newer server takes the role in the one POST .../users call; an older one only creates the member with the
 * baseline role, so a second PUT .../role sets the chosen one (`oneCall` false).
 */
export function useAddMemberByEmail(tenantId: string, oneCall: boolean) {
  const refresh = useRefreshMembers(tenantId);
  return useMutation({
    mutationFn: async ({ email, role }: { email: string; role: string }) => {
      if (oneCall) return membersApi.create(tenantId, email, role);
      const user = await membersApi.create(tenantId, email);
      if (role !== BASELINE_ROLE) {
        try {
          await membersApi.setRole(tenantId, user.id, role);
        } catch (error) {
          throw new RoleNotSetError(error, email);
        }
      }
      return user;
    },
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
