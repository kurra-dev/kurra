import type { QueryClient } from "@tanstack/react-query";

import { orgTenantsLedgerOptions } from "../../lib/queries/org-tenants";
import type { Me } from "../../lib/types";
import { PERM_READ, type TenantsSearch } from "./tenants-state";

/**
 * Starts the first request of the page the URL asks for, from the route, so it runs while the page's code is still
 * loading. It builds the queries the page will build (the live tenants, and the removed ones too when the URL shows
 * them), so the page finds them in flight or done and does not ask again; a request the page ends up not making is
 * wasted, never wrong. Not awaited: the page renders its own states.
 */
export function prefetchTenants(
  queryClient: QueryClient,
  me: Me,
  search: Pick<TenantsSearch, "removed">,
) {
  if (!me.permissions.includes(PERM_READ)) return;
  const orgId = me.organization.id;
  void queryClient.prefetchQuery(orgTenantsLedgerOptions(orgId));
  if (search.removed === "show")
    void queryClient.prefetchQuery(orgTenantsLedgerOptions(orgId, true));
}
