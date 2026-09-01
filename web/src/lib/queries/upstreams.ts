import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export const upstreamsKey = (tenantID: string) =>
  ["upstreams", tenantID] as const;

export function useUpstreams(tenantID: string) {
  return useQuery({
    queryKey: upstreamsKey(tenantID),
    queryFn: () => api.tenants.upstreams(tenantID),
  });
}

export function useCreateUpstream(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      name: string;
      hostname: string;
      upstream_host: string;
      ecosystem: string;
    }) => api.tenants.createUpstream(tenantID, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: upstreamsKey(tenantID) }),
  });
}

export function useDeleteUpstream(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (upstreamID: string) =>
      api.tenants.deleteUpstream(tenantID, upstreamID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: upstreamsKey(tenantID) }),
  });
}
