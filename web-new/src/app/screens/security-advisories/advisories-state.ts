import { PAGINATION_PARAMS } from "@/components/pagination";

/** The severities the API's `min_severity` floor takes, lowest first. */
export const SEVERITIES = [
  "info",
  "low",
  "moderate",
  "high",
  "critical",
] as const;

/** The values the API's `decision` filter takes (`not_evaluated` is a row without a decision). */
export const DECISION_FILTERS = [
  "allow",
  "quarantine",
  "block",
  "not_evaluated",
] as const;

/** The URL's query params: the three server filters plus the table-wide `after` and `limit` (PGN-03). */
export interface AdvisoriesSearch {
  ecosystem?: string;
  min_severity?: (typeof SEVERITIES)[number];
  decision?: (typeof DECISION_FILTERS)[number];
  after?: string;
  /** A number in the URL (`?limit=25`): a string would be written quoted. */
  limit?: number;
}

const text = (v: unknown) =>
  v === undefined || v === null || v === "" ? undefined : String(v);

const pageSizeParam = (v: unknown) => {
  const n = typeof v === "number" ? v : Number(text(v));
  return Number.isInteger(n) && n > 0 ? n : undefined;
};

/** Route `validateSearch`: unknown or malformed values are dropped, never thrown on (a stale link still opens). */
export function validateAdvisoriesSearch(
  search: Record<string, unknown>,
): AdvisoriesSearch {
  return {
    ecosystem: text(search.ecosystem),
    min_severity: SEVERITIES.find((s) => s === search.min_severity),
    decision: DECISION_FILTERS.find((d) => d === search.decision),
    after: text(search[PAGINATION_PARAMS.cursor]),
    limit: pageSizeParam(search[PAGINATION_PARAMS.pageSize]),
  };
}

export const appliedFilterCount = (s: AdvisoriesSearch) =>
  (s.ecosystem ? 1 : 0) + (s.min_severity ? 1 : 0) + (s.decision ? 1 : 0);

/** What identifies a result set: any change starts again from the first page (PGN cursor reset). */
export const setSignature = (s: AdvisoriesSearch, limit: number) =>
  JSON.stringify([s.ecosystem, s.min_severity, s.decision, limit]);
