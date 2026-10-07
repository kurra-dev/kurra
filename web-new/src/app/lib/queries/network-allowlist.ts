// Organization > Settings > Network allowlist queries (enterprise/netallowlist): list, add and remove.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { APIError, request } from "../api";
import type {
  AddAllowlistBody,
  AllowlistEntry,
  AllowlistList,
} from "../types-network-allowlist";

export const networkAllowlistKeys = {
  list: (orgId: string) =>
    ["org-settings", "network-allowlist", orgId] as const,
};

const base = (orgId: string) =>
  `/api/v1/organizations/${encodeURIComponent(orgId)}/network-allowlist`;

export const networkAllowlistApi = {
  list: (orgId: string) => request<AllowlistList>("GET", base(orgId)),
  add: (orgId: string, body: AddAllowlistBody) =>
    request<AllowlistEntry>("POST", base(orgId), body),
  remove: (orgId: string, entryId: string) =>
    request<void>("DELETE", `${base(orgId)}/${encodeURIComponent(entryId)}`),
};

/** One retry for a server error, none for a 4xx (a 403 will not change). */
const retry = (count: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && count < 1;

/** The allowlist (needs network_allowlist:read). */
export function useNetworkAllowlist(orgId: string, enabled: boolean) {
  return useQuery({
    queryKey: networkAllowlistKeys.list(orgId),
    queryFn: () => networkAllowlistApi.list(orgId),
    enabled,
    retry,
  });
}

/** Add an entry (needs network_allowlist:write and the plan). The list is refetched, so it shows the server's order. */
export function useAddAllowlistEntry(orgId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: AddAllowlistBody) =>
      networkAllowlistApi.add(orgId, body),
    onSuccess: () =>
      client.invalidateQueries({ queryKey: networkAllowlistKeys.list(orgId) }),
  });
}

/** Remove an entry (needs network_allowlist:write and the plan). */
export function useRemoveAllowlistEntry(orgId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (entryId: string) => networkAllowlistApi.remove(orgId, entryId),
    onSuccess: () =>
      client.invalidateQueries({ queryKey: networkAllowlistKeys.list(orgId) }),
  });
}
