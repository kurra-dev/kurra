import { createFileRoute } from "@tanstack/react-router";

import { requirePermission } from "../lib/guards";
import {
  BlockedPackages,
  validateBlockedSearch,
} from "../screens/blocked-packages";

// status, gate, decision and ecosystem are the list's filters (comma lists; no status means active only), `q` is the
// name search, `after` and `limit` are the cursor and page size under the names every table uses, and `entry` (an id)
// opens that entry's drawer. All optional: the bare route is the first page of active blocks.
export const Route = createFileRoute("/_authenticated/compliance/blocked")({
  beforeLoad: ({ context }) =>
    requirePermission(context.me, "governance:read", "compliance.blocked"),
  validateSearch: validateBlockedSearch,
  component: RouteComponent,
});

// A thin wrapper handing plain props to BlockedPackages. Every change pushes a history entry (the search text
// replaces), so Back undoes a filter, a page or closes the drawer.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <BlockedPackages
      search={search}
      onSearchChange={(patch, options) =>
        navigate({
          search: (prev) => ({ ...prev, ...patch }),
          replace: options?.replace,
        })
      }
    />
  );
}
