// Pure logic of Organization > Organization members: joining memberships with the organization's people, the grant
// picker's candidates and the last-owner rule.
import type { OrgMember } from "../../lib/types-activity";
import {
  ORG_ROLES,
  type OrgMembership,
  type OrgRole,
} from "../../lib/types-org-members";

/** A membership with the person's identity, as the ledger shows it. `id` is the user id. */
export interface OrgMemberRow {
  id: string;
  /** Absent when the people list couldn't be read or doesn't have this user. */
  email?: string;
  role: OrgRole;
  created_at: string;
  /** Names of the tenants where the person has an account. */
  tenants: string[];
}

/** A person who can be granted a role: has an account (a user id) and no organization role yet. */
export interface GrantCandidate {
  userId: string;
  email: string;
  tenants: string[];
}

interface Person {
  email: string;
  tenants: string[];
}

/** user id to person. A user belongs to one organization and is the same id in each of its tenants. */
export function peopleById(members: readonly OrgMember[]): Map<string, Person> {
  const byId = new Map<string, Person>();
  for (const m of members) {
    const tenants = m.tenants.map((t) => t.tenant_name).filter(Boolean);
    for (const t of m.tenants)
      if (t.user_id && !byId.has(t.user_id))
        byId.set(t.user_id, { email: m.email, tenants });
  }
  return byId;
}

const rank = (role: OrgRole) => ORG_ROLES.indexOf(role);

/** Owners first, then auditors and viewers; by email inside a role, unknown identities last. */
export function joinMemberships(
  memberships: readonly OrgMembership[],
  members: readonly OrgMember[],
): OrgMemberRow[] {
  const people = peopleById(members);
  return memberships
    .map((m) => {
      const person = people.get(m.user_id);
      return {
        id: m.user_id,
        ...(person ? { email: person.email } : {}),
        role: m.role,
        created_at: m.created_at,
        tenants: person?.tenants ?? [],
      };
    })
    .sort(
      (a, b) =>
        rank(a.role) - rank(b.role) ||
        (a.email === undefined ? 1 : 0) - (b.email === undefined ? 1 : 0) ||
        (a.email ?? a.id).localeCompare(b.email ?? b.id),
    );
}

/** People of the organization with an account and no organization role, by email. */
export function grantCandidates(
  members: readonly OrgMember[],
  memberships: readonly OrgMembership[],
): GrantCandidate[] {
  const held = new Set(memberships.map((m) => m.user_id));
  const out: GrantCandidate[] = [];
  for (const [userId, person] of peopleById(members))
    if (!held.has(userId)) out.push({ userId, ...person });
  return out.sort((a, b) => a.email.localeCompare(b.email));
}

export const ownerCount = (memberships: readonly { role: OrgRole }[]) =>
  memberships.filter((m) => m.role === "owner").length;

/** The only owner: their role can't change and their membership can't go (the server refuses with a 409 too). */
export function isLastOwner(
  row: { role: OrgRole },
  memberships: readonly { role: OrgRole }[],
): boolean {
  return row.role === "owner" && ownerCount(memberships) <= 1;
}

/**
 * The rows matching the search text: in the person's email, their role (as shown, `roleName`) or a tenant they're in.
 * No text keeps every row.
 */
export function filterMembers(
  rows: readonly OrgMemberRow[],
  q: string | undefined,
  roleName: (role: OrgRole) => string,
): OrgMemberRow[] {
  const needle = q?.trim().toLowerCase() ?? "";
  if (!needle) return [...rows];
  return rows.filter((r) =>
    [r.email ?? "", roleName(r.role), ...r.tenants].some((s) =>
      s.toLowerCase().includes(needle),
    ),
  );
}

/** Roles that need the advanced RBAC entitlement. */
export const LICENSED_ROLES: readonly OrgRole[] = ["auditor", "viewer"];

export const isOrgRole = (v: unknown): v is OrgRole =>
  typeof v === "string" && (ORG_ROLES as readonly string[]).includes(v);
