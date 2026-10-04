// Access > Members queries. Endpoints follow web/src/lib/api.ts and internal/api (admin.go, invites.go).
import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useEffect } from "react";

import { APIError, request } from "../api";
import type {
  MemberInvite,
  MemberToken,
  PageMeta,
  TenantUser,
} from "../types-members";
import { roleKeys } from "./roles";

export const memberKeys = {
  all: (tenantId: string) => ["members", tenantId] as const,
  list: (tenantId: string) => ["members", tenantId, "list"] as const,
  invites: (tenantId: string) => ["members", tenantId, "invites"] as const,
  tokens: (tenantId: string) => ["members", tenantId, "tokens"] as const,
};

/** The server's largest page (pagination.MaxLimit). */
export const PAGE_LIMIT = 200;
/** A search or filter reads at most this many pages (a bounded read, never "all"). */
export const MAX_PAGES = 25;
const STALE = 30_000;

/** One retry for a server error, none for a 4xx (a 403 or 404 will not change). */
const retry = (count: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && count < 1;

interface Page<T> {
  data: T[];
  meta?: PageMeta;
}

const qs = (cursor: string | undefined) =>
  `?limit=${PAGE_LIMIT}${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`;

export const membersApi = {
  page: (tenantId: string, cursor?: string) =>
    request<Page<TenantUser>>(
      "GET",
      `/api/v1/tenants/${tenantId}/users${qs(cursor)}`,
    ),
  create: (tenantId: string, email: string) =>
    request<{ id: string; email: string }>(
      "POST",
      `/api/v1/tenants/${tenantId}/users`,
      { email },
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
      `/api/v1/tenants/${tenantId}/tokens${qs(cursor)}`,
    ),
};

/**
 * The tenant's members, 200 a page. The API has no search or filter, so those run over what is loaded: `readAll` (a
 * search or filter is active) keeps reading pages, up to MAX_PAGES, until the list ends.
 */
export function useMembersLedger(
  tenantId: string,
  enabled: boolean,
  readAll: boolean,
) {
  const q = useInfiniteQuery({
    queryKey: memberKeys.list(tenantId),
    enabled,
    queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
      membersApi.page(tenantId, pageParam),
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
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = q;
  const loaded = q.data?.pages.length ?? 0;
  useEffect(() => {
    if (readAll && hasNextPage && !isFetchingNextPage && loaded < MAX_PAGES)
      void fetchNextPage();
  }, [readAll, hasNextPage, isFetchingNextPage, loaded, fetchNextPage]);
  const rows = q.data?.pages.flatMap((p) => p.data) ?? [];
  return {
    rows,
    isPending: q.isPending,
    isError: q.isError,
    error: q.error,
    isFetching: q.isFetching,
    isSuccess: q.isSuccess,
    hasMore: hasNextPage,
    isFetchingNextPage,
    /** More pages exist than this page will read on its own. */
    truncated: hasNextPage && loaded >= MAX_PAGES,
    loadMore: () => void fetchNextPage(),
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

function useRefreshMembers(tenantId: string) {
  const client = useQueryClient();
  return () =>
    Promise.all([
      client.invalidateQueries({ queryKey: memberKeys.list(tenantId) }),
      // Role holders change: the Roles page counts them.
      client.invalidateQueries({ queryKey: roleKeys.members(tenantId) }),
      client.invalidateQueries({ queryKey: roleKeys.roles(tenantId) }),
    ]);
}

/** Thrown when the member was created but giving them the chosen role failed (the baseline role stays). */
export class RoleNotSetError extends Error {
  constructor(
    readonly reason: unknown,
    readonly email: string,
  ) {
    super("created, role not set");
    this.name = "RoleNotSetError";
  }
}

/**
 * Add by email: POST .../users creates the member with the read_only baseline, then PUT .../role sets the chosen one.
 * Two calls, because the create endpoint takes no role.
 */
export function useAddMemberByEmail(tenantId: string) {
  const refresh = useRefreshMembers(tenantId);
  return useMutation({
    mutationFn: async ({ email, role }: { email: string; role: string }) => {
      const user = await membersApi.create(tenantId, email);
      if (role !== "read_only") {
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
  return useMutation({
    mutationFn: ({ userId, role }: { userId: string; role: string }) =>
      membersApi.setRole(tenantId, userId, role),
    onSuccess: refresh,
  });
}

export function useRevokeMemberSessions(tenantId: string) {
  return useMutation({
    mutationFn: (userId: string) => membersApi.revokeSessions(tenantId, userId),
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
      client.invalidateQueries({ queryKey: memberKeys.invites(tenantId) }),
  });
}

export function useRevokeMemberInvite(tenantId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (inviteId: string) =>
      membersApi.revokeInvite(tenantId, inviteId),
    onSuccess: () =>
      client.invalidateQueries({ queryKey: memberKeys.invites(tenantId) }),
  });
}
