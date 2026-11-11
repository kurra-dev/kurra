import type { QueryClient } from "@tanstack/react-query";

import { membersOptions } from "../../lib/queries/members";
import type { TenantMe } from "../../lib/types";
import { membersQuery } from "./members-model";
import type { MembersSearch } from "./members-state";

/**
 * Starts the first request of the page the URL asks for, from the route, so it runs while the page's code is still
 * loading. It builds the query the page will build (the same filters and sort), so the page finds it in flight or
 * done and does not ask again; a request the page ends up not making is wasted, never wrong. Not awaited: the page
 * renders its own states.
 */
export function prefetchMembers(
  queryClient: QueryClient,
  me: TenantMe,
  search: MembersSearch,
) {
  if (!me.permissions.includes("users:read")) return;
  void queryClient.prefetchInfiniteQuery(
    membersOptions(me.tenant.id, membersQuery(search)),
  );
}
