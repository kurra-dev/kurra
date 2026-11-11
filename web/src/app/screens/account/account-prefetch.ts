import type { QueryClient } from "@tanstack/react-query";

import { myTokensOptions, mySessionsOptions } from "../../lib/queries/account";
import { myInvitesOptions } from "../../lib/queries/invites";
import { permissionCatalogOptions } from "../../lib/queries/roles";
import type { Me } from "../../lib/types";
import type { AccountSearch } from "./account-state";
import { TOKENS_SELF } from "./token-model";

/**
 * Starts the first requests of the page the URL asks for, from the route, so they run while the page's code is still
 * loading: the invitations, tokens and sessions the sections list, or the permission catalog the create token page
 * needs. The activity feed is left out: its first request depends on the period the page itself holds. It builds the
 * queries the page will build, so the page finds them in flight or done and does not ask again; a request the page
 * ends up not making is wasted, never wrong. Not awaited: the page renders its own states.
 */
export function prefetchAccount(
  queryClient: QueryClient,
  me: Me,
  search: AccountSearch,
) {
  // Personal tokens need a tenant: a session without one reads neither the tokens nor the catalog.
  if (search.form === "token") {
    if (me.tenant && me.permissions.includes(TOKENS_SELF))
      void queryClient.prefetchQuery(permissionCatalogOptions());
    return;
  }
  void queryClient.prefetchQuery(myInvitesOptions());
  if (me.tenant) void queryClient.prefetchQuery(myTokensOptions());
  void queryClient.prefetchQuery(mySessionsOptions());
}
