// Pure rules for Organization > Tenants: the slug, the name check, the tenant limit, member counts, filtering and sorting.
import type { OrgMember } from "../../lib/types-activity";
import type { RoleRecord } from "../../lib/types-roles";
import type { OrgTenant } from "../../lib/types-shell";
import { SYSTEM_ROLE_ORDER } from "../roles/roles-model";
import type { SortDir, SortKey, TenantsSearch } from "./tenants-state";

/** The same bound the server applies (it trims, requires a name and refuses more than 80 characters). */
export const NAME_MAX = 80;
const SLUG_BASE_MAX = 40;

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

/** A random suffix of eight hex digits (four bytes). */
function randomSuffix(): string {
  const bytes = new Uint8Array(4);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/**
 * The slug sent on create to an older server, which stores what it is given (a collision is a 500): the name is reduced to
 * lower case words joined by "-", cut to 40 characters, and a random suffix is always added. A newer server derives the
 * slug itself (see `serverDerivesSlug`) and this is not used.
 */
export function deriveSlug(name: string, suffix: () => string = randomSuffix) {
  let slug = name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  if (!slug) slug = "tenant";
  if (slug.length > SLUG_BASE_MAX) slug = slug.slice(0, SLUG_BASE_MAX);
  return `${slug}-${suffix()}`;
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
  /** Accounts in the tenant: the server's `member_count`, else derived from the people list; undefined when neither is known. */
  members?: number;
  /** Registries that are not removed; only a newer server counts them. */
  registries?: number;
  /** The tenant is removed (listed with "Show removed"). */
  removed: boolean;
}

/**
 * A newer server says how many tenants it lists (`meta.total`) and sends the per-tenant counts, and derives the slug on
 * create. Its first list response is the only signal the page has, so an unknown (not yet loaded) server is treated as an
 * older one: it keeps sending a slug, which a newer server accepts and validates.
 */
export const serverDerivesSlug = (total: number | undefined): boolean =>
  total !== undefined;

/** Accounts per tenant id, from the organization's people (one entry per tenant account). */
export function memberCounts(
  people: readonly OrgMember[],
): Map<string, number> {
  const counts = new Map<string, number>();
  for (const person of people)
    for (const account of person.tenants)
      counts.set(account.tenant_id, (counts.get(account.tenant_id) ?? 0) + 1);
  return counts;
}

/** The server's own count wins; otherwise the derivation from the people list, when that was readable. */
export function withMembers(
  tenants: readonly OrgTenant[],
  counts: ReadonlyMap<string, number> | undefined,
): TenantRow[] {
  return tenants.map((t) => {
    const members =
      t.member_count ?? (counts ? (counts.get(t.id) ?? 0) : undefined);
    return {
      ...t,
      removed: t.deleted_at !== undefined,
      ...(members !== undefined ? { members } : {}),
      ...(t.registry_count !== undefined
        ? { registries: t.registry_count }
        : {}),
    };
  });
}

/** Every row carries the server's counts (an empty list proves nothing, so it is not counted as known). */
export const hasServerCounts = (tenants: readonly OrgTenant[]): boolean =>
  tenants.length > 0 && tenants.every((t) => t.member_count !== undefined);

/**
 * The system roles the person may add themselves with: those whose permissions they all hold (the server's escalation
 * rule), in the order the page lists roles. The roles list exists only on some builds, so without it the holder of the
 * system admin role (exempt from the rule) may pick any, and anyone else none: they can still be given access afterwards.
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
        return (a.members ?? -1) - (b.members ?? -1);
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
