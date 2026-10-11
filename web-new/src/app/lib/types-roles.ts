// Response shapes for Access > Roles (enterprise/customroles, rbac.PermissionInfo), from the generated schema.
import type { Schema } from "./api-types";

/** One GET /permissions catalog entry (rbac.PermissionInfo). Any signed-in principal may read it, at any tier. */
export type PermissionInfo = Schema<"Permission">;

/** The kind of action a permission grants (rbac.VerbClass). */
export type PermissionVerbClass = PermissionInfo["verb_class"];

/** What a permission acts on (rbac.Scope): one registry, the tenant, or the whole organization. */
export type PermissionScope = PermissionInfo["scope"];

/**
 * A system role (`is_system`, no tenant_id) or one of the tenant's own custom roles. `member_count` and `token_count`
 * are on every role of a list or get, and absent from a create or update response.
 */
export type RoleRecord = Schema<"CustomRole">;

/** The body of POST and PUT (a full replace). */
export type RoleInput = Schema<"CustomRoleRequest">;

/**
 * A schema type whose `role` is a role name. The spec types a role as the five system roles, but a tenant's own custom
 * roles are named by the tenant, so on the wire it is any string.
 */
export type WithRoleName<T extends { role: string }> = Omit<T, "role"> & {
  role: string;
};
