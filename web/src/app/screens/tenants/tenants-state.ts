import { text } from "../registry-common/list-state";

export type SortKey = "name" | "slug" | "members" | "registries" | "created";
export type SortDir = "asc" | "desc";
const SORT_KEYS: readonly SortKey[] = [
  "name",
  "slug",
  "members",
  "registries",
  "created",
];

/** The permission that reads the organization's tenants. */
export const PERM_READ = "org_tenants:read";

/** The URL's params, every one optional: the bare route lists every tenant by name. */
export interface TenantsSearch {
  /** Searches name and slug. */
  q?: string;
  sort?: SortKey;
  dir?: SortDir;
  /** The tenant open in the inspector (its id). */
  tenant?: string;
  /** The Add dialog is open. Overlays are search state, not paths: a pathname change closes them. */
  new?: string;
  /** The tenant open in the Rename dialog. */
  rename?: string;
  /** The tenant open in the Give access dialog. */
  grant?: string;
  /** The removed tenant open in the Restore dialog. */
  restore?: string;
  /** The removed tenant open in the Purge dialog. */
  purge?: string;
  /** "show": removed tenants are listed too. A word, not a flag: the router would parse `1` as a number. */
  removed?: "show";
}

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateTenantsSearch(
  search: Record<string, unknown>,
): TenantsSearch {
  const sort = SORT_KEYS.find((k) => k === search.sort);
  return {
    q: text(search.q),
    sort,
    dir:
      sort && (search.dir === "asc" || search.dir === "desc")
        ? search.dir
        : undefined,
    tenant: text(search.tenant),
    new: text(search.new),
    rename: text(search.rename),
    grant: text(search.grant),
    restore: text(search.restore),
    purge: text(search.purge),
    removed: search.removed === "show" ? "show" : undefined,
  };
}
