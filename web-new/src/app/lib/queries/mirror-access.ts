// A mirror's IP allowlist (enterprise/upstreamaccess): CIDRs that may use the mirror. The routes exist only in a build with the
// enterprise module (404 otherwise) and need upstream_access:write for read and write alike.
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request, unwrap } from "../api";
import type { AllowlistEntry } from "../types-registries";
import { tenantPath } from "./registries";

const base = (tenantId: string, registryId: string) =>
  tenantPath(
    tenantId,
    `registries/${encodeURIComponent(registryId)}/access/allowlist`,
  );

export const allowlistKey = (tenantId: string, registryId: string) =>
  ["registries", tenantId, "allowlist", registryId] as const;

export const allowlistApi = {
  list: (tenantId: string, registryId: string, signal?: AbortSignal) =>
    request<{ data: AllowlistEntry[] }>(
      "GET",
      base(tenantId, registryId),
      undefined,
      { signal },
    ).then(unwrap),
  add: (tenantId: string, registryId: string, cidr: string) =>
    request<AllowlistEntry>("POST", base(tenantId, registryId), { cidr }),
  remove: (tenantId: string, registryId: string, cidr: string) =>
    request<void>(
      "DELETE",
      `${base(tenantId, registryId)}?cidr=${encodeURIComponent(cidr)}`,
    ),
};

/** A mirror's IP allowlist. */
export const allowlistOptions = (tenantId: string, registryId: string) =>
  queryOptions({
    queryKey: allowlistKey(tenantId, registryId),
    queryFn: ({ signal }) => allowlistApi.list(tenantId, registryId, signal),
    retry: false,
  });

export function useAllowlist(
  tenantId: string,
  registryId: string,
  enabled: boolean,
) {
  return useQuery({ ...allowlistOptions(tenantId, registryId), enabled });
}

export function useAddAllowlistEntry(tenantId: string, registryId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (cidr: string) => allowlistApi.add(tenantId, registryId, cidr),
    onSuccess: () =>
      client.invalidateQueries({
        queryKey: allowlistKey(tenantId, registryId),
      }),
  });
}

export function useRemoveAllowlistEntry(tenantId: string, registryId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (cidr: string) =>
      allowlistApi.remove(tenantId, registryId, cidr),
    onSuccess: () =>
      client.invalidateQueries({
        queryKey: allowlistKey(tenantId, registryId),
      }),
  });
}
