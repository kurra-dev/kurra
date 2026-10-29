import {
  parseSort,
  text,
  type SortDir,
  type SortKey,
} from "../registry-common/list-state";

export { joinList, splitList, statesOf } from "../registry-common/list-state";
export type { SortDir, SortKey };

/** The URL's params, every one optional: the bare route lists every active mirror by name. */
export interface MirrorsSearch {
  /** Searches name, slug, address, upstream and ecosystem. */
  q?: string;
  /** Comma list of server ecosystem ids. */
  eco?: string;
  /** Comma list of lifecycle states to show; absent means active only. */
  state?: string;
  sort?: SortKey;
  dir?: SortDir;
  /** The mirror open in the drawer (its id). */
  mirror?: string;
  /** A signing key of the mirror being edited (its id) to mark on the Edit page. */
  key?: string;
  /** The mirror open on its Edit page (its id). */
  edit?: string;
  /** The Add dialog is open, on this ecosystem choice. An overlay is search state, not a path: a pathname change closes overlays (OVS-16). */
  new?: string;
}

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateMirrorsSearch(
  search: Record<string, unknown>,
): MirrorsSearch {
  return {
    q: text(search.q),
    eco: text(search.eco),
    state: text(search.state),
    ...parseSort(search),
    mirror: text(search.mirror),
    key: text(search.key),
    edit: text(search.edit),
    new: text(search.new),
  };
}
