import { joinList, splitList, text } from "../registry-common/list-state";

export { joinList, splitList };

export type SortKey =
  | "name"
  | "scheme"
  | "username"
  | "used"
  | "ratelimit"
  | "created"
  | "updated"
  | "rotated"
  | "lastused";
export type SortDir = "asc" | "desc";
const SORT_KEYS: readonly SortKey[] = [
  "name",
  "scheme",
  "username",
  "used",
  "ratelimit",
  "created",
  "updated",
  "rotated",
  "lastused",
];

/** The URL's params, every one optional: the bare route lists every credential by name. */
export interface CredentialsSearch {
  /** Searches name, description, username, scheme and the names of the mirrors using it. */
  q?: string;
  /** Comma list of schemes (basic, bearer, raw). */
  scheme?: string;
  /** Comma list of `used` and `unused`. */
  use?: string;
  sort?: SortKey;
  dir?: SortDir;
  /** The credential open in the drawer (its id). */
  credential?: string;
  /** The credential open in the Edit dialog. */
  edit?: string;
  /** The credential whose secret is being rotated. */
  rotate?: string;
  /** The Add dialog is open. Overlays are search state, not paths: a pathname change closes them (OVS-16). */
  new?: string;
}

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateCredentialsSearch(
  search: Record<string, unknown>,
): CredentialsSearch {
  const sort = SORT_KEYS.find((k) => k === search.sort);
  return {
    q: text(search.q),
    scheme: text(search.scheme),
    use: text(search.use),
    sort,
    dir:
      sort && (search.dir === "asc" || search.dir === "desc")
        ? search.dir
        : undefined,
    credential: text(search.credential),
    edit: text(search.edit),
    rotate: text(search.rotate),
    new: text(search.new),
  };
}
