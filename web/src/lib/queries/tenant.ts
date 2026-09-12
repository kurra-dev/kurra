import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";
import { meQueryKey } from "../auth";

// Whole-tenant CRUD (name/slug/max_upstreams/organization_id) — distinct
// from queries/settings.ts, which covers only the settings sub-resource.

export const tenantKey = (tenantID: string) => ["tenant", tenantID] as const;

export function useTenant(tenantID: string) {
  return useQuery({
    queryKey: tenantKey(tenantID),
    queryFn: () => api.tenants.get(tenantID),
  });
}

export function useUpdateTenant(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (name: string) => api.tenants.update(tenantID, name),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: tenantKey(tenantID) });
      // Me.tenant.name goes stale otherwise — see meQueryKey's doc.
      queryClient.invalidateQueries({ queryKey: meQueryKey });
    },
  });
}

// useDeleteTenant does not invalidate any query on success: deleting
// your own current tenant means your own session stops authenticating
// on its very next request (see internal/session/postgres's
// deleted_at-filtered tenant join) — the caller should treat a
// successful delete like a sign-out (see signOut in lib/auth.tsx), not
// refetch anything.
export function useDeleteTenant(orgID: string, tenantID: string) {
  return useMutation({
    mutationFn: () => api.tenants.delete(orgID, tenantID),
  });
}

// myTenantsInOrgKey/useMyTenantsInOrg back the tenant switcher — every
// tenant of orgID the caller can re-scope their session into (see
// api.organizations.myTenants).
export const myTenantsInOrgKey = (orgID: string) =>
  ["tenants-mine", orgID] as const;

export function useMyTenantsInOrg(orgID: string) {
  return useQuery({
    queryKey: myTenantsInOrgKey(orgID),
    queryFn: () => api.organizations.myTenants(orgID),
  });
}

// useSwitchTenant does not invalidate any query on success: switching
// tenants replaces virtually every cached query's scope at once, so the
// caller should hard-navigate (full page reload) rather than trying to
// selectively invalidate React Query state — see
// components/switcher-dialog.tsx.
export function useSwitchTenant() {
  return useMutation({
    mutationFn: (tenantID: string) => api.tenants.switchTo(tenantID),
  });
}
