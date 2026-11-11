// Access > Roles queries. Endpoints follow web/src/lib/api.ts and enterprise/customroles/routes.go. The roles routes exist
// only on an enterprise build; on any other build they answer 404, which the page treats like an unlicensed organization.
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request, unwrap } from "../api";
import type { PermissionInfo, RoleInput, RoleRecord } from "../types-roles";

export const roleKeys = {
  catalog: ["role-permission-catalog"] as const,
  roles: (tenantId: string) => ["roles", tenantId] as const,
};

export const rolesApi = {
  catalog: (signal?: AbortSignal) =>
    request<{ data: PermissionInfo[] }>(
      "GET",
      "/api/v1/permissions",
      undefined,
      { signal },
    ).then(unwrap),
  roles: (tenantId: string, signal?: AbortSignal) =>
    request<{ data: RoleRecord[] }>(
      "GET",
      `/api/v1/tenants/${tenantId}/roles`,
      undefined,
      { signal },
    ).then(unwrap),
  /** Any tenant's roles, read from its organization (org_tenants:read): no need to be working in that tenant. */
  orgTenantRoles: (orgId: string, tenantId: string, signal?: AbortSignal) =>
    request<{ data: RoleRecord[] }>(
      "GET",
      `/api/v1/organizations/${orgId}/tenants/${tenantId}/roles`,
      undefined,
      { signal },
    ).then(unwrap),
  create: (tenantId: string, body: RoleInput) =>
    request<RoleRecord>("POST", `/api/v1/tenants/${tenantId}/roles`, body),
  update: (tenantId: string, roleId: string, body: RoleInput) =>
    request<RoleRecord>(
      "PUT",
      `/api/v1/tenants/${tenantId}/roles/${roleId}`,
      body,
    ),
  remove: (tenantId: string, roleId: string) =>
    request<void>("DELETE", `/api/v1/tenants/${tenantId}/roles/${roleId}`),
};

/** The permission catalog: deployment-wide and fixed at runtime. */
export const permissionCatalogOptions = () =>
  queryOptions({
    queryKey: roleKeys.catalog,
    queryFn: ({ signal }) => rolesApi.catalog(signal),
    staleTime: 5 * 60 * 1000,
  });

export function usePermissionCatalog(enabled: boolean) {
  return useQuery({ ...permissionCatalogOptions(), enabled });
}

/** Every system role plus the tenant's own custom roles. */
export const tenantRolesOptions = (tenantId: string) =>
  queryOptions({
    queryKey: roleKeys.roles(tenantId),
    queryFn: ({ signal }) => rolesApi.roles(tenantId, signal),
  });

/** Every system role plus the tenant's own custom roles (roles:read). */
export function useTenantRoles(tenantId: string, enabled: boolean) {
  return useQuery({ ...tenantRolesOptions(tenantId), enabled });
}

/** Every system role plus any of the organization's tenants' custom roles (org_tenants:read). */
export function useOrgTenantRoles(
  orgId: string,
  tenantId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["org-tenant-roles", orgId, tenantId] as const,
    queryFn: ({ signal }) => rolesApi.orgTenantRoles(orgId, tenantId, signal),
    enabled,
  });
}

function useInvalidateRoles(tenantId: string) {
  const queryClient = useQueryClient();
  return () =>
    queryClient.invalidateQueries({ queryKey: roleKeys.roles(tenantId) });
}

export function useCreateRole(tenantId: string) {
  const invalidate = useInvalidateRoles(tenantId);
  return useMutation({
    mutationFn: (body: RoleInput) => rolesApi.create(tenantId, body),
    onSuccess: invalidate,
  });
}

export function useUpdateRole(tenantId: string) {
  const invalidate = useInvalidateRoles(tenantId);
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: RoleInput }) =>
      rolesApi.update(tenantId, id, body),
    onSuccess: invalidate,
  });
}

export function useDeleteRole(tenantId: string) {
  const invalidate = useInvalidateRoles(tenantId);
  return useMutation({
    mutationFn: (id: string) => rolesApi.remove(tenantId, id),
    onSuccess: invalidate,
  });
}
