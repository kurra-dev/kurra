import { useInfiniteQuery, useQuery } from "@tanstack/react-query";

import { api } from "../api";

export interface PackagesFilter {
  ecosystem?: string;
  name?: string;
}

export const packagesKey = (tenantID: string, filter: PackagesFilter) =>
  ["packages", tenantID, filter] as const;

// usePackages backs the search/list screen — cursor-paginated (see
// api.tenants.artifacts), surfaced through React Query's own
// useInfiniteQuery rather than hand-rolled "load more" state.
export function usePackages(tenantID: string, filter: PackagesFilter) {
  return useInfiniteQuery({
    queryKey: packagesKey(tenantID, filter),
    queryFn: ({ pageParam }) =>
      api.tenants.artifacts(tenantID, { ...filter, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) =>
      lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined,
  });
}

export interface ArtifactParams {
  ecosystem: string;
  name: string;
  version: string;
  path?: string;
}

// artifactKey's first two elements ("artifact", tenantID) are a
// deliberately matchable prefix — governance.ts's mutations invalidate
// by this prefix so a set/clear governance override refetches whichever
// artifact's detail screen is open, without either side needing to know
// the full key.
export const artifactKey = (tenantID: string, params: ArtifactParams) =>
  ["artifact", tenantID, params] as const;

export function useArtifact(tenantID: string, params: ArtifactParams) {
  return useQuery({
    queryKey: artifactKey(tenantID, params),
    queryFn: () => api.tenants.artifactLookup(tenantID, params),
  });
}
