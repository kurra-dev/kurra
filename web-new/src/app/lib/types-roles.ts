// Response shapes for Access > Roles, copied from web/src/lib/types.ts and enterprise/customroles (roleResponse).

/** One GET /permissions catalog entry (rbac.PermissionInfo). Any signed-in principal may read it, at any tier. */
export interface PermissionInfo {
  key: string;
  description: string;
}

/** A system role (`is_system`, no tenant_id) or one of the tenant's own custom roles. */
export interface RoleRecord {
  id: string;
  tenant_id?: string;
  name: string;
  description?: string;
  is_system: boolean;
  permissions: string[];
  created_at: string;
  updated_at: string;
}

/** The body of POST and PUT (a full replace). */
export interface RoleInput {
  name: string;
  description?: string;
  permissions: string[];
}
