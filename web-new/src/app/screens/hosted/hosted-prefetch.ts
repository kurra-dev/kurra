import type { QueryClient } from "@tanstack/react-query";

import { everHostedOptions } from "../../lib/queries/hosted";
import { registriesOptions } from "../../lib/queries/registries";
import type { Me } from "../../lib/types";
import { PERM } from "../registry-common/registry-model";
import { statesOf, type HostedSearch } from "./hosted-state";

/**
 * Starts the first requests of the page the URL asks for, from the route, so they run while the page's code is still
 * loading: the hosted registries in each lifecycle state the URL shows (the active ones on the names tab, which also
 * reads the ever-hosted ledger). It builds the queries the page will build, so the page finds them in flight or done
 * and does not ask again; a request the page ends up not making is wasted, never wrong. Not awaited: the page renders
 * its own states.
 */
export function prefetchHosted(
  queryClient: QueryClient,
  me: Me,
  search: Pick<HostedSearch, "tab" | "state">,
) {
  if (!me.permissions.includes(PERM.read)) return;
  const names = search.tab === "names";
  for (const state of names ? (["active"] as const) : statesOf(search.state))
    void queryClient.prefetchQuery(
      registriesOptions(me.tenant.id, "hosted", state),
    );
  if (names && me.permissions.includes(PERM.admin))
    void queryClient.prefetchQuery(everHostedOptions(me.tenant.id));
}
