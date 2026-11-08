import { PAGINATION_PARAMS } from "@/components/pagination";

import type { AdvisoriesFilters } from "../../lib/types-advisories";
import { joinList, splitList } from "../activity/activity-state";

/** The severities the API's `min_severity` floor takes, lowest first. */
export const SEVERITIES = [
  "info",
  "low",
  "moderate",
  "high",
  "critical",
] as const;

/** The values the API's `decision` filter takes (`not_evaluated` is a row without a decision). */
export const DECISION_FILTERS = ["allow", "block", "not_evaluated"] as const;

/** The list's table id, under which a person's page size is remembered. */
export const ADVISORIES_TABLE_ID = "security-advisories";

/** The URL's query params: the three server filters, the table-wide `after` and `limit` (PGN-03), and the open drawer. */
export interface AdvisoriesSearch {
  /** A comma list (`npm,pypi`); a single value is the old link and still works. */
  ecosystem?: string;
  min_severity?: (typeof SEVERITIES)[number];
  /** A comma list of DECISION_FILTERS values. */
  decision?: string;
  after?: string;
  /** A number in the URL (`?limit=25`): a string would be written quoted. */
  limit?: number;
  /** The row whose advisories drawer is open, by its id (`ecosystem|name|version`). */
  advisories?: string;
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
    ecosystem: joinList(
      splitList(text(search.ecosystem)).filter((e) =>
        /^[a-z0-9][a-z0-9_-]*$/.test(e),
      ),
    ),
    min_severity: SEVERITIES.find((s) => s === search.min_severity),
    decision: joinList(
      splitList(text(search.decision)).filter((d) =>
        (DECISION_FILTERS as readonly string[]).includes(d),
      ),
    ),
    after: text(search[PAGINATION_PARAMS.cursor]),
    limit: pageSizeParam(search[PAGINATION_PARAMS.pageSize]),
    advisories: text(search.advisories),
  };
}

/** The server-side filters the URL asks for. */
export const advisoryFilters = (s: AdvisoriesSearch): AdvisoriesFilters => ({
  ecosystem: splitList(s.ecosystem),
  min_severity: s.min_severity,
  decision: splitList(s.decision),
});

export const appliedFilterCount = (s: AdvisoriesSearch) =>
  splitList(s.ecosystem).length +
  (s.min_severity ? 1 : 0) +
  splitList(s.decision).length;

/** What identifies a result set: any change starts again from the first page (PGN cursor reset). */
export const setSignature = (s: AdvisoriesSearch, limit: number) =>
  JSON.stringify([s.ecosystem, s.min_severity, s.decision, limit]);
