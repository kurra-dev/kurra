// Organization members queries: who holds an organization role (internal/api/org_memberships.go). Names and emails
// come from GET .../members, shared with Activity (`useOrgMembers`).
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request, unwrap } from "../api";
import type {
  OrgMembership,
  OrgRole,
  OrgRoleDefinition,
} from "../types-org-members";

export const orgMembershipKeys = {
  list: (orgId: string) => ["org-memberships", orgId] as const,
  roles: (orgId: string) => ["org-roles", orgId] as const,
};

const path = (orgId: string) => `/api/v1/organizations/${orgId}/memberships`;

export const orgMembershipsApi = {
  list: (orgId: string, signal?: AbortSignal) =>
    request<{ data: OrgMembership[] }>("GET", path(orgId), undefined, {
      signal,
    }).then(unwrap),
  /** Grants a role, or changes an existing membership's role (the server upserts). */
  grant: (orgId: string, body: { user_id: string; role: OrgRole }) =>
    request<OrgMembership>("POST", path(orgId), body),
  remove: (orgId: string, userId: string) =>
    request<void>("DELETE", `${path(orgId)}/${encodeURIComponent(userId)}`),
  roles: (orgId: string, signal?: AbortSignal) =>
    request<{ data: OrgRoleDefinition[] }>(
      "GET",
      `/api/v1/organizations/${orgId}/roles`,
      undefined,
      { signal },
    ).then(unwrap),
};

/** The built-in organization roles, their keys and whether the plan includes each. Needs organizations:read. */
export function useOrgRoles(orgId: string, enabled: boolean) {
  return useQuery({
    queryKey: orgMembershipKeys.roles(orgId),
    queryFn: ({ signal }) => orgMembershipsApi.roles(orgId, signal),
    staleTime: 5 * 60 * 1000,
    enabled,
  });
}

/** Every organization membership. */
export const orgMembershipsOptions = (orgId: string) =>
  queryOptions({
    queryKey: orgMembershipKeys.list(orgId),
    queryFn: ({ signal }) => orgMembershipsApi.list(orgId, signal),
  });

/** Every organization membership. Needs org_memberships:read. */
export function useOrgMemberships(orgId: string, enabled: boolean) {
  return useQuery({ ...orgMembershipsOptions(orgId), enabled });
}

/** Grant or change a role (org_memberships:write); the list is refreshed either way. */
export function useGrantOrgRole(orgId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: { user_id: string; role: OrgRole }) =>
      orgMembershipsApi.grant(orgId, body),
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: orgMembershipKeys.list(orgId),
      }),
  });
}

/** Remove a membership (org_memberships:write). */
export function useRemoveOrgMembership(orgId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (userId: string) => orgMembershipsApi.remove(orgId, userId),
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: orgMembershipKeys.list(orgId),
      }),
  });
}
