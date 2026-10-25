import type { SortValue } from "@/components/table";
import { sortRows as sortByValue } from "@/components/table/table-sort";

import { APP_BASE } from "../../lib/paths";
import type { EverHostedName, Registry } from "../../lib/types-registries";
import { ecosystemName } from "../package-detail/ecosystem";
import { statusRank } from "../registry-common/registry-model";
import {
  splitList,
  statesOf,
  type HostedSearch,
  type SortDir,
  type SortKey,
} from "./hosted-state";

/** The hosted-registry limit as the header chip and the Create and Restore actions need it. */
export interface HostedQuota {
  used: number;
  max: number;
  full: boolean;
}

/** Null when the count is unknown or the limit is zero or missing (unlimited or unknown): nothing is shown or blocked. */
export function hostedQuota(
  used: number | undefined,
  max: number | undefined,
): HostedQuota | null {
  if (used === undefined || max === undefined || max <= 0) return null;
  return { used, max, full: used >= max };
}

/** What the URL column and the search read: the path a client uses, or the hostname. */
export const addressOf = (r: Registry) =>
  r.addressing === "hostname"
    ? (r.hostname ?? r.slug)
    : `/${r.ecosystem}/${r.slug}/`;

export function matchesQuery(row: Registry, q: string | undefined): boolean {
  const needle = q?.trim().toLowerCase();
  if (!needle) return true;
  return [
    row.display_name,
    row.slug,
    addressOf(row),
    ecosystemName(row.ecosystem),
  ].some((v) => v.toLowerCase().includes(needle));
}

export function applyFilters(
  rows: readonly Registry[],
  search: HostedSearch,
): Registry[] {
  const eco = splitList(search.eco);
  return rows.filter(
    (r) =>
      (eco.length === 0 || eco.includes(r.ecosystem)) &&
      matchesQuery(r, search.q),
  );
}

export const appliedFilterCount = (s: HostedSearch) => {
  const states = statesOf(s.state);
  const custom =
    states.length === 1 && states[0] === "active" ? 0 : states.length;
  return splitList(s.eco).length + (s.q?.trim() ? 1 : 0) + custom;
};

export const effectiveSort = (s: HostedSearch) => ({
  key: (s.sort ?? "name") as SortKey,
  direction: (s.dir ?? "asc") as SortDir,
});

const byText = (a: string, b: string) =>
  a.localeCompare(b, undefined, { sensitivity: "base" });

/** What a column sorts a registry by; strict mode counts as on when the server omits it. */
function sortValue(key: SortKey, now: Date): (r: Registry) => SortValue {
  switch (key) {
    case "status":
      return (r) => statusRank(r, now);
    case "ecosystem":
      return (r) => ecosystemName(r.ecosystem);
    case "address":
      return (r) => addressOf(r);
    case "strict":
      return (r) => r.strict_mode ?? true;
    case "retention":
      return (r) => r.retention_days;
    case "created":
      return (r) => new Date(r.created_at);
    default:
      return (r) => r.display_name;
  }
}

/** Sorted by the column's value; rows that tie stay in name order. */
export function sortRows(
  rows: readonly Registry[],
  key: SortKey,
  direction: SortDir,
  now: Date = new Date(),
): Registry[] {
  const byName = [...rows].sort(
    (a, b) =>
      byText(a.display_name, b.display_name) ||
      byText(a.slug, b.slug) ||
      a.id.localeCompare(b.id),
  );
  return [...sortByValue(byName, sortValue(key, now), { key, direction })];
}

/** A hosted registry's own address: the list with its drawer open. */
export const hostedHref = (id: string) =>
  `${APP_BASE}/registry/hosted?registry=${encodeURIComponent(id)}`;

/** The key the ever-hosted ledger uses for a row. */
export const nameKey = (n: Pick<EverHostedName, "ecosystem" | "name">) =>
  `${n.ecosystem}:${n.name}`;

export function applyNameFilters(
  rows: readonly EverHostedName[],
  search: HostedSearch,
): EverHostedName[] {
  const eco = splitList(search.eco);
  const needle = search.q?.trim().toLowerCase();
  return rows
    .filter(
      (n) =>
        (eco.length === 0 || eco.includes(n.ecosystem)) &&
        (!needle || n.name.toLowerCase().includes(needle)),
    )
    .sort(
      (a, b) =>
        byText(ecosystemName(a.ecosystem), ecosystemName(b.ecosystem)) ||
        byText(a.name, b.name),
    );
}

export const appliedNameFilterCount = (s: HostedSearch) =>
  splitList(s.eco).length + (s.q?.trim() ? 1 : 0);
