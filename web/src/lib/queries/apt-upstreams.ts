import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

// Apt's own tenant-configured upstreams — a separate resource from
// queries/upstreams.ts (OCI) with its own store/table server-side, see
// AptUpstream's doc for why (slug-addressed, not hostname-addressed).

export const aptUpstreamsKey = (tenantID: string) =>
  ["apt-upstreams", tenantID] as const;

export function useAptUpstreams(tenantID: string) {
  return useQuery({
    queryKey: aptUpstreamsKey(tenantID),
    queryFn: () => api.tenants.aptUpstreams(tenantID),
  });
}

export function useCreateAptUpstream(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: { name: string; slug: string; upstream_base: string }) =>
      api.tenants.createAptUpstream(tenantID, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: aptUpstreamsKey(tenantID) }),
  });
}

export function useDeleteAptUpstream(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (upstreamID: string) =>
      api.tenants.deleteAptUpstream(tenantID, upstreamID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: aptUpstreamsKey(tenantID) }),
  });
}
