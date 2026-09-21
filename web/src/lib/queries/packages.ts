import {
  useInfiniteQuery,
  useMutation,
  useQueries,
  useQuery,
} from "@tanstack/react-query";

import { api } from "../api";
import type { PackageSearchParams } from "../types";

// PackagesFilter is exactly the wire-level PackageSearchParams — see that
// type's doc. The package browser builds it by parsing its search box
// through lib/search-query.ts rather than setting fields by hand.
export type PackagesFilter = PackageSearchParams;

export const packagesKey = (tenantID: string, filter: PackagesFilter) =>
  ["packages", tenantID, filter] as const;

// usePackages backs the search/list screen — cursor-paginated (see
// api.tenants.artifacts), surfaced through React Query's own
// useInfiniteQuery rather than hand-rolled "load more" state. `enabled`
// defaults to true (every existing caller ran unconditionally); pass
// false to skip fetching, e.g. the header search box while its input is
// empty, or the packages screen before anything has been searched.
export function usePackages(
  tenantID: string,
  filter: PackagesFilter,
  enabled = true,
) {
  return useInfiniteQuery({
    queryKey: packagesKey(tenantID, filter),
    queryFn: ({ pageParam }) =>
      api.tenants.artifacts(tenantID, { ...filter, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    enabled,
    getNextPageParam: (lastPage) =>
      lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined,
  });
}

// useHasCachedArtifacts answers "has this tenant cached anything at all" —
// unfiltered, one row is enough. The package browser's own left-pane result
// count can't answer this: it's scoped to whatever search/facet filter is
// currently active, so an empty search result doesn't mean the tenant's
// cache is actually empty (see UnselectedPane in package-browser.tsx).
export function useHasCachedArtifacts(tenantID: string) {
  return useQuery({
    queryKey: ["packages-any", tenantID],
    queryFn: () => api.tenants.artifacts(tenantID, { limit: 1 }),
    select: (page) => page.data.length > 0,
  });
}

export interface VersionsFilter {
  ecosystem: string;
  name: string;
}

export const versionsKey = (tenantID: string, filter: VersionsFilter) =>
  ["package-versions", tenantID, filter] as const;

// usePackageVersions backs a package detail page's version selector — a
// package can have thousands of cached versions, so this is cursor-
// paginated the same way usePackages is, not a plain array the UI
// assumes is short.
export function usePackageVersions(tenantID: string, filter: VersionsFilter) {
  return useInfiniteQuery({
    queryKey: versionsKey(tenantID, filter),
    queryFn: ({ pageParam }) =>
      api.tenants.artifactVersions(tenantID, { ...filter, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) =>
      lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined,
    enabled: Boolean(filter.ecosystem && filter.name),
  });
}

export interface ArtifactParams {
  ecosystem: string;
  name: string;
  version?: string;
  path?: string;
}

// artifactKey's first two elements ("artifact", tenantID) are a
// deliberately matchable prefix — governance.ts's mutations invalidate
// by this prefix so a set/clear governance override refetches whichever
// artifact's detail screen is open, without either side needing to know
// the full key.
export const artifactKey = (tenantID: string, params: ArtifactParams) =>
  ["artifact", tenantID, params] as const;

// useArtifact stays disabled until a specific cached row has been
// chosen — a package detail page's version selector picks one only once
// the versions list (usePackageVersions) has loaded, so the initial
// render often has none yet. `enabled` is an explicit signal from the
// caller ("has a row actually been selected"), not derived from
// params.version/path being truthy: both can be legitimately empty for
// a real row — version for npm/PyPI/docker/helm, which never set one at
// all (registry.Artifact.Version's doc), path for an ecosystem whose
// simplest cached row has nothing further to distinguish — so neither
// field's mere presence can tell "no selection yet" apart from "selected
// a row whose version/path happens to be empty."
export function useArtifact(
  tenantID: string,
  params: ArtifactParams,
  enabled: boolean,
) {
  return useQuery({
    queryKey: artifactKey(tenantID, params),
    queryFn: () =>
      api.tenants.artifactLookup(tenantID, {
        ...params,
        path: params.path ?? "",
      } as Required<ArtifactParams>),
    enabled,
  });
}

// useArtifactDetails fetches one ArtifactDetail per row — the per-file
// tables the terraform/maven/go/pypi branches of PackageDetail render
// need each row's checksums, and ArtifactSummary (what usePackageVersions
// returns) never carries them, only a single fully-looked-up row does.
// Rows are always few (3-4 files per version for these ecosystems), so
// one query per row rather than a batch endpoint. Shares its queryKey
// with useArtifact via the same artifactKey helper, so whichever row is
// also the page's `selected` artifact is never double-fetched.
export function useArtifactDetails(
  tenantID: string,
  ecosystem: string,
  name: string,
  rows: { version: string; path: string }[],
) {
  return useQueries({
    queries: rows.map((r) => ({
      queryKey: artifactKey(tenantID, {
        ecosystem,
        name,
        version: r.version,
        path: r.path,
      }),
      queryFn: () =>
        api.tenants.artifactLookup(tenantID, {
          ecosystem,
          name,
          version: r.version,
          path: r.path,
        }),
    })),
  });
}

// useDownloadArtifact is a mutation, not a query: minting a presigned url
// is an on-demand action (the Download button click), not something to
// fetch alongside the rest of the detail page — a URL sitting unused
// would just count down toward its own expiry. The caller decides what
// to do with a "not_available" result (see ArtifactDownload) — no S3-
// compatible bucket configured for this tenant, or the store's copy of
// the blob evicted since it was catalogued.
export function useDownloadArtifact(tenantID: string) {
  return useMutation({
    mutationFn: (params: Required<ArtifactParams>) =>
      api.tenants.artifactDownload(tenantID, params),
  });
}
