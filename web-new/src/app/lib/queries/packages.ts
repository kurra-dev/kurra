// Search page queries. Keys and stale times follow web/src/lib/queries/packages.ts so the two apps agree.
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";

import { APIError, request, unwrap } from "../api";
import type {
  BucketInfo,
  CredentialRow,
  PackageSearchParams,
  PackagesPage,
  TokenRow,
} from "../types-packages";

/** At most one retry, after a short pause, and never for a 4xx: the answer will not change, and the error state must show promptly. */
export const PACKAGES_RETRY_DELAY_MS = 400;
export const retryPackages = (failureCount: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && failureCount < 1;

export type PackagesFilter = PackageSearchParams;

function queryString(params: object): string {
  const q = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") q.set(key, String(value));
  }
  const qs = q.toString();
  return qs ? `?${qs}` : "";
}

export const searchApi = {
  artifacts: (
    tenantID: string,
    params: PackageSearchParams & { cursor?: string },
  ) =>
    request<PackagesPage>(
      "GET",
      `/api/v1/tenants/${tenantID}/artifacts${queryString(params)}`,
    ),
  credentials: (tenantID: string) =>
    request<{ data: CredentialRow[] }>(
      "GET",
      `/api/v1/tenants/${tenantID}/upstream-credentials`,
    ).then(unwrap),
  tokens: (tenantID: string) =>
    request<{ data: TokenRow[] }>(
      "GET",
      `/api/v1/tenants/${tenantID}/tokens?limit=1`,
    ).then(unwrap),
  bucket: (tenantID: string) =>
    request<BucketInfo>("GET", `/api/v1/tenants/${tenantID}/bucket`),
};

export const packagesKey = (tenantID: string, filter: PackagesFilter) =>
  ["packages", tenantID, filter] as const;

/** Cursor-paginated search; `enabled` false skips the fetch (nothing searched yet). */
export function usePackages(
  tenantID: string,
  filter: PackagesFilter,
  enabled = true,
) {
  return useInfiniteQuery({
    queryKey: packagesKey(tenantID, filter),
    queryFn: ({ pageParam }) =>
      searchApi.artifacts(tenantID, { ...filter, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    enabled,
    retry: retryPackages,
    retryDelay: PACKAGES_RETRY_DELAY_MS,
    getNextPageParam: (lastPage) =>
      lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined,
  });
}

/** Has this tenant cached anything at all: unfiltered, one row is enough. */
export const anyPackagesKey = (tenantID: string) =>
  ["packages-any", tenantID] as const;

export function useHasCachedArtifacts(tenantID: string, enabled = true) {
  return useQuery({
    enabled,
    queryKey: anyPackagesKey(tenantID),
    queryFn: () => searchApi.artifacts(tenantID, { limit: 1 }),
    select: (page) => page.data.length > 0,
    retry: retryPackages,
    retryDelay: PACKAGES_RETRY_DELAY_MS,
  });
}

export const credentialsKey = (tenantID: string) =>
  ["credentials", tenantID] as const;

export function useCredentials(tenantID: string, enabled = true) {
  return useQuery({
    queryKey: credentialsKey(tenantID),
    queryFn: () => searchApi.credentials(tenantID),
    staleTime: 5 * 60 * 1000, // shared with the menu count (same key)
    enabled,
  });
}

// A distinct key: this is the first page only (existence check), not the full list web/ caches under "tokens".
export const tokensKey = (tenantID: string) =>
  ["tokens-first", tenantID] as const;

export function useTokens(tenantID: string, enabled = true) {
  return useQuery({
    queryKey: tokensKey(tenantID),
    queryFn: () => searchApi.tokens(tenantID),
    enabled,
  });
}

export const bucketKey = (tenantID: string) => ["bucket", tenantID] as const;

// 404 means "no bucket configured yet", not a failure: no retries so the empty state renders at once.
export function useBucket(tenantID: string, enabled = true) {
  return useQuery({
    queryKey: bucketKey(tenantID),
    queryFn: () => searchApi.bucket(tenantID),
    retry: false,
    enabled,
  });
}
