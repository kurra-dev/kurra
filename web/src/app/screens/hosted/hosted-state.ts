import {
  parseSort,
  text,
  type SortDir,
  type SortKey,
} from "../registry-common/list-state";

export { joinList, splitList, statesOf } from "../registry-common/list-state";
export type { SortDir, SortKey };

/** The URL's params, every one optional: the bare route lists the active hosted registries by name. */
export interface HostedSearch {
  /** Searches the registries. */
  q?: string;
  /** Registries: comma list of server ecosystem ids. */
  eco?: string;
  /** Searches the previously published names. */
  nq?: string;
  /** Previously published names: comma list of server ecosystem ids. */
  neco?: string;
  /** Registries: comma list of lifecycle states; absent means active only. */
  state?: string;
  sort?: SortKey;
  dir?: SortDir;
  /** The registry open in the drawer (its id). */
  registry?: string;
  /** A signing key of the registry being edited (its id), which the Edit page scrolls to and marks. */
  key?: string;
  /** The registry open on its Edit page (its id). */
  edit?: string;
  /** The Create dialog is open, on this ecosystem choice. */
  new?: string;
}

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateHostedSearch(
  search: Record<string, unknown>,
): HostedSearch {
  return {
    q: text(search.q),
    eco: text(search.eco),
    nq: text(search.nq),
    neco: text(search.neco),
    state: text(search.state),
    ...parseSort(search),
    registry: text(search.registry),
    key: text(search.key),
    edit: text(search.edit),
    new: text(search.new),
  };
}
