import type { QueryClient } from "@tanstack/react-query";

import { credentialsLedgerOptions } from "../../lib/queries/registries";
import type { TenantMe } from "../../lib/types";
import { PERM } from "../registry-common/registry-model";

/**
 * Starts the first request of the page, from the route, so it runs while the page's code is still loading: the
 * first, unfiltered page of the credentials ledger, which every URL starts from. It builds the query the page will
 * build, so the page finds it in flight or done and does not ask again; a request the page ends up not making is
 * wasted, never wrong. Not awaited: the page renders its own states.
 */
export function prefetchCredentials(queryClient: QueryClient, me: TenantMe) {
  if (!me.permissions.includes(PERM.credentials)) return;
  void queryClient.prefetchInfiniteQuery(
    credentialsLedgerOptions(me.tenant.id),
  );
}
