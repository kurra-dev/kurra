// Pure rules for Access > Members: filtering, sorting, activity buckets, role options and input checks.
import type {
  MemberInvite,
  MemberToken,
  TenantUser,
} from "../../lib/types-members";
import type { RoleRecord } from "../../lib/types-roles";
import { SYSTEM_ROLE_ORDER, sortRoles } from "../roles/roles-model";
import type { MembersSearch, SortDir, SortKey } from "./members-state";
import { splitList } from "./members-state";

export const ADMIN_ROLE = "admin";
/** The role POST .../users grants: the least privilege, so adding by email never widens access. */
export const BASELINE_ROLE = "read_only";
export const DAY_MS = 86_400_000;
/** "Recent" activity: a sign-in or a token use within this many days. */
export const RECENT_DAYS = 30;
/** Above this many roles the picker is a searchable combobox instead of a select. */
export const COMBOBOX_FROM = 12;

export type ActivityBucket = "recent" | "stale" | "never";
export const ACTIVITY_BUCKETS: readonly ActivityBucket[] = [
  "recent",
  "stale",
  "never",
];

export function activityBucket(
  user: Pick<TenantUser, "last_active_at">,
  now: number,
): ActivityBucket {
  if (!user.last_active_at) return "never";
  const at = Date.parse(user.last_active_at);
  if (Number.isNaN(at)) return "never";
  return now - at <= RECENT_DAYS * DAY_MS ? "recent" : "stale";
}

export function appliedFilterCount(search: MembersSearch): number {
  return (
    splitList(search.role).length +
    splitList(search.activity).length +
    (search.q?.trim() ? 1 : 0)
  );
}

export function applyFilters(
  users: readonly TenantUser[],
  search: MembersSearch,
  now: number,
): TenantUser[] {
  const roles = splitList(search.role);
  const buckets = splitList(search.activity);
  const q = search.q?.trim().toLowerCase() ?? "";
  return users.filter(
    (u) =>
      (roles.length === 0 || roles.includes(u.role)) &&
      (buckets.length === 0 || buckets.includes(activityBucket(u, now))) &&
      (!q ||
        u.email.toLowerCase().includes(q) ||
        u.role.toLowerCase().includes(q)),
  );
}

const time = (iso: string | undefined) => {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isNaN(t) ? -Infinity : t;
};

export function effectiveSort(search: MembersSearch): {
  key: SortKey;
  direction: SortDir;
} {
  return {
    key: search.sort ?? "member",
    direction:
      search.dir ??
      (search.sort === "active" || search.sort === "added" ? "desc" : "asc"),
  };
}

export function sortMembers(
  users: readonly TenantUser[],
  key: SortKey,
  direction: SortDir,
): TenantUser[] {
  const sign = direction === "asc" ? 1 : -1;
  const by = (a: TenantUser, b: TenantUser): number => {
    switch (key) {
      case "role":
        return a.role.localeCompare(b.role);
      case "active":
        return time(a.last_active_at) - time(b.last_active_at);
      case "added":
        return time(a.created_at) - time(b.created_at);
      default:
        return a.email.localeCompare(b.email);
    }
  };
  return [...users].sort(
    (a, b) => sign * by(a, b) || a.email.localeCompare(b.email),
  );
}

export interface RoleOption {
  name: string;
  system: boolean;
  /** The role's id on the Roles page; unknown when the roles list cannot be read. */
  id?: string;
  description?: string;
}

/**
 * What the role pickers offer: the five system roles always, in product order, plus the tenant's custom roles when the
 * roles list was readable (an unlicensed tenant, or someone without roles:read, sees system roles only).
 */
export function roleOptions(
  roles: readonly RoleRecord[] | undefined,
): RoleOption[] {
  const byName = new Map((roles ?? []).map((r) => [r.name, r]));
  const system: RoleOption[] = SYSTEM_ROLE_ORDER.map((name) => ({
    name,
    system: true,
    id: byName.get(name)?.id,
    description: byName.get(name)?.description,
  }));
  const custom: RoleOption[] = sortRoles(roles ?? []).custom.map((r) => ({
    name: r.name,
    system: false,
    id: r.id,
    description: r.description,
  }));
  return [...system, ...custom];
}

/** The picker's options with the member's current role kept in the list when it is not one the roles list knows. */
export function withCurrentRole(
  options: readonly RoleOption[],
  current: string | undefined,
): RoleOption[] {
  if (!current || options.some((o) => o.name === current)) return [...options];
  return [...options, { name: current, system: false }];
}

/** The role names the Role filter offers: those on the loaded members, in product order then A to Z. */
export function rolesPresent(users: readonly TenantUser[]): RoleOption[] {
  const names = new Set(users.map((u) => u.role).filter(Boolean));
  const rank = (n: string) => {
    const i = (SYSTEM_ROLE_ORDER as readonly string[]).indexOf(n);
    return i === -1 ? SYSTEM_ROLE_ORDER.length : i;
  };
  return [...names]
    .sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))
    .map((name) => ({
      name,
      system: (SYSTEM_ROLE_ORDER as readonly string[]).includes(name),
    }));
}

export function adminCount(users: readonly TenantUser[]): number {
  return users.filter((u) => u.role === ADMIN_ROLE).length;
}

/**
 * True when `user` is the only admin and the whole list is known (every page read). Changing or removing them would leave
 * the tenant without one. The server does not enforce this, so the page does.
 */
export function isSoleAdmin(
  users: readonly TenantUser[],
  user: TenantUser,
  complete: boolean,
): boolean {
  return complete && user.role === ADMIN_ROLE && adminCount(users) === 1;
}

export const tokensFor = (
  tokens: readonly MemberToken[],
  userId: string,
): MemberToken[] => tokens.filter((t) => t.created_by === userId);

export const inviteExpired = (invite: MemberInvite, now: number): boolean =>
  Date.parse(invite.expires_at) <= now;

export const EMAIL_MAX = 254;
export const LOGIN_MAX = 39;

export type InputProblem = "required" | "invalid" | "too-long";

export function validateEmail(value: string): InputProblem | null {
  const v = value.trim();
  if (!v) return "required";
  if (v.length > EMAIL_MAX) return "too-long";
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(v) ? null : "invalid";
}

/** A leading @ is allowed and dropped: people paste handles. */
export const normalizeLogin = (value: string): string =>
  value.trim().replace(/^@/, "");

/** GitHub's rule: letters, digits and single hyphens, not at either end, at most 39 characters. */
export function validateLogin(value: string): InputProblem | null {
  const v = normalizeLogin(value);
  if (!v) return "required";
  if (v.length > LOGIN_MAX) return "too-long";
  return /^[A-Za-z0-9]+(?:-[A-Za-z0-9]+)*$/.test(v) ? null : "invalid";
}

export const sameEmail = (a: string, b: string): boolean =>
  a.trim().toLowerCase() === b.trim().toLowerCase();
