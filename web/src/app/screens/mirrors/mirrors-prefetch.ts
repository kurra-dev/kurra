import type { QueryClient } from "@tanstack/react-query";

import { registriesOptions } from "../../lib/queries/registries";
import type { TenantMe } from "../../lib/types";
import { PERM } from "../registry-common/registry-model";
import { statesOf, type MirrorsSearch } from "./mirrors-state";

/**
 * Starts the first requests of the page the URL asks for, from the route, so they run while the page's code is still
 * loading: the mirrors in each lifecycle state the URL shows. It builds the queries the page will build, so the page
 * finds them in flight or done and does not ask again; a request the page ends up not making is wasted, never wrong.
 * Not awaited: the page renders its own states.
 */
export function prefetchMirrors(
  queryClient: QueryClient,
  me: TenantMe,
  search: Pick<MirrorsSearch, "state">,
) {
  if (!me.permissions.includes(PERM.read)) return;
  for (const state of statesOf(search.state))
    void queryClient.prefetchQuery(
      registriesOptions(me.tenant.id, "mirror", state),
    );
}
