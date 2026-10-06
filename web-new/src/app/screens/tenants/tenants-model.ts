// Pure rules for Organization > Tenants: the slug, the name check, the tenant limit, member counts, filtering and sorting.
import type { OrgMember } from "../../lib/types-activity";
import type { Tenant } from "../../lib/types-shell";
import { SYSTEM_ROLE_ORDER } from "../roles/roles-model";
import type { SortDir, SortKey, TenantsSearch } from "./tenants-state";

/** The server does not check the name; this is the page's own bound. */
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
 * The slug sent on create. The server stores what it is given and a collision is a 500, so the name is reduced to lower
 * case words joined by "-", cut to 40 characters, and a random suffix is always added.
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

export interface TenantRow extends Tenant {
  /** Accounts in the tenant; undefined when the people list could not be read. */
  members?: number;
}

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

export function withMembers(
  tenants: readonly Tenant[],
  counts: ReadonlyMap<string, number> | undefined,
): TenantRow[] {
  return tenants.map((t) =>
    counts ? { ...t, members: counts.get(t.id) ?? 0 } : { ...t },
  );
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
  return search.q?.trim() ? 1 : 0;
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
