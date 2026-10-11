import type { SortValue } from "@/components/table";
import { sortRows as sortByValue } from "@/components/table/table-sort";

import { APP_BASE } from "../../lib/paths";
import type { Registry, UpstreamCredential } from "../../lib/types-registries";
import { ecosystemName } from "../package-detail/ecosystem";
import {
  credentialLabel,
  settingEntries,
  shortUrl,
  statusRank,
} from "../registry-common/registry-model";
import {
  splitList,
  statesOf,
  type MirrorsSearch,
  type SortDir,
  type SortKey,
} from "./mirrors-state";

/** What the address column and the search read: the path a client uses, or the hostname. */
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
    row.upstream_url ?? "",
    ecosystemName(row.ecosystem),
  ].some((v) => v.toLowerCase().includes(needle));
}

export function applyFilters(
  rows: readonly Registry[],
  search: MirrorsSearch,
): Registry[] {
  const eco = splitList(search.eco);
  return rows.filter(
    (r) =>
      (eco.length === 0 || eco.includes(r.ecosystem)) &&
      matchesQuery(r, search.q),
  );
}

/** Active filters: ecosystems, search, and any state beyond the default (active only). */
export const appliedFilterCount = (s: MirrorsSearch) => {
  const states = statesOf(s.state);
  const customStates =
    states.length === 1 && states[0] === "active" ? 0 : states.length;
  return splitList(s.eco).length + (s.q?.trim() ? 1 : 0) + customStates;
};

export const effectiveSort = (s: MirrorsSearch) => ({
  key: (s.sort ?? "name") as SortKey,
  direction: (s.dir ?? "asc") as SortDir,
});

const byText = (a: string, b: string) =>
  a.localeCompare(b, undefined, { sensitivity: "base" });

/**
 * What a column sorts a mirror by. A mirror with no credential, or whose credential this person can't read or can't be
 * found, has no value and sorts last.
 */
function sortValue(
  key: SortKey,
  now: Date,
  credentials: ReadonlyMap<string, UpstreamCredential> | undefined,
): (r: Registry) => SortValue {
  switch (key) {
    case "status":
      return (r) => statusRank(r, now);
    case "ecosystem":
      return (r) => ecosystemName(r.ecosystem);
    case "address":
      return (r) => addressOf(r);
    case "upstream":
      return (r) => upstreamCell(r);
    case "credential":
      return (r) => {
        const c = r.upstream_credential_id
          ? credentials?.get(r.upstream_credential_id)
          : undefined;
        return c ? credentialLabel(c) : null;
      };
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
  credentials?: ReadonlyMap<string, UpstreamCredential>,
): Registry[] {
  const byName = [...rows].sort(
    (a, b) =>
      byText(a.display_name, b.display_name) ||
      byText(a.slug, b.slug) ||
      a.id.localeCompare(b.id),
  );
  return [
    ...sortByValue(byName, sortValue(key, now, credentials), {
      key,
      direction,
    }),
  ];
}

/** A mirror's own address: the list with its drawer open. */
export const mirrorHref = (id: string) =>
  `${APP_BASE}/registry/mirrors?mirror=${encodeURIComponent(id)}`;

/** A short rendering of the upstream for a cell. */
export const upstreamCell = (r: Registry) => shortUrl(r.upstream_url ?? "");

export { settingEntries };

/** A CIDR: IPv4 a.b.c.d/0-32 or IPv6 (colons) /0-128. The server parses it for real. */
export function looksLikeCidr(v: string): boolean {
  const m = /^([0-9a-fA-F:.]+)\/(\d{1,3})$/.exec(v.trim());
  if (!m) return false;
  const bits = Number(m[2]);
  if (m[1]!.includes(":")) return bits <= 128;
  const parts = m[1]!.split(".");
  return (
    bits <= 32 &&
    parts.length === 4 &&
    parts.every((p) => /^\d{1,3}$/.test(p) && Number(p) <= 255)
  );
}
