import { useQuery } from "@tanstack/react-query";

import { api } from "../api";

export interface OCITagsFilter {
  ecosystem: string;
  name: string;
}

export const ociTagsKey = (tenantID: string, filter: OCITagsFilter) =>
  ["oci-image-tags", tenantID, filter] as const;

// useOCIImageTags backs a package detail page's Version selector for a
// docker/helm repo — the tag a user actually pulled, sourced from
// internal/ociimage rather than the catalog-backed usePackageVersions
// (see api.tenants.ociImageTags's doc for why: a tag-addressed pull is
// never cached, so most real images have no ArtifactSummary row at all).
// Harmless empty result for any non-OCI ecosystem, or an OCI repo that's
// only ever been pulled by explicit digest — callers fall back to
// usePackageVersions's digest-grouped rows in that case.
export function useOCIImageTags(tenantID: string, filter: OCITagsFilter) {
  return useQuery({
    queryKey: ociTagsKey(tenantID, filter),
    queryFn: () => api.tenants.ociImageTags(tenantID, filter),
    enabled: Boolean(filter.ecosystem && filter.name),
  });
}

export interface OCIManifestFilter {
  ecosystem: string;
  name: string;
  digest: string;
}

export const ociManifestKey = (tenantID: string, filter: OCIManifestFilter) =>
  ["oci-manifest", tenantID, filter] as const;

// useOCIManifest backs the Layers panel — one manifest digest's config/
// layer/child-manifest breakdown. Stays disabled until a tag (or a
// digest-addressed row) has actually been selected, same posture as
// useArtifact.
export function useOCIManifest(tenantID: string, filter: OCIManifestFilter, enabled: boolean) {
  return useQuery({
    queryKey: ociManifestKey(tenantID, filter),
    queryFn: () => api.tenants.ociManifest(tenantID, filter),
    enabled,
  });
}

export interface OCIImageHistoryFilter {
  ecosystem: string;
  name: string;
  config_digest: string;
}

export const ociImageHistoryKey = (tenantID: string, filter: OCIImageHistoryFilter) =>
  ["oci-image-history", tenantID, filter] as const;

// useOCIImageHistory backs the Layers panel's "Created by" column — one
// config blob's build history, keyed by the config digest useOCIManifest
// already resolved. Stays disabled until that digest is known, same
// posture as useOCIManifest itself.
export function useOCIImageHistory(tenantID: string, filter: OCIImageHistoryFilter, enabled: boolean) {
  return useQuery({
    queryKey: ociImageHistoryKey(tenantID, filter),
    queryFn: () => api.tenants.ociImageHistory(tenantID, filter),
    enabled,
  });
}

export type OCIChartMetadataFilter = OCIImageHistoryFilter;

export const ociChartMetadataKey = (tenantID: string, filter: OCIChartMetadataFilter) =>
  ["oci-chart-metadata", tenantID, filter] as const;

// useOCIChartMetadata backs the Chart metadata card — history's
// counterpart for the helm ecosystem, keyed by the same config digest
// useOCIManifest already resolved. Stays disabled until that digest is
// known, same posture as useOCIImageHistory.
export function useOCIChartMetadata(tenantID: string, filter: OCIChartMetadataFilter, enabled: boolean) {
  return useQuery({
    queryKey: ociChartMetadataKey(tenantID, filter),
    queryFn: () => api.tenants.ociChartMetadata(tenantID, filter),
    enabled,
  });
}
