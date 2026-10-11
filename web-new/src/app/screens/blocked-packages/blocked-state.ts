import { PAGINATION_PARAMS } from "@/components/pagination";

import { BLOCK_GATES, type BlockedFilters } from "../../lib/types-blocked";

/** The page's lenses. Blocked is the default and is no URL param. */
export const VIEWS = ["blocked", "exceptions", "manual", "history"] as const;
export type View = (typeof VIEWS)[number];
export const DEFAULT_VIEW: View = "blocked";

/** The URL's params. Filters are comma lists; `entry` is the open drawer's id. */
export interface BlockedSearch {
  /** Absent means the Blocked view. */
  view?: Exclude<View, "blocked">;
  /** Ledger views only. */
  gate?: string;
  ecosystem?: string;
  /** Exceptions and Manual blocks only: who set them (user ids, `-` for no one recorded). */
  by?: string;
  q?: string;
  after?: string;
  /** A number in the URL (`?limit=25`): a string would be written quoted. */
  limit?: number;
  entry?: string;
}

const text = (v: unknown) =>
  v === undefined || v === null || v === ""
    ? undefined
    : String(v).trim() || undefined;

/** A filter as an array or a comma string, as a de-duplicated list. */
export const items = (v: unknown): string[] => {
  const raw = Array.isArray(v) ? v.map(String) : (text(v)?.split(",") ?? []);
  return [...new Set(raw.map((x) => x.trim()).filter(Boolean))];
};

export const splitList = (v: string | undefined): string[] =>
  v ? [...new Set(v.split(",").filter(Boolean))] : [];
export const joinList = (v: readonly string[]): string | undefined =>
  v.length > 0 ? v.join(",") : undefined;

const known = (v: unknown, allowed: readonly string[]) =>
  joinList(items(v).filter((x) => allowed.includes(x)));

const pageSizeParam = (v: unknown) => {
  const n = typeof v === "number" ? v : Number(text(v));
  return Number.isInteger(n) && n > 0 ? n : undefined;
};

/** Route `validateSearch`: malformed values are dropped, never thrown on (a stale link still opens). */
export function validateBlockedSearch(
  search: Record<string, unknown>,
): BlockedSearch {
  const view = text(search.view);
  return {
    view:
      view === "exceptions" || view === "manual" || view === "history"
        ? view
        : undefined,
    gate: known(search.gate, BLOCK_GATES),
    ecosystem: joinList(
      items(search.ecosystem).filter((e) => /^[a-z0-9][a-z0-9_-]*$/.test(e)),
    ),
    by: joinList(items(search.by)),
    q: text(search.q),
    after: text(search[PAGINATION_PARAMS.cursor]),
    limit: pageSizeParam(search[PAGINATION_PARAMS.pageSize]),
    entry: text(search.entry),
  };
}

export const viewOf = (search: BlockedSearch): View =>
  search.view ?? DEFAULT_VIEW;

/** Whether the view lists blocked-artifacts ledger entries (the others list governance overrides). */
export const isLedgerView = (view: View): boolean =>
  view === "blocked" || view === "history";

/** The statuses a ledger view asks for: Blocked is what is refused now, History what no longer is. */
/** The ledger table's id, under which a person's page size is remembered. */
export const LEDGER_TABLE_ID = "blocked-packages";

export const statusesOf = (view: View): string[] =>
  view === "history" ? ["resolved", "excepted"] : ["active"];

export function resolveBlockedFilters(search: BlockedSearch): BlockedFilters {
  return {
    status: statusesOf(viewOf(search)),
    gate: splitList(search.gate),
    ecosystem: splitList(search.ecosystem),
    q: search.q,
  };
}

/** Filters that narrow the ledger. */
export const appliedFilterCount = (search: BlockedSearch) =>
  splitList(search.gate).length +
  splitList(search.ecosystem).length +
  (search.q ? 1 : 0);

/** What identifies a result set: any change starts again from the first page. */
export const setSignature = (search: BlockedSearch, limit: number) =>
  JSON.stringify([
    viewOf(search),
    search.gate,
    search.ecosystem,
    search.q,
    limit,
  ]);
