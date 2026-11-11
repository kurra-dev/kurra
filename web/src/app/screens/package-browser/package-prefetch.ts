import type { QueryClient } from "@tanstack/react-query";

import {
  anyPackagesOptions,
  packagesOptions,
} from "../../lib/queries/packages";
import { parsePackageQuery } from "../../lib/search-query";
import type { TenantMe } from "../../lib/types";
import {
  browserMode,
  seedText,
  type PackageBrowserSelection,
} from "./browser-state";

/**
 * Starts the first request of the page the URL asks for, from the route, so it runs while the page's code is still
 * loading. It builds the query the browser will build on its first render (the same text, mode and filter), so the
 * browser finds it in flight or done and does not ask again; a request the page ends up not making is wasted, never
 * wrong. Not awaited: the page renders its own loading and error states.
 */
export function prefetchPackages(
  queryClient: QueryClient,
  me: TenantMe,
  search: PackageBrowserSelection & { q?: string },
) {
  const query = search.q ?? "";
  const text = seedText(query, search) || query;
  if (browserMode(text, search) === "unselected") {
    void queryClient.prefetchQuery(anyPackagesOptions(me.tenant.id));
    return;
  }
  void queryClient.prefetchInfiniteQuery(
    packagesOptions(me.tenant.id, parsePackageQuery(text)),
  );
}
