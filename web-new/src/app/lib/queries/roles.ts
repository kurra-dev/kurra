// Access > Roles queries. Endpoints follow web/src/lib/api.ts and enterprise/customroles/routes.go. The roles routes exist
// only on an enterprise build; on any other build they answer 404, which the page treats like an unlicensed organization.
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { request, unwrap } from "../api";
import { queryString } from "../query-string";
import type { PermissionInfo, RoleInput, RoleRecord } from "../types-roles";

export const roleKeys = {
  catalog: ["role-permission-catalog"] as const,
  roles: (tenantId: string) => ["roles", tenantId] as const,
  members: (tenantId: string) => ["role-members", tenantId] as const,
};

const PAGE_LIMIT = 200; // pagination.MaxLimit
/** Up to this many pages of members are read to count them per role (a bounded read, never "all"). */
export const MEMBER_PAGES = 5;

interface UserRow {
  role?: string;
}
interface UserPage {
  data: UserRow[];
  meta?: { has_more?: boolean; next_cursor?: string };
}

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
  usersPage: (tenantId: string, cursor?: string, signal?: AbortSignal) =>
    request<UserPage>(
      "GET",
      `/api/v1/tenants/${tenantId}/users${queryString({
        limit: PAGE_LIMIT,
        cursor,
      })}`,
      undefined,
      { signal },
    ),
};

/** The permission catalog: deployment-wide and fixed at runtime. */
export function usePermissionCatalog(enabled: boolean) {
  return useQuery({
    queryKey: roleKeys.catalog,
    queryFn: ({ signal }) => rolesApi.catalog(signal),
    staleTime: 5 * 60 * 1000,
    enabled,
  });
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

export interface MemberCounts {
  /** Members per role name. */
  byRole: Record<string, number>;
  /** True when more than MEMBER_PAGES pages exist: the counts are lower bounds. */
  truncated: boolean;
}

/** Members per role name from the tenant's user list (users:read). The API has no per-role count. */
export function useRoleMemberCounts(tenantId: string, enabled: boolean) {
  return useQuery({
    queryKey: roleKeys.members(tenantId),
    queryFn: async ({ signal }): Promise<MemberCounts> => {
      const byRole: Record<string, number> = {};
      let cursor: string | undefined;
      for (let page = 0; page < MEMBER_PAGES; page += 1) {
        const res = await rolesApi.usersPage(tenantId, cursor, signal);
        for (const u of res.data) {
          if (u.role) byRole[u.role] = (byRole[u.role] ?? 0) + 1;
        }
        cursor = res.meta?.has_more ? res.meta.next_cursor : undefined;
        if (!cursor) return { byRole, truncated: false };
      }
      return { byRole, truncated: true };
    },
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
