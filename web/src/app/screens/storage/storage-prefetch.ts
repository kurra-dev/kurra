import type { QueryClient } from "@tanstack/react-query";

import { tenantBucketOptions } from "../../lib/queries/storage";
import type { TenantMe } from "../../lib/types";

/**
 * Starts the first request of the page, from the route, so it runs while the page's code is still loading: the
 * tenant's storage. It builds the query the page will build, so the page finds it in flight or done and does not ask
 * again; a request the page ends up not making is wasted, never wrong. Not awaited: the page renders its own states.
 */
export function prefetchStorage(queryClient: QueryClient, me: TenantMe) {
  if (!me.permissions.includes("bucket:read")) return;
  void queryClient.prefetchQuery(tenantBucketOptions(me.tenant.id));
}
