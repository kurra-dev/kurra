import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export const usersKey = (tenantID: string) => ["users", tenantID] as const;

export function useTenantUsers(tenantID: string) {
  return useQuery({
    queryKey: usersKey(tenantID),
    queryFn: () => api.tenants.users(tenantID),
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
