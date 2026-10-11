import type { QueryClient } from "@tanstack/react-query";

import { resolvePageSize } from "@/components/pagination";

import { orgActivityOptions } from "../../lib/queries/activity";
import type { Me } from "../../lib/types";
import {
  ACTIVITY_TABLE_ID,
  resolveFilters,
  type ActivitySearch,
} from "./activity-state";

/**
 * Starts the first request of the page the URL asks for, from the route, so it runs while the page's code is still
 * loading. It builds the query the page will build (the same filters, cursor and page size), so the page finds it in
 * flight or done and does not ask again; a request the page ends up not making is wasted, never wrong. A relative
 * period is anchored to the minute the request starts in, as the page anchors its own. Not awaited: the page renders
 * its own states.
 */
export function prefetchActivity(
  queryClient: QueryClient,
  me: Me,
  search: ActivitySearch,
) {
  if (!me.permissions.includes("org_audit:read")) return;
  const pageSize = resolvePageSize({
    tableId: ACTIVITY_TABLE_ID,
    personId: me.user_id,
    urlValue: search.limit === undefined ? undefined : String(search.limit),
  });
  void queryClient.prefetchQuery(
    orgActivityOptions(
      me.organization.id,
      resolveFilters(search, Date.now()),
      search.after,
      pageSize,
    ),
  );
}
