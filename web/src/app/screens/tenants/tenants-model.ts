// Pure rules for Organization > Tenants: the name check, the tenant limit, rows, filtering and sorting.
import type { OrgMember } from "../../lib/types-activity";
import type { RoleRecord } from "../../lib/types-roles";
import type { OrgTenant } from "../../lib/types-shell";
import { SYSTEM_ROLE_ORDER } from "../roles/roles-model";
import type { SortDir, SortKey, TenantsSearch } from "./tenants-state";

/** The same bound the server applies (it trims, requires a name and refuses more than 80 characters). */
export const NAME_MAX = 80;

/** The slug rules of the server: lowercase letters, digits and inner hyphens, at most 63 characters. */
export const SLUG_MAX = 63;
const SLUG_PATTERN = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;

export type SlugProblem = "invalid" | "too-long";

/** A slug is optional: empty is fine, and the server then derives one from the name. */
export function validateSlug(slug: string): SlugProblem | null {
  const trimmed = slug.trim();
  if (!trimmed) return null;
  if (trimmed.length > SLUG_MAX) return "too-long";
  return SLUG_PATTERN.test(trimmed) ? null : "invalid";
}

/** The roles a person can be given here: the five built-in ones, least access first as the default. */
export const GRANT_ROLES = SYSTEM_ROLE_ORDER;
export const DEFAULT_GRANT_ROLE = "reader";

export function isGrantRole(value: string): boolean {
  return (GRANT_ROLES as readonly string[]).includes(value);
}

export type NameProblem = "required" | "too-long";

export function validateName(name: string): NameProblem | null {
  const trimmed = name.trim();
  if (!trimmed) return "required";
  return [...trimmed].length > NAME_MAX ? "too-long" : null;
}

/** The tenant limit as the header and the Add action need it. */
export interface QuotaState {
  used: number;
  max: number;
  full: boolean;
}

/**
 * The effective limit is the licensed one when above zero, else the organization's own; zero or unknown means no limit
 * (what the server does on create).
 */
export function quotaState(
  used: number,
  licensedMax: number | undefined,
  organizationMax: number | undefined,
): QuotaState | null {
  const max =
    licensedMax !== undefined && licensedMax > 0
      ? licensedMax
      : (organizationMax ?? 0);
  if (max <= 0) return null;
  return { used, max, full: used >= max };
}

export interface TenantRow extends OrgTenant {
  /** The tenant is removed (listed with "Show removed"). */
  removed: boolean;
  /** A purge of the removed tenant has begun: it can no longer be restored, only purged again. */
  purging: boolean;
}

export type TenantStatus = "active" | "removed" | "purging";

export function tenantRows(tenants: readonly OrgTenant[]): TenantRow[] {
  return tenants.map((t) => {
    const removed = t.deleted_at !== undefined;
    return {
      ...t,
      removed,
      purging: removed && t.purge_started_at !== undefined,
    };
  });
}

export function tenantStatus(row: TenantRow): TenantStatus {
  return row.purging ? "purging" : row.removed ? "removed" : "active";
}

/**
 * The system roles the person may add themselves with: those whose permissions they all hold (the server's escalation
 * rule), in the order the page lists roles. The roles list is an enterprise route that needs `roles:read`, so without it
 * the holder of the system admin role (exempt from the rule) may pick any, and anyone else none: they can still be given
 * access afterwards.
 */
export function grantableRoles(
  roles: readonly RoleRecord[] | undefined,
  held: readonly string[],
  roleName: string,
): string[] {
  if (!roles) return roleName === "admin" ? [...GRANT_ROLES] : [];
  const have = new Set(held);
  return GRANT_ROLES.filter((name) => {
    const role = roles.find((r) => r.is_system && r.name === name);
    return role !== undefined && role.permissions.every((p) => have.has(p));
  });
}

/** A person who can be given access to the tenant: an organization member with no account in it yet. */
export interface GrantCandidate {
  email: string;
  /** The names of the tenants they already have an account in. */
  tenants: string[];
}

export function grantCandidates(
  people: readonly OrgMember[],
  tenantId: string,
): GrantCandidate[] {
  return people
    .filter((p) => !p.tenants.some((a) => a.tenant_id === tenantId))
    .map((p) => ({
      email: p.email,
      tenants: [...new Set(p.tenants.map((a) => a.tenant_name))],
    }))
    .sort((a, b) => a.email.localeCompare(b.email));
}

export function appliedFilterCount(search: TenantsSearch): number {
  return (search.q?.trim() ? 1 : 0) + (search.removed ? 1 : 0);
}

export function applyFilters(
  rows: readonly TenantRow[],
  search: TenantsSearch,
): TenantRow[] {
  const q = search.q?.trim().toLowerCase() ?? "";
  if (!q) return [...rows];
  return rows.filter(
    (r) => r.name.toLowerCase().includes(q) || r.slug.toLowerCase().includes(q),
  );
}

const compareText = (a: string, b: string) =>
  a.localeCompare(b, undefined, { sensitivity: "base", numeric: true });

export function sortRows(
  rows: readonly TenantRow[],
  key: SortKey,
  direction: SortDir,
): TenantRow[] {
  const sign = direction === "desc" ? -1 : 1;
  const by = (a: TenantRow, b: TenantRow): number => {
    switch (key) {
      case "slug":
        return compareText(a.slug, b.slug);
      case "members":
        return a.member_count - b.member_count;
      case "registries":
        return a.registry_count - b.registry_count;
      case "created":
        return Date.parse(a.created_at) - Date.parse(b.created_at);
      default:
        return compareText(a.name, b.name);
    }
  };
  // Name then id keep a tie stable and the order the same as the server's.
  return [...rows].sort(
    (a, b) =>
      sign * by(a, b) ||
      compareText(a.name, b.name) ||
      a.id.localeCompare(b.id),
  );
}

export function effectiveSort(search: TenantsSearch): {
  key: SortKey;
  direction: SortDir;
} {
  return { key: search.sort ?? "name", direction: search.dir ?? "asc" };
}
