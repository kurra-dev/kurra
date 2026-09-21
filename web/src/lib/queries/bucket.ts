import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";
import type { PutBucketRequest } from "../types";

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
    mutationFn: (body: PutBucketRequest) => api.tenants.putBucket(tenantID, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: bucketKey(tenantID) }),
  });
}

// useTestBucketConnection has no query-invalidation side effect — a
// test doesn't change any stored config, just reports whether the
// already-saved one actually works.
export function useTestBucketConnection(tenantID: string) {
  return useMutation({
    mutationFn: () => api.tenants.testBucketConnection(tenantID),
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

// useDefaultStorage backs the Bucket screen's "no bucket configured"
// fallback state — see getDefaultStorageHandler's doc. Deployment-wide,
// not keyed by tenant: every tenant with no bucket of their own falls
// back to the exact same store. enabled defaults to true; the Bucket
// screen passes false while a tenant bucket is still configured, since
// this fallback state won't render at all then.
export const defaultStorageKey = ["default-storage"] as const;

export function useDefaultStorage(enabled = true) {
  return useQuery({
    queryKey: defaultStorageKey,
    queryFn: () => api.defaultStorage(),
    staleTime: 5 * 60 * 1000, // deployment config, not something that changes mid-session
    enabled,
  });
}
