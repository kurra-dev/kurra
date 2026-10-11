// Organization > Settings queries. The settings map is read and written through the Policies queries (one cache entry,
// `policyKeys.orgSettings`), so the two pages always show the same map, and every write is a PATCH of the keys the page
// owns: neither page can overwrite the other's keys.
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request } from "../api";
import { meQueryKey } from "../auth";
import type { OrganizationRecord } from "../types-org-settings";
import type { SettingsMap } from "../types-policies";
import type { SettingsPatch } from "../settings-patch";
import { policyApi, policyKeys, useOrgPolicySettings } from "./policies";
import { shellKeys } from "./shell";

export const orgSettingsKeys = {
  organization: (orgId: string) =>
    ["org-settings", "organization", orgId] as const,
};

export const orgSettingsApi = {
  organization: (orgId: string, signal?: AbortSignal) =>
    request<OrganizationRecord>(
      "GET",
      `/api/v1/organizations/${orgId}`,
      undefined,
      { signal },
    ),
  rename: (orgId: string, name: string) =>
    request<OrganizationRecord>("PUT", `/api/v1/organizations/${orgId}`, {
      name,
    }),
};

/** The organization's record (needs organizations:read). */
export const organizationRecordOptions = (orgId: string) =>
  queryOptions({
    queryKey: orgSettingsKeys.organization(orgId),
    queryFn: ({ signal }) => orgSettingsApi.organization(orgId, signal),
  });

export function useOrganizationRecord(orgId: string, enabled: boolean) {
  return useQuery({ ...organizationRecordOptions(orgId), enabled });
}

/** The organization's own settings map, shared with Policies (needs org_settings:read). */
export const useOrgSettingsMap = useOrgPolicySettings;

/** Rename (needs organizations:write). The name is part of the identity the shell shows, so identity is refreshed. */
export function useRenameOrganization(orgId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (name: string) => orgSettingsApi.rename(orgId, name),
    onSuccess: (record) => {
      client.setQueryData(orgSettingsKeys.organization(orgId), record);
      return Promise.all([
        client.invalidateQueries({ queryKey: meQueryKey }),
        client.invalidateQueries({ queryKey: shellKeys.organizations }),
      ]);
    },
  });
}

/** PATCH the keys in `patch` (null removes one) and put the stored map in the shared cache (needs org_settings:write). */
export function usePatchOrgSettings(orgId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (patch: SettingsPatch) =>
      policyApi.patchOrgSettings(orgId, patch),
    onSuccess: (stored: SettingsMap) => {
      client.setQueryData(policyKeys.orgSettings(orgId), stored);
      void client.invalidateQueries({ queryKey: ["policy-tenant-settings"] });
    },
  });
}
