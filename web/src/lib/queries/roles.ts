import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "../api";

export const permissionsKey = ["permissions"] as const;
export const rolesKey = (tenantID: string) => ["roles", tenantID] as const;
export const roleKey = (tenantID: string, roleID: string) =>
  ["roles", tenantID, roleID] as const;

// The permission catalog is deployment-wide, not tenant-scoped, and
// never changes at runtime — a long staleTime avoids refetching it on
// every mount of the roles list and the role form alike.
export function usePermissions() {
  return useQuery({
    queryKey: permissionsKey,
    queryFn: api.permissions,
    staleTime: 5 * 60 * 1000,
  });
}

// enabled defaults to true for the dedicated roles screen (which already
// knows, from its own entitlements check, not to render at all when
// unlicensed) but is threaded through explicitly for callers like the
// RBAC screen's summary card, which query this unconditionally on
// mount — same "don't fetch until entitlements say unlocked" posture as
// useOrgMemberships/useSSOConnections, since the underlying route
// doesn't exist at all on an OSS build (customroles_oss.go).
export function useRoles(tenantID: string, enabled = true) {
  return useQuery({
    queryKey: rolesKey(tenantID),
    queryFn: () => api.tenants.roles(tenantID),
    enabled,
  });
}

// Backs the edit form on a direct load (deep link, refresh) where the
// roles-list cache from useRoles isn't already warm.
export function useRole(tenantID: string, roleID: string) {
  return useQuery({
    queryKey: roleKey(tenantID, roleID),
    queryFn: () => api.tenants.role(tenantID, roleID),
    enabled: !!roleID,
  });
}

export function useCreateRole(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      name: string;
      description?: string;
      permissions: string[];
    }) => api.tenants.createRole(tenantID, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: rolesKey(tenantID) }),
  });
}

export function useUpdateRole(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      roleID,
      ...body
    }: {
      roleID: string;
      name: string;
      description?: string;
      permissions: string[];
    }) => api.tenants.updateRole(tenantID, roleID, body),
    onSuccess: (role) => {
      queryClient.invalidateQueries({ queryKey: rolesKey(tenantID) });
      queryClient.invalidateQueries({
        queryKey: roleKey(tenantID, role.id),
      });
    },
  });
}

export function useDeleteRole(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (roleID: string) => api.tenants.deleteRole(tenantID, roleID),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: rolesKey(tenantID) }),
  });
}
