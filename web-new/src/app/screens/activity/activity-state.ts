import { useRef } from "react";

import { PAGINATION_PARAMS } from "@/components/pagination";

import type { ActivityFilters, ActivityScope } from "../../lib/types-activity";

/** The relative periods the picker offers, in the URL as `period`. The default (no param) is the last 24 hours. */
export const PERIOD_PRESETS = ["1h", "24h", "7d", "30d"] as const;
export type PeriodPreset = (typeof PERIOD_PRESETS)[number];
export const DEFAULT_PERIOD: PeriodPreset = "24h";

const MINUTE = 60_000;
const PERIOD_SPAN: Record<PeriodPreset, number> = {
  "1h": 60 * MINUTE,
  "24h": 24 * 60 * MINUTE,
  "7d": 7 * 24 * 60 * MINUTE,
  "30d": 30 * 24 * 60 * MINUTE,
};

/** The feed's table id, under which a person's page size is remembered. */
export const ACTIVITY_TABLE_ID = "org-activity";

/** The URL's query params: the four table-wide names of PGN-03 (`after`, `limit`) plus one per filter. */
export interface ActivitySearch extends ActivityFilters {
  /** A rolling period ending now; absent means the last 24 hours. An explicit `from`/`to` wins over it. */
  period?: PeriodPreset;
  after?: string;
  /** A number in the URL (`?limit=25`): a string would be written quoted. */
  limit?: number;
}

const text = (v: unknown) =>
  v === undefined || v === null || v === "" ? undefined : String(v);
const instant = (v: unknown) => {
  const raw = text(v);
  return raw && /^\d{4}-\d{2}-\d{2}/.test(raw) && !Number.isNaN(Date.parse(raw))
    ? raw
    : undefined;
};

const pageSizeParam = (v: unknown) => {
  const n = typeof v === "number" ? v : Number(text(v));
  return Number.isInteger(n) && n > 0 ? n : undefined;
};

/** Route `validateSearch`: unknown or malformed values are dropped, never thrown on (a stale link still opens). */
export function validateActivitySearch(
  search: Record<string, unknown>,
): ActivitySearch {
  return {
    tenant: text(search.tenant),
    actor: text(search.actor),
    action: text(search.action),
    from: instant(search.from),
    to: instant(search.to),
    period: PERIOD_PRESETS.find((p) => p === search.period),
    after: text(search[PAGINATION_PARAMS.cursor]),
    limit: pageSizeParam(search[PAGINATION_PARAMS.pageSize]),
  };
}

/** The period a URL asks for: a relative preset (the default when the URL says nothing) or an explicit range. */
export type PeriodState =
  | { kind: "preset"; id: PeriodPreset }
  | { kind: "range"; from?: string; to?: string };

export function periodOf(
  search: ActivityFilters & { period?: PeriodPreset },
): PeriodState {
  if (search.from || search.to)
    return { kind: "range", from: search.from, to: search.to };
  return { kind: "preset", id: search.period ?? DEFAULT_PERIOD };
}

export const isDefaultPeriod = (p: PeriodState) =>
  p.kind === "preset" && p.id === DEFAULT_PERIOD;

const floorMinute = (ms: number) => Math.floor(ms / MINUTE) * MINUTE;

/**
 * The period as instants, against a fixed `anchorMs` ("now" when the result set began), so a page and the next
 * one see the same window and nothing drifts until a new set starts. A relative period has no upper bound in
 * the request (`to` is open) but the picker shows it ending at the anchor.
 */
export function periodBounds(
  p: PeriodState,
  anchorMs: number,
): { from?: string; to?: string; shownTo?: string } {
  if (p.kind === "range") return { from: p.from, to: p.to, shownTo: p.to };
  const end = floorMinute(anchorMs);
  return {
    from: new Date(end - PERIOD_SPAN[p.id]).toISOString(),
    shownTo: new Date(end).toISOString(),
  };
}

/** A comma list in the URL (`tenant=t1,t2`); a single value is the old single-value link and still works. */
export const splitList = (v: string | undefined): string[] =>
  v ? [...new Set(v.split(",").filter(Boolean))] : [];
export const joinList = (list: readonly string[]): string | undefined =>
  list.length > 0 ? list.join(",") : undefined;

export function resolveFilters(
  search: ActivitySearch,
  anchorMs: number,
): ActivityScope {
  const { from, to } = periodBounds(periodOf(search), anchorMs);
  return {
    tenant: splitList(search.tenant),
    actor: splitList(search.actor),
    action: splitList(search.action),
    from,
    to,
  };
}

/** One count per active control; the period counts once, and only when it is not the default. */
export function appliedFilterCount(search: ActivitySearch): number {
  return (
    splitList(search.tenant).length +
    splitList(search.actor).length +
    splitList(search.action).length +
    (isDefaultPeriod(periodOf(search)) ? 0 : 1)
  );
}

/** What identifies a result set: any change starts again from the first page (PGN cursor reset). */
export const setSignature = (search: ActivitySearch, limit: number) =>
  JSON.stringify([
    search.tenant,
    search.actor,
    search.action,
    search.period ?? null,
    search.from,
    search.to,
    limit,
  ]);

interface Trail {
  sig: string;
  /** Cursors of the pages visited, first page (null) first. */
  pages: (string | null)[];
  /** Whether pages[0] is the true first page, so an absolute range can be shown. */
  base: boolean;
}

export interface PageTrail {
  /** The cursor to return to, or null when there is no previous page. */
  previous: { cursor: string | null } | null;
  /** 1-based position of the first row on this page; undefined when the trail does not start at the first page. */
  firstRow: number | undefined;
  /** Record the move to `next` before navigating. */
  advance: (next: string) => void;
}

/**
 * The server cursor only moves forward, so Previous needs the cursors already visited. They are remembered
 * here (per result set), and the URL still carries only the current `after`. A page reached without our
 * trail (a shared link, Back past a reload) has no history: Previous then returns to the first page.
 */
export function usePageTrail(
  after: string | undefined,
  sig: string,
  limit: number,
): PageTrail {
  const cur = after ?? null;
  const ref = useRef<Trail>({ sig, pages: [cur], base: cur === null });
  if (ref.current.sig !== sig) {
    ref.current = { sig, pages: [cur], base: cur === null };
  } else if (!ref.current.pages.includes(cur)) {
    ref.current = { sig, pages: [cur], base: cur === null };
  }
  const trail = ref.current;
  const index = trail.pages.indexOf(cur);
  return {
    previous:
      index > 0
        ? { cursor: trail.pages[index - 1] ?? null }
        : cur !== null
          ? { cursor: null }
          : null,
    firstRow: trail.base ? index * limit + 1 : undefined,
    advance: (next) => {
      ref.current = {
        ...trail,
        pages: [...trail.pages.slice(0, index + 1), next],
      };
    },
  };
}
