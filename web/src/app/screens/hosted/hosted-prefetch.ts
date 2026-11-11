import type { QueryClient } from "@tanstack/react-query";

import { everHostedOptions } from "../../lib/queries/hosted";
import { registriesOptions } from "../../lib/queries/registries";
import type { TenantMe } from "../../lib/types";
import { PERM } from "../registry-common/registry-model";
import { statesOf, type HostedSearch } from "./hosted-state";

/**
 * Starts the first requests of the page the URL asks for, from the route, so they run while the page's code is still
 * loading: the hosted registries in each lifecycle state the URL shows, and the ever-hosted ledger for those who may
 * read it. It builds the queries the page will build, so the page finds them in flight or done
 * and does not ask again; a request the page ends up not making is wasted, never wrong. Not awaited: the page renders
 * its own states.
 */
export function prefetchHosted(
  queryClient: QueryClient,
  me: TenantMe,
  search: Pick<HostedSearch, "state">,
) {
  if (!me.permissions.includes(PERM.read)) return;
  for (const state of statesOf(search.state))
    void queryClient.prefetchQuery(
      registriesOptions(me.tenant.id, "hosted", state),
    );
  if (me.permissions.includes(PERM.admin))
    void queryClient.prefetchQuery(everHostedOptions(me.tenant.id));
}
