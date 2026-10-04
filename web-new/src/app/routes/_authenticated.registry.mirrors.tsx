import { createFileRoute, useNavigate } from "@tanstack/react-router";

import { NAV_ITEMS, hrefFor } from "../layout/nav";
import { Mirrors, validateMirrorsSearch } from "../screens/mirrors";

// q, eco, state, sort and dir are the list's. `mirror` (an id) opens that mirror's drawer, `edit` (an id) its Edit dialog and
// `new` (an ecosystem) the Add dialog: all search state on this one path, because a pathname change closes every open overlay
// (OVS-16).
export const Route = createFileRoute("/_authenticated/registry/mirrors")({
  validateSearch: validateMirrorsSearch,
  component: RouteComponent,
});

const hrefOf = (id: string) => {
  const item = NAV_ITEMS.find((i) => i.id === id);
  return item ? hrefFor(item) : "/dashboard";
};

// A thin wrapper handing plain props to Mirrors. Filters, opening a mirror or a dialog push a history entry (Back undoes it);
// typing in the search box and closing an overlay replace it.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  return (
    <Mirrors
      search={search}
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
