// Organization members queries: who holds an organization role (internal/api/org_memberships.go). Names and emails
// come from GET .../members, shared with Activity (`useOrgMembers`).
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { APIError, request, unwrap } from "../api";
import type { OrgMembership, OrgRole } from "../types-org-members";

export const orgMembershipKeys = {
  list: (orgId: string) => ["org-memberships", orgId] as const,
};

const path = (orgId: string) => `/api/v1/organizations/${orgId}/memberships`;

export const orgMembershipsApi = {
  list: (orgId: string) =>
    request<{ data: OrgMembership[] }>("GET", path(orgId)).then(unwrap),
  /** Grants a role, or changes an existing membership's role (the server upserts). */
  grant: (orgId: string, body: { user_id: string; role: OrgRole }) =>
    request<OrgMembership>("POST", path(orgId), body),
  remove: (orgId: string, userId: string) =>
    request<void>("DELETE", `${path(orgId)}/${encodeURIComponent(userId)}`),
};

/** One retry for a server error, none for a 4xx (a 403 will not change). */
const retry = (count: number, error: unknown) =>
  !(error instanceof APIError && error.status < 500) && count < 1;

/** Every organization membership. Needs org_memberships:read. */
export function useOrgMemberships(orgId: string, enabled: boolean) {
  return useQuery({
    queryKey: orgMembershipKeys.list(orgId),
    queryFn: () => orgMembershipsApi.list(orgId),
    enabled,
    retry,
    staleTime: 30_000,
  });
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
