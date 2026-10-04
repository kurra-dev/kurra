import { createFileRoute, useNavigate } from "@tanstack/react-router";

import { Hosted, validateHostedSearch } from "../screens/hosted";

// tab (`names` is the ever-hosted ledger), q, eco, state, sort and dir are the lists'. `registry` (an id) opens that registry's
// drawer, `edit` (an id) its Edit dialog and `new` (an ecosystem) the Create dialog: all search state on this one path, because
// a pathname change closes every open overlay (OVS-16).
export const Route = createFileRoute("/_authenticated/registry/hosted")({
  validateSearch: validateHostedSearch,
  component: RouteComponent,
});

// A thin wrapper handing plain props to Hosted. Tabs, filters, opening a registry or a dialog push a history entry (Back undoes
// it); typing in the search box and closing an overlay replace it.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  return (
    <Hosted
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
