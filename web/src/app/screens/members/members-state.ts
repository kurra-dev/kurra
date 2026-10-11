import { joinList, splitList, text } from "../registry-common/list-state";

export { joinList, splitList };

export type SortKey =
  | "member"
  | "role"
  | "status"
  | "signin"
  | "active"
  | "added"
  | "sessions"
  | "tokens";
export type SortDir = "asc" | "desc";
const SORT_KEYS: readonly SortKey[] = [
  "member",
  "role",
  "status",
  "signin",
  "active",
  "added",
  "sessions",
  "tokens",
];

export type AddMode = "github" | "email";

/** The URL's params, every one optional: the bare route lists every member by email. */
export interface MembersSearch {
  /** Searches email and role name. */
  q?: string;
  /** Comma list of role names. */
  role?: string;
  /** Comma list of `recent`, `stale` and `never`. */
  activity?: string;
  sort?: SortKey;
  dir?: SortDir;
  /** The member open in the drawer (a user id). */
  member?: string;
  /** The member whose role is being changed (a user id). */
  edit?: string;
  /** The Add dialog is open, on this tab. Overlays are search state, not paths: a pathname change closes them. */
  new?: AddMode;
}

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateMembersSearch(
  search: Record<string, unknown>,
): MembersSearch {
  const sort = SORT_KEYS.find((k) => k === search.sort);
  return {
    q: text(search.q),
    role: text(search.role),
    activity: text(search.activity),
    sort,
    dir:
      sort && (search.dir === "asc" || search.dir === "desc")
        ? search.dir
        : undefined,
    member: text(search.member),
    edit: text(search.edit),
    new:
      search.new === "email"
        ? "email"
        : search.new === "github" || search.new === "add"
          ? "github"
          : undefined,
  };
}
