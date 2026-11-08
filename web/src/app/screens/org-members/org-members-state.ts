import { text } from "../registry-common/list-state";

/** The URL's params. Overlays are search state, not paths: a pathname change closes every open overlay. */
export interface OrgMembersSearch {
  /** Search text: a person's email, role or tenant. */
  q?: string;
  /** The Grant role dialog is open. */
  grant?: true;
  /** The person whose organization role is being changed (a user id). */
  edit?: string;
}

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateOrgMembersSearch(
  search: Record<string, unknown>,
): OrgMembersSearch {
  const grant =
    search.grant === true || search.grant === "1" || search.grant === 1;
  return {
    ...(text(search.q) ? { q: text(search.q) } : {}),
    ...(grant ? { grant: true as const } : {}),
    ...(text(search.edit) ? { edit: text(search.edit) } : {}),
  };
}
