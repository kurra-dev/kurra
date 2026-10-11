import { createFileRoute } from "@tanstack/react-router";

import {
  Activity,
  prefetchActivity,
  validateActivitySearch,
} from "../screens/activity";

// tenant/actor/action/from/to are the feed's server-side filters; `after` and `limit` are the cursor and page
// size under the names every table uses (PGN-03). All are optional: the bare route is the unfiltered first page.
export const Route = createFileRoute("/_authenticated/organization/activity")({
  validateSearch: validateActivitySearch,
  loaderDeps: ({ search }) => search,
  loader: ({ context, deps }) =>
    prefetchActivity(context.queryClient, context.me, deps),
  component: RouteComponent,
});

// A thin wrapper handing plain props to Activity. Every change pushes a history entry, so Back returns to the
// previous filters or page.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <Activity
      search={search}
      onSearchChange={(patch) =>
        navigate({ search: (prev) => ({ ...prev, ...patch }) })
      }
    />
  );
}
