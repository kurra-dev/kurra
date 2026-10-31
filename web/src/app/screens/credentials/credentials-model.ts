import type { SortValue } from "@/components/table";
import { sortRows as sortByValue } from "@/components/table/table-sort";

import { APP_BASE } from "../../lib/paths";
import type {
  CredentialScheme,
  Registry,
  RegistryState,
  UpstreamCredential,
} from "../../lib/types-registries";
import {
  splitList,
  type CredentialsSearch,
  type SortDir,
  type SortKey,
} from "./credentials-state";

export const NAME_MAX = 100;
export const DESCRIPTION_MAX = 500;
export const USERNAME_MAX = 255;
export const SECRET_MAX = 8192;

export const SCHEMES: readonly CredentialScheme[] = ["basic", "bearer", "raw"];

/* eslint-disable lingui/no-unlocalized-strings -- the three type names are HTTP authentication vocabulary, shown as written */
export const SCHEME_LABEL: Record<CredentialScheme, string> = {
  basic: "Basic",
  bearer: "Bearer",
  raw: "Raw",
};
/* eslint-enable lingui/no-unlocalized-strings */

/** The label of a credential's scheme; the server sends it as a plain string, so an unknown one shows as sent. */
export const schemeName = (scheme: string) =>
  isScheme(scheme) ? SCHEME_LABEL[scheme] : scheme;

/**
 * A mirror that references a credential. The server's usage carries only the id and the state; the name and ecosystem are
 * known when this person can list the mirrors (a removed or purged one is not in the active list, so it has none).
 */
export interface MirrorUse {
  id: string;
  state: RegistryState;
  name?: string;
  ecosystem?: string;
}

export type UsageMap = ReadonlyMap<string, readonly MirrorUse[]>;

const STATE_RANK = { active: 0, removed: 1, purged: 2 } as const;
const byBase = (a: string, b: string) =>
  a.localeCompare(b, undefined, { sensitivity: "base" });

/** Active ones first, then by name (or id when it has none). */
function sortUses(list: MirrorUse[]): MirrorUse[] {
  return list.sort(
    (a, b) =>
      STATE_RANK[a.state] - STATE_RANK[b.state] ||
      byBase(a.name ?? "", b.name ?? "") ||
      a.id.localeCompare(b.id),
  );
}

/** A usage entry's state; the spec types it as a plain string, but the server always writes a registry state. */
export const usageState = (state: string) => state as RegistryState;

/** The usage the credentials carry, named from `named` (the active mirrors, when this person can list them). */
export function usageFromCredentials(
  rows: readonly UpstreamCredential[],
  named: readonly Registry[],
): Map<string, MirrorUse[]> {
  const byId = new Map(named.map((m) => [m.id, m]));
  const map = new Map<string, MirrorUse[]>();
  for (const c of rows) {
    map.set(
      c.id,
      sortUses(
        c.registries.map((r) => {
          const m = byId.get(r.id);
          return {
            id: r.id,
            state: usageState(r.state),
            ...(m ? { name: m.display_name, ecosystem: m.ecosystem } : {}),
          };
        }),
      ),
    );
  }
  return map;
}

/** How many of them still serve (active); removed and purged ones only block a delete. */
export const activeUses = (list: readonly MirrorUse[] | undefined) =>
  list?.filter((m) => m.state === "active").length ?? 0;

/** A mirror's own address: the Mirrors list with its drawer open (a removed or purged one needs its state shown). */
export function mirrorLink(
  mirrorsPath: string,
  r: { id: string; state: RegistryState },
): string {
  const state = r.state === "active" ? "" : `&state=${r.state}`;
  return `${mirrorsPath}?mirror=${encodeURIComponent(r.id)}${state}`;
}

/** The label of a mirror use: its name, else a short id (the server names ids only). */
export const mirrorUseLabel = (
  m: MirrorUse,
  fallback: (id: string) => string,
) => m.name ?? fallback(m.id);

/** Mirrors live under the app base; the route hands the exact path (the nav entry) so a rename follows. */
export const defaultMirrorsPath = `${APP_BASE}/registry/mirrors`;

export function matchesQuery(
  c: UpstreamCredential,
  q: string | undefined,
  usage: UsageMap,
): boolean {
  const needle = q?.trim().toLowerCase();
  if (!needle) return true;
  return [
    c.name,
    c.description ?? "",
    c.username ?? "",
    schemeName(c.scheme),
    c.scheme,
    ...(usage.get(c.id) ?? []).flatMap((m) => (m.name ? [m.name] : [])),
  ].some((v) => v.toLowerCase().includes(needle));
}

export function applyFilters(
  rows: readonly UpstreamCredential[],
  search: CredentialsSearch,
  usage: UsageMap,
): UpstreamCredential[] {
  const schemes = splitList(search.scheme);
  const use = splitList(search.use);
  // Both or neither is no filter.
  const used = use.length === 1 ? use[0] === "used" : undefined;
  return rows.filter(
    (c) =>
      (schemes.length === 0 || schemes.includes(c.scheme)) &&
      (used === undefined || (usage.get(c.id)?.length ?? 0) > 0 === used) &&
      matchesQuery(c, search.q, usage),
  );
}

/** Active filters: schemes, uses, and the search. */
export const appliedFilterCount = (s: CredentialsSearch) =>
  splitList(s.scheme).length + splitList(s.use).length + (s.q?.trim() ? 1 : 0);

export const effectiveSort = (s: CredentialsSearch) => ({
  key: (s.sort ?? "name") as SortKey,
  direction: (s.dir ?? "asc") as SortDir,
});

const byText = (a: string, b: string) =>
  a.localeCompare(b, undefined, { sensitivity: "base" });

/** What a column sorts a credential by; one never used, or without a username or rate limit, has no value and sorts last. */
function sortValue(
  key: SortKey,
  usage: UsageMap,
): (c: UpstreamCredential) => SortValue {
  switch (key) {
    case "scheme":
      return (c) => schemeName(c.scheme);
    case "username":
      return (c) => c.username;
    case "used":
      return (c) => usage.get(c.id)?.length ?? 0;
    case "ratelimit":
      return (c) => c.upstream_rate_limit?.requests_per_second ?? null;
    case "created":
      return (c) => new Date(c.created_at);
    case "updated":
      return (c) => new Date(c.updated_at);
    case "rotated":
      return (c) => new Date(c.secret_rotated_at);
    case "lastused":
      return (c) => (c.last_used_at ? new Date(c.last_used_at) : null);
    default:
      return (c) => c.name;
  }
}

/** Sorted by the column's value; credentials that tie stay in name order. */
export function sortRows(
  rows: readonly UpstreamCredential[],
  key: SortKey,
  direction: SortDir,
  usage: UsageMap,
): UpstreamCredential[] {
  const byName = [...rows].sort(
    (a, b) => byText(a.name, b.name) || a.id.localeCompare(b.id),
  );
  return [...sortByValue(byName, sortValue(key, usage), { key, direction })];
}

export type FieldProblem = "required" | "too-long" | null;

export function validateName(v: string): FieldProblem {
  const t = v.trim();
  if (!t) return "required";
  return t.length > NAME_MAX ? "too-long" : null;
}

export const validateDescription = (v: string): FieldProblem =>
  v.length > DESCRIPTION_MAX ? "too-long" : null;

/** Basic needs a username; no other scheme uses one. */
export function validateUsername(
  scheme: CredentialScheme,
  v: string,
): FieldProblem {
  if (scheme !== "basic") return null;
  if (!v.trim()) return "required";
  return v.length > USERNAME_MAX ? "too-long" : null;
}

/** The server's only rules: present, at most 8,192 characters. Never a format or strength rule (SEC-08). */
export function validateSecret(v: string): FieldProblem {
  if (!v) return "required";
  return v.length > SECRET_MAX ? "too-long" : null;
}

export const ALLOWED_UPSTREAMS_MAX = 25;

/** The URL prefixes typed one per line: trimmed, blank lines dropped, repeats kept once in order. */
export function parseAllowedUpstreams(v: string): string[] {
  const seen = new Set<string>();
  for (const line of v.split(/\r?\n/)) {
    const entry = line.trim();
    if (entry) seen.add(entry);
  }
  return [...seen];
}

/** The server's early rules: at least one, at most 25, each an http(s) URL with no user info, query or fragment. */
export function validateAllowedUpstreams(
  list: readonly string[],
): "required" | "too-many" | "invalid" | null {
  if (list.length === 0) return "required";
  if (list.length > ALLOWED_UPSTREAMS_MAX) return "too-many";
  for (const entry of list) {
    let url: URL;
    try {
      url = new URL(entry);
    } catch {
      return "invalid";
    }
    if (
      (url.protocol !== "http:" && url.protocol !== "https:") ||
      url.username ||
      url.password ||
      url.search ||
      url.hash ||
      entry.includes("?") ||
      entry.includes("#")
    )
      return "invalid";
  }
  return null;
}

export const isScheme = (v: string): v is CredentialScheme =>
  (SCHEMES as readonly string[]).includes(v);

/** Both fields of a credential's upstream rate limit (upstreamcred.MaxRateLimit). */
export const RATE_LIMIT_MAX = 10000;

type RateLimit = NonNullable<UpstreamCredential["upstream_rate_limit"]>;
type RateProblem = "required" | "invalid" | "range" | null;

/** The number in a field, thousands separators allowed; NaN when it isn't one, null when empty. */
function fieldNumber(v: string): number | null {
  const t = v.trim().replace(/,/g, "");
  if (!t) return null;
  return /^\d+(\.\d+)?$/.test(t) ? Number(t) : NaN;
}

/** Requests a second: more than 0, at most 10000. Empty is no limit, and valid. */
export function validateRate(v: string): RateProblem {
  const n = fieldNumber(v);
  if (n === null) return null;
  if (Number.isNaN(n)) return "invalid";
  return n <= 0 || n > RATE_LIMIT_MAX ? "range" : null;
}

/** A whole number from 1 to 10000; empty uses the rate rounded up. It needs a rate. */
export function validateBurst(v: string, rate: string): RateProblem {
  const n = fieldNumber(v);
  if (n === null) return null;
  if (fieldNumber(rate) === null) return "required";
  if (!Number.isInteger(n)) return "invalid";
  return n < 1 || n > RATE_LIMIT_MAX ? "range" : null;
}

/**
 * What a save sends for the upstream rate limit: undefined when it doesn't change, null to remove it, or the new limit
 * (without a burst when the field is empty: the server then uses the rate rounded up). Valid fields only.
 */
export function rateLimitChange(
  before: RateLimit | undefined,
  rate: string,
  burst: string,
): { requests_per_second: number; burst?: number } | null | undefined {
  const r = fieldNumber(rate);
  if (r === null) return before ? null : undefined;
  const b = fieldNumber(burst);
  if (before && before.requests_per_second === r && before.burst === b)
    return undefined;
  return b === null
    ? { requests_per_second: r }
    : { requests_per_second: r, burst: b };
}
