import { PAGINATION_PARAMS } from "@/components/pagination";

import { JOB_STATES, type JobFilters } from "../../lib/types-jobs";

/** The list's table id, under which a person's page size is remembered. */
export const JOBS_TABLE_ID = "org-jobs";

/** The URL's params. Filters are comma lists; `job` is the open drawer's job id. */
export interface JobsSearch {
  queue?: string;
  state?: string;
  kind?: string;
  after?: string;
  /** A number in the URL (`?limit=25`): a string would be written quoted. */
  limit?: number;
  job?: string;
}

const text = (v: unknown) =>
  v === undefined || v === null || v === "" ? undefined : String(v);

/** A filter as an array or a comma string, normalised to a comma string. */
const list = (v: unknown): string | undefined => {
  const items = Array.isArray(v) ? v.map(String) : text(v)?.split(",");
  const clean = [
    ...new Set((items ?? []).map((x) => x.trim()).filter(Boolean)),
  ];
  return clean.length > 0 ? clean.join(",") : undefined;
};

const pageSizeParam = (v: unknown) => {
  const n = typeof v === "number" ? v : Number(text(v));
  return Number.isInteger(n) && n > 0 ? n : undefined;
};

/** Route `validateSearch`: malformed values are dropped, never thrown on (a stale link still opens). */
export function validateJobsSearch(
  search: Record<string, unknown>,
): JobsSearch {
  const states = list(search.state)
    ?.split(",")
    .filter((s) => (JOB_STATES as readonly string[]).includes(s));
  return {
    queue: list(search.queue),
    state: states && states.length > 0 ? states.join(",") : undefined,
    kind: list(search.kind),
    after: text(search[PAGINATION_PARAMS.cursor]),
    limit: pageSizeParam(search[PAGINATION_PARAMS.pageSize]),
    job: text(search.job),
  };
}

export const splitList = (v: string | undefined): string[] =>
  v ? [...new Set(v.split(",").filter(Boolean))] : [];
export const joinList = (v: readonly string[]): string | undefined =>
  v.length > 0 ? v.join(",") : undefined;

export function resolveJobFilters(search: JobsSearch): JobFilters {
  return {
    queue: splitList(search.queue),
    state: splitList(search.state),
    kind: splitList(search.kind),
  };
}

export const appliedFilterCount = (search: JobsSearch) =>
  splitList(search.queue).length +
  splitList(search.state).length +
  splitList(search.kind).length;

/** What identifies a result set: any change starts again from the first page. */
export const setSignature = (search: JobsSearch, limit: number) =>
  JSON.stringify([search.queue, search.state, search.kind, limit]);
