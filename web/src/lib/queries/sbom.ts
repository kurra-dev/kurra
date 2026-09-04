import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export interface SBOMFilter {
  ecosystem: string;
  name: string;
  digest: string;
}

export const sbomStatusKey = (tenantID: string, filter: SBOMFilter) =>
  ["sbom-status", tenantID, filter] as const;

// useSBOMStatus backs the package detail page's SBOM card — enterprise-
// only (enterprise/sbom), same "found: false"/"not_available" posture as
// useOCIChartMetadata. Stays disabled until a manifest digest is known,
// same posture as useOCIManifest — only a manifest (not a blob) ever has
// an SBOM, see enterprise/sbom.Trigger's doc.
export function useSBOMStatus(
  tenantID: string,
  filter: SBOMFilter,
  enabled: boolean,
) {
  return useQuery({
    queryKey: sbomStatusKey(tenantID, filter),
    queryFn: () => api.tenants.sbomStatus(tenantID, filter),
    enabled,
  });
}

// useDownloadSBOM is a mutation, not a query — same "on-demand action, not
// pre-fetched" reasoning as useDownloadArtifact.
export function useDownloadSBOM(tenantID: string) {
  return useMutation({
    mutationFn: (params: SBOMFilter) =>
      api.tenants.sbomDownload(tenantID, params),
  });
}

// useRetrySBOM re-enqueues generation for a failed document
// (RoleSecurityManager/RoleAdmin only — the caller is expected to only
// render the retry action for those roles in the first place, same as
// the governance panel's admin-only actions) and refreshes the status
// card's query on success.
export function useRetrySBOM(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (params: SBOMFilter) => api.tenants.sbomRetry(tenantID, params),
    onSuccess: (_data, params) =>
      queryClient.invalidateQueries({
        queryKey: sbomStatusKey(tenantID, params),
      }),
  });
}
