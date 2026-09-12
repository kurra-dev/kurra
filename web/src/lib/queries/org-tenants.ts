import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

// Org-owner-facing tenant collection management (list/create/rename) —
// distinct from queries/tenant.ts (a single tenant's own self-service
// record) and myTenantsInOrgKey (email-matched, backs the switcher).

export const orgTenantsKey = (orgID: string) =>
  ["org-tenants", orgID] as const;

export function useOrgTenants(orgID: string) {
  return useQuery({
    queryKey: orgTenantsKey(orgID),
    queryFn: () => api.organizations.listTenants(orgID),
  });
}

export function useCreateOrgTenant(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: { name: string; slug: string }) =>
      api.organizations.createTenant(orgID, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: orgTenantsKey(orgID) }),
  });
}

export function useUpdateOrgTenant(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ tenantID, name }: { tenantID: string; name: string }) =>
      api.organizations.updateTenant(orgID, tenantID, name),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: orgTenantsKey(orgID) }),
  });
}

// useDeleteOrgTenant does not invalidate orgTenantsKey when the deleted
// tenant is the caller's own current one: deleting your own current
// tenant means your own session stops authenticating on its very next
// request (see queries/tenant.ts's useDeleteTenant) — the caller should
// treat that case like a sign-out, not refetch anything. Deleting any
// other tenant in the org is the ordinary case and does invalidate.
export function useDeleteOrgTenant(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (tenantID: string) => api.tenants.delete(orgID, tenantID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: orgTenantsKey(orgID) }),
  });
}
