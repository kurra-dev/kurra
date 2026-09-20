import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export const usersKey = (tenantID: string) => ["users", tenantID] as const;

// useTenantUsers is the simple, single-page read — fine for a picker
// that just needs to list who's around (tokens.tsx's "attribute to"
// select, rbac.tsx), but it never follows next_cursor, so a tenant with
// more than one server page of users is silently undercounted here. The
// Users screen's own list needs everyone, not an approximation — see
// useInfiniteTenantUsers below.
export function useTenantUsers(tenantID: string) {
  return useQuery({
    queryKey: usersKey(tenantID),
    queryFn: () => api.tenants.users(tenantID),
  });
}

// useInfiniteTenantUsers follows next_cursor properly (same cursor
// "Load more" pattern as usePackages/useInfiniteTokens). Shares
// usersKey's prefix so the mutations below (which invalidate by
// usersKey(tenantID)) refetch this too.
export function useInfiniteTenantUsers(tenantID: string) {
  return useInfiniteQuery({
    queryKey: [...usersKey(tenantID), "infinite"] as const,
    queryFn: ({ pageParam }) => api.tenants.userPage(tenantID, { cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) => (lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined),
  });
}

export function useCreateTenantUser(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (email: string) => api.tenants.createUser(tenantID, email),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: usersKey(tenantID) }),
  });
}

export function useSetUserRole(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    // role is a plain string — see api.tenants.setUserRole's doc; the
    // caller (rbac.tsx) offers both system and this tenant's own custom
    // role names.
    mutationFn: ({ userID, role }: { userID: string; role: string }) =>
      api.tenants.setUserRole(tenantID, userID, role),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: usersKey(tenantID) }),
  });
}

export function useRevokeUserSessions(tenantID: string) {
  return useMutation({
    mutationFn: (userID: string) =>
      api.tenants.revokeUserSessions(tenantID, userID),
  });
}

export function useRemoveTenantUser(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (userID: string) => api.tenants.removeUser(tenantID, userID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: usersKey(tenantID) }),
  });
}
