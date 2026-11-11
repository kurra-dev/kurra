import type { QueryClient } from "@tanstack/react-query";

import { resolvePageSize } from "@/components/pagination";

import { blockedListOptions } from "../../lib/queries/blocked-artifacts";
import type { TenantMe } from "../../lib/types";
import {
  LEDGER_TABLE_ID,
  isLedgerView,
  resolveBlockedFilters,
  viewOf,
  type BlockedSearch,
} from "./blocked-state";

/**
 * Starts the first request of the page the URL asks for, from the route, so it runs while the page's code is still
 * loading. It builds the query the ledger view will build, so the view finds it in flight or done and does not ask
 * again; a request the view ends up not making is wasted, never wrong. Not awaited: the page renders its own states.
 */
export function prefetchBlocked(
  queryClient: QueryClient,
  me: TenantMe,
  search: BlockedSearch,
) {
  if (!isLedgerView(viewOf(search))) return;
  if (!me.permissions.includes("governance:read")) return;
  const pageSize = resolvePageSize({
    tableId: LEDGER_TABLE_ID,
    personId: me.user_id,
    urlValue: search.limit === undefined ? undefined : String(search.limit),
  });
  void queryClient.prefetchQuery(
    blockedListOptions(
      me.tenant.id,
      resolveBlockedFilters(search),
      search.after,
      pageSize,
    ),
  );
}
