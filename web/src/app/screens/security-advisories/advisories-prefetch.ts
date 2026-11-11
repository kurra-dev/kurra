import type { QueryClient } from "@tanstack/react-query";

import { resolvePageSize } from "@/components/pagination";

import { advisoriesOptions } from "../../lib/queries/advisories";
import type { TenantMe } from "../../lib/types";
import {
  ADVISORIES_TABLE_ID,
  advisoryFilters,
  type AdvisoriesSearch,
} from "./advisories-state";

/**
 * Starts the first request of the page the URL asks for, from the route, so it runs while the page's code is still
 * loading. It builds the query the page will build (the same filters, cursor and page size), so the page finds it in
 * flight or done and does not ask again; a request the page ends up not making is wasted, never wrong. Not awaited:
 * the page renders its own states.
 */
export function prefetchAdvisories(
  queryClient: QueryClient,
  me: TenantMe,
  search: AdvisoriesSearch,
) {
  if (!me.permissions.includes("governance:read")) return;
  const pageSize = resolvePageSize({
    tableId: ADVISORIES_TABLE_ID,
    personId: me.user_id,
    urlValue: search.limit === undefined ? undefined : String(search.limit),
  });
  void queryClient.prefetchQuery(
    advisoriesOptions(
      me.tenant.id,
      advisoryFilters(search),
      search.after,
      pageSize,
    ),
  );
}
