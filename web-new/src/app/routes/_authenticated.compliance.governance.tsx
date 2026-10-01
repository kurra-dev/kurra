import { createFileRoute } from "@tanstack/react-router";

import { Governance, validateGovernanceSearch } from "../screens/governance";

// decision (absent = Isolated), q, eco, by, sort and dir are all optional: the bare route is the Isolated queue.
export const Route = createFileRoute("/_authenticated/compliance/governance")({
  validateSearch: validateGovernanceSearch,
  component: RouteComponent,
});

// A thin wrapper handing plain props to Governance. A lens or filter change pushes a history entry (Back undoes it);
// typing in the search box replaces it.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <Governance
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
