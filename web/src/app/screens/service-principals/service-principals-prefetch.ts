import type { QueryClient } from "@tanstack/react-query";

import {
  servicePrincipalOptions,
  servicePrincipalsOptions,
} from "../../lib/queries/service-principals";
import type { TenantMe } from "../../lib/types";
import { SP_READ } from "./service-principals-model";
import type { ServicePrincipalsSearch } from "./service-principals-state";

/**
 * Starts the first request of the page the URL asks for, from the route, so it runs while the page's code is still
 * loading: the list, or the one principal the URL opens in place of it. It builds the query the page will build, so
 * the page finds it in flight or done and does not ask again; a request the page ends up not making is wasted,
 * never wrong. Not awaited: the page renders its own states.
 */
export function prefetchServicePrincipals(
  queryClient: QueryClient,
  me: TenantMe,
  search: Pick<ServicePrincipalsSearch, "principal">,
) {
  if (!me.permissions.includes(SP_READ)) return;
  if (search.principal) {
    void queryClient.prefetchQuery(
      servicePrincipalOptions(me.tenant.id, search.principal),
    );
    return;
  }
  void queryClient.prefetchInfiniteQuery(
    servicePrincipalsOptions(me.tenant.id),
  );
}
