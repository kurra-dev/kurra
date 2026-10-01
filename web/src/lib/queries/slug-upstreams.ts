import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";
import type { KindedSlugEcosystem, SlugUpstreamKind } from "../types";

// Composer/RPM tenant-configured upstreams — same slug-addressed shape as
// apt (queries/apt-upstreams.ts) plus a mirror/published kind. One hook
// set keyed by ecosystem, since the two resources differ only in path.

export const slugUpstreamsKey = (
  ecosystem: KindedSlugEcosystem,
  tenantID: string,
) => [`${ecosystem}-upstreams`, tenantID] as const;

export function useSlugUpstreams(
  ecosystem: KindedSlugEcosystem,
  tenantID: string,
) {
  return useQuery({
    queryKey: slugUpstreamsKey(ecosystem, tenantID),
    queryFn: () =>
      ecosystem === "composer"
        ? api.tenants.composerUpstreams(tenantID)
        : api.tenants.rpmUpstreams(tenantID),
  });
}

export function useCreateSlugUpstream(
  ecosystem: KindedSlugEcosystem,
  tenantID: string,
) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      name: string;
      slug: string;
      upstream_base: string;
      kind: SlugUpstreamKind;
    }) => api.tenants.createSlugUpstream(tenantID, ecosystem, body),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: slugUpstreamsKey(ecosystem, tenantID),
      }),
  });
}

export function useDeleteSlugUpstream(
  ecosystem: KindedSlugEcosystem,
  tenantID: string,
) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (upstreamID: string) =>
      api.tenants.deleteSlugUpstream(tenantID, ecosystem, upstreamID),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: slugUpstreamsKey(ecosystem, tenantID),
      }),
  });
}
