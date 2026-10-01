/** The URL's params, every one optional: the bare route lists every upstream by name. */
export type SortKey = "name" | "ecosystem" | "created";
export type SortDir = "asc" | "desc";

export interface UpstreamsSearch {
  /** Searches name, address (hostname or slug) and upstream target. */
  q?: string;
  /** Comma list of server ecosystem ids. */
  eco?: string;
  sort?: SortKey;
  dir?: SortDir;
  /** The upstream open in the drawer (its id). */
  upstream?: string;
  /** The Add dialog is open, on this ecosystem. An overlay is search state, not a path: a pathname change closes overlays (OVS-16). */
  new?: string;
}

const text = (v: unknown) =>
  v === undefined || v === null || v === "" ? undefined : String(v);

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateUpstreamsSearch(
  search: Record<string, unknown>,
): UpstreamsSearch {
  const sort =
    search.sort === "name" ||
    search.sort === "ecosystem" ||
    search.sort === "created"
      ? search.sort
      : undefined;
  return {
    q: text(search.q),
    eco: text(search.eco),
    sort,
    dir:
      sort && (search.dir === "asc" || search.dir === "desc")
        ? search.dir
        : undefined,
    upstream: text(search.upstream),
    new: text(search.new),
  };
}

export const splitList = (v: string | undefined): string[] =>
  v ? [...new Set(v.split(",").filter(Boolean))] : [];
export const joinList = (v: readonly string[]): string | undefined =>
  v.length > 0 ? v.join(",") : undefined;
