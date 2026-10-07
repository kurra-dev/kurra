import { PAGINATION_PARAMS } from "@/components/pagination";

import {
  BLOCK_DECISIONS,
  BLOCK_GATES,
  BLOCK_STATUSES,
  type BlockedFilters,
} from "../../lib/types-blocked";

/** The URL's params. Filters are comma lists; `entry` is the open drawer's id. */
export interface BlockedSearch {
  /** Absent means the default, active only. */
  status?: string;
  gate?: string;
  decision?: string;
  ecosystem?: string;
  q?: string;
  after?: string;
  /** A number in the URL (`?limit=25`): a string would be written quoted. */
  limit?: number;
  entry?: string;
}

export const DEFAULT_STATUS = ["active"] as const;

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
  return {
    status: known(search.status, BLOCK_STATUSES),
    gate: known(search.gate, BLOCK_GATES),
    decision: known(search.decision, BLOCK_DECISIONS),
    ecosystem: joinList(
      items(search.ecosystem).filter((e) => /^[a-z0-9][a-z0-9_-]*$/.test(e)),
    ),
    q: text(search.q),
    after: text(search[PAGINATION_PARAMS.cursor]),
    limit: pageSizeParam(search[PAGINATION_PARAMS.pageSize]),
    entry: text(search.entry),
  };
}

/** The statuses to ask for: what the URL says, else active only. */
export const statusList = (search: BlockedSearch): string[] => {
  const chosen = splitList(search.status);
  return chosen.length > 0 ? chosen : [...DEFAULT_STATUS];
};

export function resolveBlockedFilters(search: BlockedSearch): BlockedFilters {
  return {
    status: statusList(search),
    gate: splitList(search.gate),
    decision: splitList(search.decision),
    ecosystem: splitList(search.ecosystem),
    q: search.q,
  };
}

/** True when the status is anything but the default (active only). */
export const statusIsCustom = (search: BlockedSearch): boolean => {
  const s = statusList(search);
  return !(s.length === 1 && s[0] === DEFAULT_STATUS[0]);
};

/** Filters beyond the default view; the default status is not counted. */
export const appliedFilterCount = (search: BlockedSearch) =>
  (statusIsCustom(search) ? statusList(search).length : 0) +
  splitList(search.gate).length +
  splitList(search.decision).length +
  splitList(search.ecosystem).length +
  (search.q ? 1 : 0);

/** What identifies a result set: any change starts again from the first page. */
export const setSignature = (search: BlockedSearch, limit: number) =>
  JSON.stringify([
    statusList(search),
    search.gate,
    search.decision,
    search.ecosystem,
    search.q,
    limit,
  ]);
