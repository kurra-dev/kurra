import type { OrgBlockedFilters } from "../../lib/queries/org-blocked-artifacts";
import {
  appliedFilterCount,
  items,
  joinList,
  resolveBlockedFilters,
  setSignature,
  splitList,
  validateBlockedSearch,
  type BlockedSearch,
} from "../blocked-packages";

/** The tenant list's URL params plus `tenant` (tenant ids, a comma list). `entry` is the open drawer's id. */
export interface OrgBlockedSearch extends BlockedSearch {
  tenant?: string;
}

/** Route `validateSearch`: malformed values are dropped, never thrown on (a stale link still opens). */
export function validateOrgBlockedSearch(
  search: Record<string, unknown>,
): OrgBlockedSearch {
  return {
    ...validateBlockedSearch(search),
    tenant: joinList(items(search.tenant).filter((id) => /^[\w-]+$/.test(id))),
  };
}

export function resolveOrgBlockedFilters(
  search: OrgBlockedSearch,
): OrgBlockedFilters {
  return { ...resolveBlockedFilters(search), tenant: splitList(search.tenant) };
}

/** Filters beyond the default view (active only); each tenant counts. */
export const orgAppliedFilterCount = (search: OrgBlockedSearch) =>
  appliedFilterCount(search) + splitList(search.tenant).length;

/** What identifies a result set: any change starts again from the first page. */
export const orgSetSignature = (search: OrgBlockedSearch, limit: number) =>
  `${setSignature(search, limit)}|${search.tenant ?? ""}`;
