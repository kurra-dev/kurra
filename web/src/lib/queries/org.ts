import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";
import { meQueryKey } from "../auth";
import type { OrgRole, SettingsMap, SSOProtocol } from "../types";

export const myOrganizationsKey = ["organizations"] as const;
export const organizationKey = (orgID: string) =>
  ["organization", orgID] as const;
export const orgSettingsKey = (orgID: string) =>
  ["org-settings", orgID] as const;
export const entitlementsKey = (orgID: string) =>
  ["entitlements", orgID] as const;
export const membershipsKey = (orgID: string) =>
  ["org-memberships", orgID] as const;
export const ssoConnectionsKey = (orgID: string) =>
  ["sso-connections", orgID] as const;

// Every organization the caller belongs to — backs the org/tenant
// switcher (see components/switcher-dialog.tsx).
export function useMyOrganizations() {
  return useQuery({
    queryKey: myOrganizationsKey,
    queryFn: api.organizations.list,
  });
}

// The organization's own record (name/slug/max_tenants) — distinct from
// useOrgSettings below.
export function useOrganization(orgID: string) {
  return useQuery({
    queryKey: organizationKey(orgID),
    queryFn: () => api.organizations.get(orgID),
  });
}

export function useUpdateOrganization(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (name: string) => api.organizations.update(orgID, name),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: organizationKey(orgID) });
      queryClient.invalidateQueries({ queryKey: myOrganizationsKey });
      // Me.organization.name goes stale otherwise — see meQueryKey's doc.
      queryClient.invalidateQueries({ queryKey: meQueryKey });
    },
  });
}

// useDeleteOrganization does not invalidate any query on success: soft-
// deleting your own organization cascades to your own tenant too (see
// org.Store.DeleteOrganization), so the caller's session is about to
// stop authenticating on its very next request regardless — the caller
// should treat a successful delete like a sign-out (see signOut in
// lib/auth.tsx), not refetch anything.
export function useDeleteOrganization(orgID: string) {
  return useMutation({
    mutationFn: () => api.organizations.delete(orgID),
  });
}

export function useOrgSettings(orgID: string) {
  return useQuery({
    queryKey: orgSettingsKey(orgID),
    queryFn: () => api.organizations.settings(orgID),
  });
}

export function usePutOrgSettings(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (settings: SettingsMap) =>
      api.organizations.putSettings(orgID, settings),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: orgSettingsKey(orgID) }),
  });
}

export function useEntitlements(orgID: string) {
  return useQuery({
    queryKey: entitlementsKey(orgID),
    queryFn: () => api.organizations.entitlements(orgID),
  });
}

// The four hooks below back the enterprise Org RBAC/SSO panels
// (screens/org.tsx) — only ever queried once entitlements say unlocked,
// see enabled below. See lib/types.ts's doc on these two resources'
// enterprise-only build gating.

export function useOrgMemberships(orgID: string, enabled: boolean) {
  return useQuery({
    queryKey: membershipsKey(orgID),
    queryFn: () => api.organizations.memberships(orgID),
    enabled,
  });
}

export function useAddOrgMembership(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ userID, role }: { userID: string; role: OrgRole }) =>
      api.organizations.addMembership(orgID, userID, role),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: membershipsKey(orgID) }),
  });
}

export function useRemoveOrgMembership(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (userID: string) =>
      api.organizations.removeMembership(orgID, userID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: membershipsKey(orgID) }),
  });
}

export function useSSOConnections(orgID: string, enabled: boolean) {
  return useQuery({
    queryKey: ssoConnectionsKey(orgID),
    queryFn: () => api.organizations.ssoConnections(orgID),
    enabled,
  });
}

export function useCreateSSOConnection(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    // default_role is a plain string — see SSOConnection.default_role's doc.
    mutationFn: (body: {
      protocol: SSOProtocol;
      default_tenant_id: string;
      default_role: string;
      oidc_issuer?: string;
      oidc_client_id?: string;
      oidc_client_secret?: string;
      saml_idp_sso_url?: string;
      saml_idp_entity_id?: string;
      saml_idp_cert_pem?: string;
      saml_sp_entity_id?: string;
    }) => api.organizations.createSSOConnection(orgID, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: ssoConnectionsKey(orgID) }),
  });
}

export function useDeleteSSOConnection(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (connectionID: string) =>
      api.organizations.deleteSSOConnection(orgID, connectionID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: ssoConnectionsKey(orgID) }),
  });
}
