import { createFileRoute } from "@tanstack/react-router";

import { Jobs, prefetchJobs, validateJobsSearch } from "../screens/jobs";

// queue, state and kind are the list's filters (comma lists); `after` and `limit` are the cursor and page size under
// the names every table uses; `job` (an id) opens that job's drawer. All optional: the bare route is the unfiltered
// first page. No route guard: without org_jobs:read the page shows its own no-access state.
export const Route = createFileRoute("/_authenticated/organization/jobs")({
  validateSearch: validateJobsSearch,
  // Opening a job's drawer changes `job` only, and must not start the list again.
  loaderDeps: ({ search: { queue, state, kind, after, limit } }) => ({
    queue,
    state,
    kind,
    after,
    limit,
  }),
  loader: ({ context, deps }) =>
    prefetchJobs(context.queryClient, context.me, deps),
  component: RouteComponent,
});

// A thin wrapper handing plain props to Jobs. Every change pushes a history entry, so Back undoes a filter, a page or
// closes the drawer.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <Jobs
      search={search}
      onSearchChange={(patch) =>
        navigate({ search: (prev) => ({ ...prev, ...patch }) })
      }
    />
  );
}
