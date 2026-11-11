// Response shape of the caller's own identity endpoint (internal/api: GET /api/v1/me), from the generated schema.
import type { Schema } from "./api-types";

/**
 * `role` is display-only (a custom role's name is not one of the fixed five): gate UI on `permissions`. `org_role` is
 * null without an organization role (always for a service principal or an unattributed token); its keys are already in
 * `permissions`.
 */
export type Me = Schema<"Me">;

/** A session working in a tenant. An organization session (organization role, no tenant) has `tenant` and `role` null. */
export type TenantMe = Me & {
  tenant: NonNullable<Me["tenant"]>;
  role: string;
};

export function hasTenant(me: Me): me is TenantMe {
  return me.tenant !== null && me.role !== null;
}
