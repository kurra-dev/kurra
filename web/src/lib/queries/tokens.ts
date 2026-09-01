import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";
import type { Role } from "../types";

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
    mutationFn: (body: { name: string; role: Role; user_id?: string }) =>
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
