import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export const bucketKey = (tenantID: string) => ["bucket", tenantID] as const;

// 404 (not_found) is expected and means "no bucket configured yet," not
// a real failure — see getBucketHandler's doc. retry: false so a genuine
// 404 doesn't spend three retries before the screen can render its
// empty state.
export function useBucket(tenantID: string) {
  return useQuery({
    queryKey: bucketKey(tenantID),
    queryFn: () => api.tenants.bucket(tenantID),
    retry: false,
  });
}

export function usePutBucket(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: { bucket: string; region: string; role_arn: string }) =>
      api.tenants.putBucket(tenantID, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: bucketKey(tenantID) }),
  });
}

export function useDeleteBucket(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.tenants.deleteBucket(tenantID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: bucketKey(tenantID) }),
  });
}
