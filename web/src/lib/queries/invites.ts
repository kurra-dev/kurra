import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export const invitesKey = (tenantID: string) => ["invites", tenantID] as const;

export function useInvites(tenantID: string) {
  return useQuery({
    queryKey: invitesKey(tenantID),
    queryFn: () => api.tenants.invites(tenantID),
  });
}

export function useCreateInvite(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ githubLogin, role }: { githubLogin: string; role: string }) =>
      api.tenants.createInvite(tenantID, githubLogin, role),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: invitesKey(tenantID) }),
  });
}

export function useRevokeInvite(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (inviteID: string) => api.tenants.revokeInvite(tenantID, inviteID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: invitesKey(tenantID) }),
  });
}
