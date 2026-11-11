// Response shapes for Organization > Organization members (internal/api/org_memberships.go), from the generated schema.
import { allOf, type Schema } from "./api-types";

/** The organization roles. Owner works in every build; auditor and viewer need the advanced RBAC entitlement. */
export type OrgRole = Schema<"OrgRole">;

/** Every organization role, most privileged first. */
export const ORG_ROLES = allOf<OrgRole>()(["owner", "auditor", "viewer"]);

// GET /api/v1/organizations/{org}/memberships -> {"data": OrgMembership[]}; POST answers one (201 new, 200 changed).
export type OrgMembership = Schema<"OrgMembership">;

// GET /api/v1/organizations/{org}/roles -> {"data": OrgRoleDefinition[]}: owner, auditor, viewer, keys sorted.
export type OrgRoleDefinition = Schema<"OrgRoleDefinition">;
