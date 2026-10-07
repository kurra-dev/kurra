// Response shapes for Organization > Organization members (internal/api/org_memberships.go).

/** The organization roles. Owner works in every build; auditor and viewer need the advanced RBAC entitlement. */
export type OrgRole = "owner" | "auditor" | "viewer";

export const ORG_ROLES: readonly OrgRole[] = ["owner", "auditor", "viewer"];

// GET /api/v1/organizations/{org}/memberships -> {"data": OrgMembership[]}; POST answers one (201 new, 200 changed).
export interface OrgMembership {
  user_id: string;
  organization_id: string;
  role: OrgRole;
  created_at: string;
}
