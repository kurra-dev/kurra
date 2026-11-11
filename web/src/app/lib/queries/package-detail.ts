// Package detail queries. Keys follow web/src/lib/queries/{packages,governance,sbom,oci-images,advisories}.ts so the
// two apps agree (and a governance change refetches any open artifact by the ["artifact", tenantID] prefix).
import {
  useInfiniteQuery,
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request, unwrap } from "../api";
import { useTenantMe } from "../auth";
import { splitCatalogEcosystem } from "../ecosystem-id";
import { queryString } from "../query-string";
import { entitlementsQuery, planRoute } from "./shell";
import type {
  AdvisoryVerdict,
  ArtifactDetail,
  ArtifactDownload,
  ArtifactSummary,
  ChartMetadata,
  DetailEntitlements,
  GovernanceDecision,
  GovernanceOverride,
  ListMeta,
  OCIBuildInfo,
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
  /** Picks one file when two registries cached the same path. */
  storage_key?: string;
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

/** One platform image of a Docker mirror's repository: build info is a mirror's, so it takes no ecosystem. */
export interface OCIBuildInfoFilter {
  name: string;
  digest: string;
}

const t = (tenantID: string) => `/api/v1/tenants/${tenantID}`;

/** A package as the API names it. `hosted` picks the package published to a hosted registry. */
export interface PackageRef {
  ecosystem: string;
  hosted?: boolean;
}

// The pane names a hosted package by its catalog id (npm-published); other callers send the ecosystem with `hosted`.
// The API takes the ecosystem alone, plus hosted=true for a hosted package.
const identityOf = (ecosystem: string, hosted?: boolean) => {
  const split = splitCatalogEcosystem(ecosystem);
  return {
    ecosystem: split.ecosystem,
    hosted: split.hosted || hosted === true,
  };
};

const packageIdentity = (
  ecosystem: string,
  hosted?: boolean,
): Record<string, string> => {
  const id = identityOf(ecosystem, hosted);
  return id.hosted
    ? { ecosystem: id.ecosystem, hosted: "true" }
    : { ecosystem: id.ecosystem };
};

/** The query of a request about one package: the other params, with its identity as the API names it. */
const identityQuery = <P extends PackageRef>(p: P) =>
  queryString({
    ...p,
    hosted: undefined,
    ...packageIdentity(p.ecosystem, p.hosted),
  });

/** A JSON body naming one package: `hosted` is sent only for a hosted package. */
const identityBody = <B extends PackageRef>(b: B): B => {
  const id = identityOf(b.ecosystem, b.hosted);
  const out: B = { ...b, ecosystem: id.ecosystem };
  if (id.hosted) out.hosted = true;
  else delete out.hosted;
  return out;
};

// ecosystem/name/path are query parameters, not path segments: a name or path can itself contain "/".
const artifactQuery = (
  p: Required<Pick<ArtifactParams, "path">> & ArtifactParams,
) =>
  new URLSearchParams({
    ...packageIdentity(p.ecosystem),
    name: p.name,
    path: p.path,
    ...(p.version ? { version: p.version } : {}),
    ...(p.storage_key ? { storage_key: p.storage_key } : {}),
  }).toString();

export interface GovernanceBody extends PackageRef {
  name: string;
  version?: string;
  decision: GovernanceDecision;
  reason?: string;
  /** Exceptions (`allow`) only: the checks it covers. */
  scope?: "all";
}

export interface GovernanceClear extends PackageRef {
  name: string;
  version?: string;
  /** Why it is released, kept in the audit log. */
  reason?: string;
}

export const detailApi = {
  versions: (
    tenantID: string,
    params: VersionsFilter & { cursor?: string },
    signal?: AbortSignal,
  ) =>
    request<{ data: ArtifactSummary[]; meta: ListMeta }>(
      "GET",
      `${t(tenantID)}/artifacts/versions${identityQuery(params)}`,
      undefined,
      { signal },
    ),
  lookup: (
    tenantID: string,
    params: ArtifactParams & { path: string },
    signal?: AbortSignal,
  ) =>
    request<ArtifactDetail>(
      "GET",
      `${t(tenantID)}/artifacts/lookup?${artifactQuery(params)}`,
      undefined,
      { signal },
    ),
  download: (tenantID: string, params: ArtifactParams & { path: string }) =>
    request<ArtifactDownload>(
      "GET",
      `${t(tenantID)}/artifacts/download?${artifactQuery(params)}`,
    ),
  ociTags: (tenantID: string, params: VersionsFilter, signal?: AbortSignal) =>
    request<{ data: OCIImageTag[] }>(
      "GET",
      `${t(tenantID)}/oci-images/tags${identityQuery(params)}`,
      undefined,
      { signal },
    ),
  ociManifest: (
    tenantID: string,
    params: OCIDigestFilter,
    signal?: AbortSignal,
  ) =>
    request<{ data: OCIManifestEntry[] }>(
      "GET",
      `${t(tenantID)}/oci-images/manifest${identityQuery(params)}`,
      undefined,
      { signal },
    ),
  ociHistory: (
    tenantID: string,
    params: OCIConfigFilter,
    signal?: AbortSignal,
  ) =>
    request<{ data: OCIImageHistoryEntry[] }>(
      "GET",
      `${t(tenantID)}/oci-images/history${identityQuery(params)}`,
      undefined,
      { signal },
    ),
  ociBuildInfo: (
    tenantID: string,
    params: OCIBuildInfoFilter,
    signal?: AbortSignal,
  ) =>
    request<{ data: OCIBuildInfo[] }>(
      "GET",
      `${t(tenantID)}/oci-images/build-info${queryString(params)}`,
      undefined,
      { signal },
    ),
  ociChartMetadata: (
    tenantID: string,
    params: OCIConfigFilter,
    signal?: AbortSignal,
  ) =>
    request<{ found: boolean; data: ChartMetadata }>(
      "GET",
      `${t(tenantID)}/oci-images/chart-metadata${identityQuery(params)}`,
      undefined,
      { signal },
    ),
  sbomStatus: (
    tenantID: string,
    params: OCIDigestFilter,
    signal?: AbortSignal,
  ) =>
    request<SBOMStatus>(
      "GET",
      `${t(tenantID)}/sbom${identityQuery(params)}`,
      undefined,
      { signal },
    ),
  sbomDownload: (tenantID: string, params: OCIDigestFilter) =>
    request<SBOMDownload>(
      "GET",
      `${t(tenantID)}/sbom/download${identityQuery(params)}`,
    ),
  sbomRetry: (tenantID: string, params: OCIDigestFilter) =>
    request<SBOMStatus>(
      "POST",
      `${t(tenantID)}/sbom/retry${identityQuery(params)}`,
    ),
  setGovernance: (tenantID: string, body: GovernanceBody) =>
    request<GovernanceOverride>(
      "POST",
      `${t(tenantID)}/artifacts/governance`,
      identityBody(body),
    ),
  clearGovernance: (tenantID: string, params: GovernanceClear) =>
    request<void>(
      "DELETE",
      `${t(tenantID)}/artifacts/governance${identityQuery(params)}`,
    ),
  advisoryVerdicts: (tenantID: string, signal?: AbortSignal) =>
    request<{ data: AdvisoryVerdict[] }>(
      "GET",
      `${t(tenantID)}/security/advisory-verdicts`,
      undefined,
      { signal },
    ).then(unwrap),
};

export const versionsKey = (tenantID: string, filter: VersionsFilter) =>
  ["package-versions", tenantID, filter] as const;

// A package can have thousands of cached versions: cursor-paginated.
export function usePackageVersions(tenantID: string, filter: VersionsFilter) {
  return useInfiniteQuery({
    queryKey: versionsKey(tenantID, filter),
    queryFn: ({ pageParam, signal }) =>
      detailApi.versions(tenantID, { ...filter, cursor: pageParam }, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) =>
      lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined,
    enabled: Boolean(filter.ecosystem && filter.name),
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
    queryFn: ({ signal }) =>
      detailApi.lookup(
        tenantID,
        { ...params, path: params.path ?? "" },
        signal,
      ),
    enabled,
  });
}

// One ArtifactDetail per row: the multi-file tables need each row's checksums, which ArtifactSummary never carries.
// Shares its key with useArtifact, so the selected row is never fetched twice.
export function useArtifactDetails(
  tenantID: string,
  ecosystem: string,
  name: string,
  rows: { version: string; path: string; storage_key?: string }[],
) {
  return useQueries({
    queries: rows.map((r) => {
      const params = {
        ecosystem,
        name,
        version: r.version,
        path: r.path,
        storage_key: r.storage_key,
      };
      return {
        queryKey: artifactKey(tenantID, params),
        queryFn: ({ signal }: { signal: AbortSignal }) =>
          detailApi.lookup(tenantID, params, signal),
      };
    }),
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
    queryFn: ({ signal }) => detailApi.ociTags(tenantID, filter, signal),
    enabled: Boolean(filter.ecosystem && filter.name),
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
    queryFn: ({ signal }) => detailApi.ociManifest(tenantID, filter, signal),
    enabled,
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
    queryFn: ({ signal }) => detailApi.ociHistory(tenantID, filter, signal),
    enabled,
  });
}

export const ociBuildInfoKey = (tenantID: string, filter: OCIBuildInfoFilter) =>
  ["oci-build-info", tenantID, filter] as const;

export function useOCIBuildInfo(
  tenantID: string,
  filter: OCIBuildInfoFilter,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ociBuildInfoKey(tenantID, filter),
    queryFn: ({ signal }) => detailApi.ociBuildInfo(tenantID, filter, signal),
    enabled,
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
    queryFn: ({ signal }) =>
      detailApi.ociChartMetadata(tenantID, filter, signal),
    enabled,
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
    queryFn: ({ signal }) => detailApi.sbomStatus(tenantID, filter, signal),
    enabled,
    // A generation takes seconds to minutes; the page follows it to the end.
    refetchInterval: (q) =>
      q.state.data?.status === "pending" ? SBOM_PENDING_POLL_MS : false,
  });
}

const SBOM_PENDING_POLL_MS = 5_000;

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
    queryClient.invalidateQueries({ queryKey: ["security-advisories"] }),
    queryClient.invalidateQueries({ queryKey: advisoryVerdictsKey(tenantID) }),
  ]);
}

export function useSetGovernanceOverride(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: GovernanceBody) =>
      detailApi.setGovernance(tenantID, body),
    onSuccess: () => invalidateArtifacts(queryClient, tenantID),
  });
}

export function useClearGovernanceOverride(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (params: GovernanceClear) =>
      detailApi.clearGovernance(tenantID, params),
    onSuccess: () => invalidateArtifacts(queryClient, tenantID),
  });
}

export const advisoryVerdictsKey = (tenantID: string) =>
  ["advisory-verdicts", tenantID] as const;

// Every verdict the tenant has computed (enterprise only; 404s on OSS); callers filter to one artifact.
export function useAdvisoryVerdicts(tenantID: string, enabled = true) {
  return useQuery({
    queryKey: advisoryVerdictsKey(tenantID),
    queryFn: ({ signal }) =>
      detailApi.advisoryVerdicts(tenantID, signal).then((data) => data ?? []),
    enabled,
  });
}

/**
 * The plan's flags the detail reads, by the shell's route (the organization's plan, else the tenant's view). `null` when
 * neither is readable (settled, nothing requested) or the tenant view is refused.
 */
export function useEntitlements(orgID: string) {
  const me = useTenantMe();
  const q = entitlementsQuery(planRoute(me.permissions), orgID, me.tenant.id);
  return useQuery<DetailEntitlements | null>({
    queryKey: q.queryKey,
    queryFn: q.queryFn,
    initialData: q.readable ? undefined : null,
    staleTime: q.readable ? 0 : Infinity,
  });
}
