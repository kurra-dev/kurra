import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export const tokensKey = (tenantID: string) => ["tokens", tenantID] as const;

export function useTokens(tenantID: string) {
  return useQuery({
    queryKey: tokensKey(tenantID),
    queryFn: () => api.tenants.tokens(tenantID),
  });
}

export function useCreateToken(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    // role is a plain string — see api.tenants.createToken's doc.
    mutationFn: (body: { name: string; role: string; user_id?: string }) =>
      api.tenants.createToken(tenantID, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: tokensKey(tenantID) }),
  });
}

export function useRevokeToken(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (tokenID: string) => api.tenants.revokeToken(tenantID, tokenID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: tokensKey(tenantID) }),
  });
}
