import type { QueryClient } from "@tanstack/react-query";

import { resolvePageSize } from "@/components/pagination";

import { jobsListOptions } from "../../lib/queries/jobs";
import type { Me } from "../../lib/types";
import {
  JOBS_TABLE_ID,
  resolveJobFilters,
  type JobsSearch,
} from "./jobs-state";

/**
 * Starts the first request of the page the URL asks for, from the route, so it runs while the page's code is still
 * loading. It builds the query the page will build (the same filters, cursor and page size), so the page finds it in
 * flight or done and does not ask again; a request the page ends up not making is wasted, never wrong. Not awaited:
 * the page renders its own states.
 */
export function prefetchJobs(
  queryClient: QueryClient,
  me: Me,
  search: JobsSearch,
) {
  if (!me.permissions.includes("org_jobs:read")) return;
  const pageSize = resolvePageSize({
    tableId: JOBS_TABLE_ID,
    personId: me.user_id,
    urlValue: search.limit === undefined ? undefined : String(search.limit),
  });
  void queryClient.prefetchQuery(
    jobsListOptions(
      me.organization.id,
      resolveJobFilters(search),
      search.after,
      pageSize,
    ),
  );
}
