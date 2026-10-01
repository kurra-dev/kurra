import type { GovernanceOverride } from "../../lib/types-shell";

/** The two lenses: held for review (quarantine) and denied (block). Isolated is the default, so it is no param. */
export type Lens = GovernanceOverride["decision"];
export const DEFAULT_LENS: Lens = "quarantine";

export type SortKey = "name" | "set_at";
export type SortDir = "asc" | "desc";

/** The URL's params. Every one is optional; the bare route is the Isolated queue, oldest first. */
export interface GovernanceSearch {
  decision?: "block";
  q?: string;
  /** Comma list of server ecosystem ids. */
  eco?: string;
  /** Comma list of who set the override; `-` stands for automated (no one set it). */
  by?: string;
  sort?: SortKey;
  dir?: SortDir;
}

/** The `by` value of an override nobody set (an automated decision). */
export const AUTOMATED = "-";

const text = (v: unknown) =>
  v === undefined || v === null || v === "" ? undefined : String(v);

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateGovernanceSearch(
  search: Record<string, unknown>,
): GovernanceSearch {
  const sort =
    search.sort === "name" || search.sort === "set_at"
      ? search.sort
      : undefined;
  return {
    decision: search.decision === "block" ? "block" : undefined,
    q: text(search.q),
    eco: text(search.eco),
    by: text(search.by),
    sort,
    dir:
      sort && (search.dir === "asc" || search.dir === "desc")
        ? search.dir
        : undefined,
  };
}

export const lensOf = (s: GovernanceSearch): Lens =>
  s.decision === "block" ? "block" : DEFAULT_LENS;

export const splitList = (v: string | undefined): string[] =>
  v ? v.split(",").filter(Boolean) : [];
export const joinList = (v: readonly string[]): string | undefined =>
  v.length > 0 ? v.join(",") : undefined;

/** One row of the queue. `id` is the identity the table and the selection use: an override has no id of its own. */
export interface GovernanceRow extends GovernanceOverride {
  id: string;
}

export const rowId = (o: GovernanceOverride): string =>
  `${o.ecosystem}/${o.name}@${o.version ?? ""}`;
export const toRow = (o: GovernanceOverride): GovernanceRow => ({
  ...o,
  id: rowId(o),
});

/** Who set it, as the filter and the filter chips know them: the user id (a newer server's `set_by_id`, else `set_by`). */
export const setByKey = (o: GovernanceOverride): string | undefined =>
  o.set_by_id || o.set_by || undefined;
/** Who set it, as a person reads it: the display name where the server sends one, else the id. */
export const setByLabel = (o: GovernanceOverride): string | undefined =>
  o.set_by_name || setByKey(o);

/** A denylist entry nobody set came from an automated check (an advisory match): there is no manual override to clear. */
export const isAutomated = (o: GovernanceOverride): boolean =>
  o.decision === "block" && !setByKey(o);

/** The sort the table shows: the URL's, else oldest first for the review queue and newest first for the denylist. */
export function effectiveSort(s: GovernanceSearch): {
  key: SortKey;
  direction: SortDir;
} {
  if (s.sort) return { key: s.sort, direction: s.dir ?? "asc" };
  return {
    key: "set_at",
    direction: lensOf(s) === "quarantine" ? "asc" : "desc",
  };
}

export function applyFilters(
  all: readonly GovernanceOverride[],
  s: GovernanceSearch,
): GovernanceRow[] {
  const lens = lensOf(s);
  const eco = splitList(s.eco);
  const by = splitList(s.by);
  const q = (s.q ?? "").trim().toLowerCase();
  const { key, direction } = effectiveSort(s);
  const dir = direction === "asc" ? 1 : -1;
  return all
    .filter(
      (o) =>
        o.decision === lens &&
        (eco.length === 0 || eco.includes(o.ecosystem)) &&
        (by.length === 0 || by.includes(setByKey(o) || AUTOMATED)) &&
        (q === "" ||
          [
            o.name,
            o.version,
            o.reason,
            o.set_by_name,
            o.set_by_id ?? o.set_by,
            o.ecosystem,
          ].some((f) => f?.toLowerCase().includes(q))),
    )
    .map(toRow)
    .sort((a, b) => {
      const c =
        key === "name"
          ? a.name.localeCompare(b.name) ||
            (a.version ?? "").localeCompare(b.version ?? "")
          : Date.parse(a.set_at) - Date.parse(b.set_at);
      return c !== 0 ? c * dir : a.id.localeCompare(b.id);
    });
}

export const appliedFilterCount = (s: GovernanceSearch): number =>
  splitList(s.eco).length + splitList(s.by).length + (s.q?.trim() ? 1 : 0);
