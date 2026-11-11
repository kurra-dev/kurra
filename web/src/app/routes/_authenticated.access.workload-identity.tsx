import { createFileRoute } from "@tanstack/react-router";

import { requireTenant } from "../lib/guards";
import {
  WorkloadIdentityPage,
  validateWorkloadIdentitySearch,
} from "../screens/workload-identity";

// Every overlay (inspector, add and edit form, delete confirmation) and filter is a search param of this one path, so
// opening one pushes a history entry and closing it replaces the entry. Gating mirrors the nav entry: the
// workload_identity entitlement, plus workload_identity:read checked by the page and the API.
export const Route = createFileRoute(
  "/_authenticated/access/workload-identity",
)({
  validateSearch: validateWorkloadIdentitySearch,
  beforeLoad: ({ context }) => ({ me: requireTenant(context.me) }),
  component: RouteComponent,
});

function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <WorkloadIdentityPage
      search={search}
      onSearchChange={(patch, options) =>
        void navigate({
          search: (prev) => ({ ...prev, ...patch }),
          replace: options?.replace,
        })
      }
    />
  );
}
