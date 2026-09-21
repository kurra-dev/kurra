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

// Every distinct person already in the org (across its tenants) — the
// "add an existing org member" picker's data source, invalidated
// alongside orgTenantsKey on a successful grant below so a freshly
// granted tenant shows up in that person's own tenant list right away.
export const orgMembersKey = (orgID: string) => ["org-members", orgID] as const;

export function useOrgMembers(orgID: string) {
  return useQuery({
    queryKey: orgMembersKey(orgID),
    queryFn: () => api.organizations.orgMembers(orgID),
  });
}

export function useGrantTenantMember(orgID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ tenantID, email, role }: { tenantID: string; email: string; role: string }) =>
      api.organizations.grantTenantMember(orgID, tenantID, { email, role }),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: orgMembersKey(orgID) }),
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
