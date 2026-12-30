// The tenant's object storage: read, set, delete and test. The read shares its key with the Search page's bucket check
// (queries/packages.ts), so one request serves both. A 404 `bucket_not_configured` means no storage yet, not a failure.
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { APIError, request } from "../api";
import type {
  AssumeRolePolicies,
  BucketConnectionTest,
  GCPBucketSetup,
  SetBucketInput,
  TenantBucket,
} from "../types-storage";
import { bucketKey } from "./packages";
import { registryKeys } from "./registries";

const path = (tenantId: string, tail = "") =>
  `/api/v1/tenants/${tenantId}/bucket${tail}`;

export const storageApi = {
  get: (tenantId: string, signal?: AbortSignal) =>
    request<TenantBucket>("GET", path(tenantId), undefined, { signal }),
  set: (tenantId: string, input: SetBucketInput) =>
    request<TenantBucket>("PUT", path(tenantId), input),
  remove: (tenantId: string) => request<void>("DELETE", path(tenantId)),
  /** Checks the saved configuration, never values from the form. */
  test: (tenantId: string) =>
    request<BucketConnectionTest>("POST", path(tenantId, "/test-connection")),
  /** Builds the policies from the saved bucket; changes nothing. */
  assumeRolePolicies: (tenantId: string, roleArn: string) =>
    request<AssumeRolePolicies>(
      "POST",
      path(tenantId, "/assume-role-policies"),
      { role_arn: roleArn },
    ),
  /** Builds the setup commands for a bucket and service account; changes nothing. */
  gcpSetup: (tenantId: string, bucket: string, serviceAccount: string) =>
    request<GCPBucketSetup>("POST", path(tenantId, "/gcp-setup"), {
      bucket,
      service_account: serviceAccount,
    }),
};

/** True when the error is the answer for a tenant that has no storage configured. */
export const isBucketNotConfigured = (error: unknown): boolean =>
  error instanceof APIError &&
  error.status === 404 &&
  (error.code === "bucket_not_configured" || error.code === "not_found");

/** The tenant's storage; `retry` is off because a 404 is a state, and the page must show it at once. */
export const tenantBucketOptions = (tenantId: string) =>
  queryOptions({
    queryKey: bucketKey(tenantId),
    queryFn: ({ signal }) => storageApi.get(tenantId, signal),
    retry: false,
  });

export function useTenantBucket(tenantId: string, enabled: boolean) {
  return useQuery({ ...tenantBucketOptions(tenantId), enabled });
}

/** What the storage state means for a screen that depends on it. */
export type StorageState = "unknown" | "none" | "ready";

export function storageStateOf(query: {
  isSuccess: boolean;
  error: unknown;
}): StorageState {
  if (query.isSuccess) return "ready";
  return isBucketNotConfigured(query.error) ? "none" : "unknown";
}

/** Drops what depends on the storage: the bucket read itself and every registry's delivery answer. */
function useRefreshStorage(tenantId: string) {
  const client = useQueryClient();
  return async () => {
    await client.invalidateQueries({ queryKey: bucketKey(tenantId) });
    await client.invalidateQueries({ queryKey: registryKeys.all(tenantId) });
  };
}

export function useSetBucket(tenantId: string) {
  const client = useQueryClient();
  const refresh = useRefreshStorage(tenantId);
  return useMutation({
    mutationFn: (input: SetBucketInput) => storageApi.set(tenantId, input),
    onSuccess: (saved) => {
      client.setQueryData(bucketKey(tenantId), saved);
      void refresh();
    },
    gcTime: 0, // the variables hold the secret access key: do not keep them in the cache
  });
}

export function useRemoveBucket(tenantId: string) {
  const client = useQueryClient();
  const refresh = useRefreshStorage(tenantId);
  return useMutation({
    mutationFn: () => storageApi.remove(tenantId),
    onSuccess: () => {
      client.removeQueries({ queryKey: bucketKey(tenantId) });
      void refresh();
    },
  });
}

/** The policies for switching the saved bucket to a role, asked for on demand. A read: nothing changes on the server. */
export function useAssumeRolePolicies(tenantId: string) {
  return useMutation({
    mutationFn: (roleArn: string) =>
      storageApi.assumeRolePolicies(tenantId, roleArn),
  });
}

/** The setup commands for a Google Cloud Storage bucket, asked for on demand. A read: nothing changes on the server. */
export function useGCPSetup(tenantId: string) {
  return useMutation({
    mutationFn: (draft: GCPDraft) =>
      storageApi.gcpSetup(tenantId, draft.bucket, draft.serviceAccount),
  });
}

/** A Google Cloud Storage bucket as typed in the form, trimmed. */
export interface GCPDraft {
  bucket: string;
  serviceAccount: string;
}

/** A probe, not a change. The result belongs to the caller: nothing is cached (the probe URL is a bearer URL). */
export function useTestBucket(tenantId: string) {
  return useMutation({
    mutationFn: () => storageApi.test(tenantId),
    gcTime: 0,
  });
}
