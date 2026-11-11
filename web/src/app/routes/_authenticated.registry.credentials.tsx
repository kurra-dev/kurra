import { createFileRoute, useNavigate } from "@tanstack/react-router";

import { NAV_ITEMS, hrefFor } from "../layout/nav";
import { requireTenant } from "../lib/guards";
import { APP_BASE } from "../lib/paths";
import {
  Credentials,
  prefetchCredentials,
  validateCredentialsSearch,
} from "../screens/credentials";

// q, scheme, use, sort and dir are the list's. `credential` (an id) opens that credential's drawer, `edit` and `rotate` (an id)
// their dialogs and `new` the Add dialog: all search state on this one path, because a pathname change closes every open overlay
// (OVS-16).
export const Route = createFileRoute("/_authenticated/registry/credentials")({
  validateSearch: validateCredentialsSearch,
  beforeLoad: ({ context }) => ({ me: requireTenant(context.me) }),
  // Every URL starts from the first, unfiltered page of the ledger; nothing in the search changes that request.
  loaderDeps: () => ({}),
  loader: ({ context }) => prefetchCredentials(context.queryClient, context.me),
  component: RouteComponent,
});

const mirrorsItem = NAV_ITEMS.find((i) => i.id === "registry.mirrors");

// A thin wrapper handing plain props to Credentials. Filters, opening a credential or a dialog push a history entry (Back undoes
// it); typing in the search box and closing an overlay replace it.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  return (
    <Credentials
      search={search}
      mirrorsPath={
        mirrorsItem ? hrefFor(mirrorsItem) : `${APP_BASE}/registry/mirrors`
      }
      onSearchChange={(patch, options) =>
        void navigate({
          search: (prev) => ({ ...prev, ...patch }),
          replace: options?.replace,
        })
      }
    />
  );
}
