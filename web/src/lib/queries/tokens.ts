import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export const tokensKey = (tenantID: string) => ["tokens", tenantID] as const;

// useTokens is the simple, single-page read — fine for a stat that just
// wants roughly-how-many (usage.tsx's Active tokens card), but it never
// follows next_cursor, so a tenant with more than one server page of
// tokens is silently undercounted here. The Tokens screen's own list
// needs every token, not an approximation — see useInfiniteTokens below.
export function useTokens(tenantID: string) {
  return useQuery({
    queryKey: tokensKey(tenantID),
    queryFn: () => api.tenants.tokens(tenantID),
  });
}

// useInfiniteTokens follows next_cursor properly (same cursor "Load
// more" pattern as usePackages) — the wireframe's own numbered "Showing
// 1-N of Total" pager isn't buildable against the real API (cursor +
// has_more only, no total count), so this is the honest equivalent.
// Shares tokensKey's prefix so useCreateToken/useRevokeToken's existing
// invalidation (by tokensKey(tenantID)) refetches this too.
export function useInfiniteTokens(tenantID: string) {
  return useInfiniteQuery({
    queryKey: [...tokensKey(tenantID), "infinite"] as const,
    queryFn: ({ pageParam }) => api.tenants.tokenPage(tenantID, { cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) => (lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined),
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
