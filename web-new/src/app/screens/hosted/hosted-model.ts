import { APP_BASE } from "../../lib/paths";
import type { EverHostedName, Registry } from "../../lib/types-registries";
import { ecosystemName } from "../package-detail/ecosystem";
import {
  splitList,
  statesOf,
  type HostedSearch,
  type SortDir,
  type SortKey,
} from "./hosted-state";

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

export function sortRows(
  rows: readonly Registry[],
  key: SortKey,
  direction: SortDir,
): Registry[] {
  const sign = direction === "asc" ? 1 : -1;
  const compare = (a: Registry, b: Registry) => {
    if (key === "created") return a.created_at.localeCompare(b.created_at);
    if (key === "ecosystem")
      return (
        byText(ecosystemName(a.ecosystem), ecosystemName(b.ecosystem)) ||
        byText(a.display_name, b.display_name)
      );
    return byText(a.display_name, b.display_name) || byText(a.slug, b.slug);
  };
  return [...rows].sort(
    (a, b) => sign * compare(a, b) || a.id.localeCompare(b.id),
  );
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
