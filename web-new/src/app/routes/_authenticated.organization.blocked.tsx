import { createFileRoute } from "@tanstack/react-router";

import { requirePermission } from "../lib/guards";
import {
  OrgBlockedPackages,
  validateOrgBlockedSearch,
} from "../screens/org-blocked-packages";

// The tenant list's filters (status, gate, decision, ecosystem, q, after, limit, entry) plus `tenant`, a comma list of
// the organization's tenant ids. All optional: the bare route is the first page of active blocks in every tenant.
export const Route = createFileRoute("/_authenticated/organization/blocked")({
  beforeLoad: ({ context }) =>
    requirePermission(context.me, "org_security:read", "organization.blocked"),
  validateSearch: validateOrgBlockedSearch,
  component: RouteComponent,
});

// A thin wrapper handing plain props to OrgBlockedPackages. Every change pushes a history entry (the search text
// replaces), so Back undoes a filter, a page or closes the drawer.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <OrgBlockedPackages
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
