import { createFileRoute, useNavigate } from "@tanstack/react-router";

import { NAV_ITEMS, hrefFor } from "../layout/nav";
import { useNavigateToHref } from "../layout/navigate";
import { Upstreams, validateUpstreamsSearch } from "../screens/upstreams";

// q, eco, sort and dir are the list's. `upstream` (an id) opens that upstream's drawer and `new` (an ecosystem) opens the Add
// dialog: both are search state on this one path, because a pathname change closes every open overlay (OVS-16).
export const Route = createFileRoute("/_authenticated/registry/upstreams")({
  validateSearch: validateUpstreamsSearch,
  component: RouteComponent,
});

const hrefOf = (id: string) => {
  const item = NAV_ITEMS.find((i) => i.id === id);
  return item ? hrefFor(item) : "/dashboard";
};

// A thin wrapper handing plain props to Upstreams. Filters, opening an upstream or the dialog push a history entry (Back
// undoes it); typing in the search box and closing an overlay replace it.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const openHref = useNavigateToHref();
  return (
    <Upstreams
      search={search}
      openHref={openHref}
      credentialsHref={hrefOf("registry.credentials")}
      settingsHref={hrefOf("organization.settings")}
      onSearchChange={(patch, options) =>
        void navigate({
          search: (prev) => ({ ...prev, ...patch }),
          replace: options?.replace,
        })
      }
    />
  );
}
