// Package detail queries. Keys follow web/src/lib/queries/{packages,governance,sbom,oci-images,advisories}.ts so the
// two apps agree (and a governance change refetches any open artifact by the ["artifact", tenantID] prefix).
import {
  useInfiniteQuery,
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { APIError, request, unwrap } from "../api";
import { useAuth } from "../auth";
import { ENTITLEMENTS_READ } from "./shell";
import type {
  AdvisoryQuarantineVerdict,
  ArtifactDetail,
  ArtifactDownload,
  ArtifactSummary,
  ChartMetadata,
  DetailEntitlements,
  GovernanceDecision,
  GovernanceOverride,
  ListMeta,
  OCIImageHistoryEntry,
  OCIImageTag,
  OCIManifestEntry,
  SBOMDownload,
  SBOMStatus,
} from "../types-package-detail";

export interface ArtifactParams {
  ecosystem: string;
  name: string;
  version?: string;
  path?: string;
}

export interface VersionsFilter {
  ecosystem: string;
  name: string;
}

export interface OCIDigestFilter {
  ecosystem: string;
  name: string;
  digest: string;
}

export interface OCIConfigFilter {
  ecosystem: string;
  name: string;
  config_digest: string;
}

const t = (tenantID: string) => `/api/v1/tenants/${tenantID}`;

function qs(params: Record<string, string | undefined>): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== "") q.set(k, v);
  }
  return q.toString();
}

// ecosystem/name/path are query parameters, not path segments: a name or path can itself contain "/".
const artifactQuery = (p: Required<Pick<ArtifactParams, "path">> & ArtifactParams) =>
  new URLSearchParams({
    ecosystem: p.ecosystem,
    name: p.name,
    path: p.path,
    ...(p.version ? { version: p.version } : {}),
  }).toString();

export const detailApi = {
  versions: (
    tenantID: string,
    params: VersionsFilter & { cursor?: string },
  ) =>
    request<{ data: ArtifactSummary[]; meta: ListMeta }>(
      "GET",
      `${t(tenantID)}/artifacts/versions?${qs({ ...params })}`,
    ),
  lookup: (tenantID: string, params: ArtifactParams & { path: string }) =>
    request<ArtifactDetail>(
      "GET",
      `${t(tenantID)}/artifacts/lookup?${artifactQuery(params)}`,
    ),
  download: (tenantID: string, params: ArtifactParams & { path: string }) =>
    request<ArtifactDownload>(
      "GET",
      `${t(tenantID)}/artifacts/download?${artifactQuery(params)}`,
    ),
  ociTags: (tenantID: string, params: VersionsFilter) =>
    request<{ data: OCIImageTag[] }>(
      "GET",
      `${t(tenantID)}/oci-images/tags?${qs({ ...params })}`,
    ),
  ociManifest: (tenantID: string, params: OCIDigestFilter) =>
    request<{ data: OCIManifestEntry[] }>(
      "GET",
      `${t(tenantID)}/oci-images/manifest?${qs({ ...params })}`,
    ),
  ociHistory: (tenantID: string, params: OCIConfigFilter) =>
    request<{ data: OCIImageHistoryEntry[] }>(
      "GET",
      `${t(tenantID)}/oci-images/history?${qs({ ...params })}`,
    ),
  ociChartMetadata: (tenantID: string, params: OCIConfigFilter) =>
    request<{ found: boolean; data: ChartMetadata }>(
      "GET",
      `${t(tenantID)}/oci-images/chart-metadata?${qs({ ...params })}`,
    ),
  sbomStatus: (tenantID: string, params: OCIDigestFilter) =>
    request<SBOMStatus>("GET", `${t(tenantID)}/sbom?${qs({ ...params })}`),
  sbomDownload: (tenantID: string, params: OCIDigestFilter) =>
    request<SBOMDownload>(
      "GET",
      `${t(tenantID)}/sbom/download?${qs({ ...params })}`,
    ),
  sbomRetry: (tenantID: string, params: OCIDigestFilter) =>
    request<SBOMStatus>("POST", `${t(tenantID)}/sbom/retry?${qs({ ...params })}`),
  setGovernance: (
    tenantID: string,
    body: {
      ecosystem: string;
      name: string;
      version?: string;
      decision: GovernanceDecision;
      reason?: string;
    },
  ) =>
    request<GovernanceOverride>(
      "POST",
      `${t(tenantID)}/artifacts/governance`,
      body,
    ),
  clearGovernance: (
    tenantID: string,
    params: {
      ecosystem: string;
      name: string;
      version?: string;
      /** Why it is released, kept in the audit log; an older server ignores it. */
      reason?: string;
    },
  ) =>
    request<void>(
      "DELETE",
      `${t(tenantID)}/artifacts/governance?${qs({ ...params })}`,
    ),
  advisoryVerdicts: (tenantID: string) =>
    request<{ data: AdvisoryQuarantineVerdict[] }>(
      "GET",
      `${t(tenantID)}/security/advisory-quarantine`,
    ).then(unwrap),
  entitlements: (orgID: string) =>
    request<DetailEntitlements>(
      "GET",
      `/api/v1/organizations/${orgID}/entitlements`,
    ),
};

// A 404 is an answer ("not cached", "no such route on this build"), not a fault to retry with backoff.
const retryUnlessClientError = (failureCount: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && failureCount < 2;

export const versionsKey = (tenantID: string, filter: VersionsFilter) =>
  ["package-versions", tenantID, filter] as const;

// A package can have thousands of cached versions: cursor-paginated.
export function usePackageVersions(tenantID: string, filter: VersionsFilter) {
  return useInfiniteQuery({
    queryKey: versionsKey(tenantID, filter),
    queryFn: ({ pageParam }) =>
      detailApi.versions(tenantID, { ...filter, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) =>
      lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined,
    enabled: Boolean(filter.ecosystem && filter.name),
    retry: retryUnlessClientError,
  });
}

// The first two elements are a deliberately matchable prefix: governance mutations invalidate by it.
export const artifactKey = (tenantID: string, params: ArtifactParams) =>
  ["artifact", tenantID, params] as const;

// `enabled` is an explicit "a row has been selected": version and path can both be legitimately empty for a real row.
export function useArtifact(
  tenantID: string,
  params: ArtifactParams,
  enabled: boolean,
) {
  return useQuery({
    queryKey: artifactKey(tenantID, params),
    queryFn: () =>
      detailApi.lookup(tenantID, { ...params, path: params.path ?? "" }),
    enabled,
    retry: retryUnlessClientError,
  });
}

// One ArtifactDetail per row: the multi-file tables need each row's checksums, which ArtifactSummary never carries.
// Shares its key with useArtifact, so the selected row is never fetched twice.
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
        detailApi.lookup(tenantID, {
          ecosystem,
          name,
          version: r.version,
          path: r.path,
        }),
      retry: retryUnlessClientError,
    })),
  });
}

// A mutation, not a query: a presigned URL is minted on click so it is never stale.
export function useDownloadArtifact(tenantID: string) {
  return useMutation({
    mutationFn: (params: ArtifactParams & { path: string }) =>
      detailApi.download(tenantID, params),
  });
}

export const ociTagsKey = (tenantID: string, filter: VersionsFilter) =>
  ["oci-image-tags", tenantID, filter] as const;

// A container image's real "version" is a tag, which is never cached as an artifact row.
export function useOCIImageTags(tenantID: string, filter: VersionsFilter) {
  return useQuery({
    queryKey: ociTagsKey(tenantID, filter),
    queryFn: () => detailApi.ociTags(tenantID, filter),
    enabled: Boolean(filter.ecosystem && filter.name),
    retry: retryUnlessClientError,
  });
}

export const ociManifestKey = (tenantID: string, filter: OCIDigestFilter) =>
  ["oci-manifest", tenantID, filter] as const;

export function useOCIManifest(
  tenantID: string,
  filter: OCIDigestFilter,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ociManifestKey(tenantID, filter),
    queryFn: () => detailApi.ociManifest(tenantID, filter),
    enabled,
    retry: retryUnlessClientError,
  });
}

export const ociImageHistoryKey = (tenantID: string, filter: OCIConfigFilter) =>
  ["oci-image-history", tenantID, filter] as const;

export function useOCIImageHistory(
  tenantID: string,
  filter: OCIConfigFilter,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ociImageHistoryKey(tenantID, filter),
    queryFn: () => detailApi.ociHistory(tenantID, filter),
    enabled,
    retry: retryUnlessClientError,
  });
}

export const ociChartMetadataKey = (
  tenantID: string,
  filter: OCIConfigFilter,
) => ["oci-chart-metadata", tenantID, filter] as const;

export function useOCIChartMetadata(
  tenantID: string,
  filter: OCIConfigFilter,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ociChartMetadataKey(tenantID, filter),
    queryFn: () => detailApi.ociChartMetadata(tenantID, filter),
    enabled,
    retry: retryUnlessClientError,
  });
}

export const sbomStatusKey = (tenantID: string, filter: OCIDigestFilter) =>
  ["sbom-status", tenantID, filter] as const;

// Enterprise-only; only a manifest (not a blob) has an SBOM.
export function useSBOMStatus(
  tenantID: string,
  filter: OCIDigestFilter,
  enabled: boolean,
) {
  return useQuery({
    queryKey: sbomStatusKey(tenantID, filter),
    queryFn: () => detailApi.sbomStatus(tenantID, filter),
    enabled,
    retry: retryUnlessClientError,
  });
}

export function useDownloadSBOM(tenantID: string) {
  return useMutation({
    mutationFn: (params: OCIDigestFilter) =>
      detailApi.sbomDownload(tenantID, params),
  });
}

// Re-enqueues a failed document (needs sbom:retry) and refreshes the status query.
export function useRetrySBOM(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (params: OCIDigestFilter) =>
      detailApi.sbomRetry(tenantID, params),
    onSuccess: (_data, params) =>
      queryClient.invalidateQueries({
        queryKey: sbomStatusKey(tenantID, params),
      }),
  });
}

export const overridesKey = (tenantID: string) =>
  ["governance-overrides", tenantID] as const;

// The detail response inlines the governance status, so refetching the artifact is all a set/clear needs; the
// tenant-wide overrides list is invalidated too so a queue screen picks the change up.
function invalidateArtifacts(
  queryClient: ReturnType<typeof useQueryClient>,
  tenantID: string,
) {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: ["artifact", tenantID] }),
    queryClient.invalidateQueries({ queryKey: overridesKey(tenantID) }),
  ]);
}

export function useSetGovernanceOverride(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      ecosystem: string;
      name: string;
      version?: string;
      decision: GovernanceDecision;
      reason?: string;
    }) => detailApi.setGovernance(tenantID, body),
    onSuccess: () => invalidateArtifacts(queryClient, tenantID),
  });
}

export function useClearGovernanceOverride(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (params: {
      ecosystem: string;
      name: string;
      version?: string;
    }) => detailApi.clearGovernance(tenantID, params),
    onSuccess: () => invalidateArtifacts(queryClient, tenantID),
  });
}

export const advisoryQuarantineVerdictsKey = (tenantID: string) =>
  ["advisory-quarantine-verdicts", tenantID] as const;

// Every verdict the tenant has computed (enterprise only; 404s on OSS); callers filter to one artifact.
export function useAdvisoryQuarantineVerdicts(
  tenantID: string,
  enabled = true,
) {
  return useQuery({
    queryKey: advisoryQuarantineVerdictsKey(tenantID),
    queryFn: () =>
      detailApi.advisoryVerdicts(tenantID).then((data) => data ?? []),
    enabled,
    retry: retryUnlessClientError,
  });
}

export const entitlementsKey = (orgID: string) =>
  ["entitlements", orgID] as const;

/** The plan's flags the detail reads; `null` (settled, nothing requested) when the caller has no organization role. */
export function useEntitlements(orgID: string) {
  const { me } = useAuth();
  const readable = me.permissions.includes(ENTITLEMENTS_READ);
  return useQuery<DetailEntitlements | null>({
    queryKey: readable
      ? entitlementsKey(orgID)
      : [...entitlementsKey(orgID), "unreadable"],
    queryFn: readable ? () => detailApi.entitlements(orgID) : () => null,
    initialData: readable ? undefined : null,
    staleTime: readable ? 0 : Infinity,
    retry: retryUnlessClientError,
  });
}
