import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export const allowlistKey = (tenantID: string, upstreamID: string) =>
  ["upstream-access", "allowlist", tenantID, upstreamID] as const;

export const tokenScopesKey = (tenantID: string, upstreamID: string) =>
  ["upstream-access", "token-scopes", tenantID, upstreamID] as const;

// enabled defaults to true; RegistryAccess passes false while the
// Advanced RBAC entitlement is locked or no upstream is selected yet —
// there's nothing real to fetch either way, and the route itself 404s
// on an OSS build regardless.
export function useAllowlistEntries(
  tenantID: string,
  upstreamID: string,
  enabled = true,
) {
  return useQuery({
    queryKey: allowlistKey(tenantID, upstreamID),
    queryFn: () => api.tenants.allowlistEntries(tenantID, upstreamID),
    enabled: enabled && !!upstreamID,
  });
}

export function useAddAllowlistEntry(tenantID: string, upstreamID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (cidr: string) =>
      api.tenants.addAllowlistEntry(tenantID, upstreamID, cidr),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: allowlistKey(tenantID, upstreamID),
      }),
  });
}

export function useRemoveAllowlistEntry(
  tenantID: string,
  upstreamID: string,
) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (cidr: string) =>
      api.tenants.removeAllowlistEntry(tenantID, upstreamID, cidr),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: allowlistKey(tenantID, upstreamID),
      }),
  });
}

export function useTokenScopes(
  tenantID: string,
  upstreamID: string,
  enabled = true,
) {
  return useQuery({
    queryKey: tokenScopesKey(tenantID, upstreamID),
    queryFn: () => api.tenants.tokenScopes(tenantID, upstreamID),
    enabled: enabled && !!upstreamID,
  });
}

export function useAddTokenScope(tenantID: string, upstreamID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (tokenID: string) =>
      api.tenants.addTokenScope(tenantID, upstreamID, tokenID),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: tokenScopesKey(tenantID, upstreamID),
      }),
  });
}

export function useRemoveTokenScope(tenantID: string, upstreamID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (tokenID: string) =>
      api.tenants.removeTokenScope(tenantID, upstreamID, tokenID),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: tokenScopesKey(tenantID, upstreamID),
      }),
  });
}
