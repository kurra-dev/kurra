import { createFileRoute, useNavigate } from "@tanstack/react-router";

import {
  Tenants,
  prefetchTenants,
  validateTenantsSearch,
} from "../screens/tenants";

// q, sort and dir are the list's. `tenant` (an id) opens that tenant's drawer, `rename` and `grant` (an id) their dialogs
// and `new` the Add dialog: all search state on this one path, because a pathname change closes every open overlay. No
// route guard: without org_tenants:read the page shows its own no-access state.
export const Route = createFileRoute("/_authenticated/organization/tenants")({
  validateSearch: validateTenantsSearch,
  // Searching, sorting and opening a tenant or a dialog do not change what is read; only showing removed tenants does.
  loaderDeps: ({ search: { removed } }) => ({ removed }),
  loader: ({ context, deps }) =>
    prefetchTenants(context.queryClient, context.me, deps),
  component: RouteComponent,
});

// Filters and opening a tenant or a dialog push a history entry (Back undoes it); typing in the search box and closing an
// overlay replace it.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  return (
    <Tenants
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
