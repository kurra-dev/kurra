// Search page queries. Keys and stale times follow web/src/lib/queries/packages.ts so the two apps agree.
import {
  infiniteQueryOptions,
  queryOptions,
  useInfiniteQuery,
  useQuery,
} from "@tanstack/react-query";

import { request, unwrap } from "../api";
import { queryString } from "../query-string";
import { shellApi, tenantCountsKey } from "./shell";
import type {
  BucketInfo,
  CredentialRow,
  PackageSearchParams,
  PackagesPage,
} from "../types-packages";

export type PackagesFilter = PackageSearchParams;

export const searchApi = {
  artifacts: (
    tenantID: string,
    params: PackageSearchParams & { cursor?: string },
    signal?: AbortSignal,
  ) =>
    request<PackagesPage>(
      "GET",
      `/api/v1/tenants/${tenantID}/artifacts${queryString(params)}`,
      undefined,
      { signal },
    ),
  credentials: (tenantID: string, signal?: AbortSignal) =>
    request<{ data: CredentialRow[] }>(
      "GET",
      `/api/v1/tenants/${tenantID}/upstream-credentials`,
      undefined,
      { signal },
    ).then(unwrap),
  bucket: (tenantID: string, signal?: AbortSignal) =>
    request<BucketInfo>(
      "GET",
      `/api/v1/tenants/${tenantID}/bucket`,
      undefined,
      { signal },
    ),
};

export const packagesKey = (tenantID: string, filter: PackagesFilter) =>
  ["packages", tenantID, filter] as const;

/** Cursor-paginated search. */
export const packagesOptions = (tenantID: string, filter: PackagesFilter) =>
  infiniteQueryOptions({
    queryKey: packagesKey(tenantID, filter),
    queryFn: ({ pageParam, signal }) =>
      searchApi.artifacts(tenantID, { ...filter, cursor: pageParam }, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) =>
      lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined,
  });

/** `enabled` false skips the fetch (nothing searched yet). */
export function usePackages(
  tenantID: string,
  filter: PackagesFilter,
  enabled = true,
) {
  return useInfiniteQuery({ ...packagesOptions(tenantID, filter), enabled });
}

/** Has this tenant cached anything at all: unfiltered, one row is enough. */
export const anyPackagesKey = (tenantID: string) =>
  ["packages-any", tenantID] as const;

export const anyPackagesOptions = (tenantID: string) =>
  queryOptions({
    queryKey: anyPackagesKey(tenantID),
    queryFn: ({ signal }) =>
      searchApi.artifacts(tenantID, { limit: 1 }, signal),
    select: (page) => page.data.length > 0,
  });

export function useHasCachedArtifacts(tenantID: string, enabled = true) {
  return useQuery({ ...anyPackagesOptions(tenantID), enabled });
}

export const credentialsKey = (tenantID: string) =>
  ["credentials", tenantID] as const;

export const credentialsOptions = (tenantID: string) =>
  queryOptions({
    queryKey: credentialsKey(tenantID),
    queryFn: ({ signal }) => searchApi.credentials(tenantID, signal),
    staleTime: 5 * 60 * 1000, // shared with the menu count (same key)
  });

export function useCredentials(tenantID: string, enabled = true) {
  return useQuery({ ...credentialsOptions(tenantID), enabled });
}

// How many live tokens the tenant has: the menu's count, shared with it (same key), never the tokens themselves.
export function useTokenCount(tenantID: string, enabled = true) {
  return useQuery({
    queryKey: tenantCountsKey(tenantID),
    queryFn: ({ signal }) => shellApi.counts(tenantID, signal),
    select: (counts) => counts.tokens ?? 0,
    staleTime: 5 * 60 * 1000,
    enabled,
  });
}

// How many active hosted registries the tenant has (undefined when the caller can't read it), shared with the menu's counts.
export function useHostedCount(tenantID: string, enabled = true) {
  return useQuery({
    queryKey: tenantCountsKey(tenantID),
    queryFn: ({ signal }) => shellApi.counts(tenantID, signal),
    select: (counts) => counts.hosted,
    staleTime: 5 * 60 * 1000,
    enabled,
  });
}

// How many active mirrors the tenant has, the default ones included (undefined when the caller can't read it); same cache entry.
export function useMirrorCount(tenantID: string, enabled = true) {
  return useQuery({
    queryKey: tenantCountsKey(tenantID),
    queryFn: ({ signal }) => shellApi.counts(tenantID, signal),
    select: (counts) => counts.mirrors,
    staleTime: 5 * 60 * 1000,
    enabled,
  });
}

export const bucketKey = (tenantID: string) => ["bucket", tenantID] as const;

// A 404 means "no bucket configured yet", not a failure; the retry policy leaves a 4xx alone, so the empty state renders at once.
export const bucketOptions = (tenantID: string) =>
  queryOptions({
    queryKey: bucketKey(tenantID),
    queryFn: ({ signal }) => searchApi.bucket(tenantID, signal),
  });

export function useBucket(tenantID: string, enabled = true) {
  return useQuery({ ...bucketOptions(tenantID), enabled });
}
