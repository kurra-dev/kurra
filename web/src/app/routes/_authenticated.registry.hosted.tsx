import { createFileRoute, useNavigate } from "@tanstack/react-router";

import { NAV_ITEMS, hrefFor } from "../layout/nav";
import { requireTenant } from "../lib/guards";
import { APP_BASE } from "../lib/paths";
import { useNavigationBlocker } from "../lib/use-navigation-blocker";
import {
  Hosted,
  prefetchHosted,
  validateHostedSearch,
} from "../screens/hosted";

// q, eco, state, sort and dir are the registries list's; nq and neco the previously published names'. `registry` (an id) opens that registry's
// drawer, `edit` (an id) its Edit form and `new` (an ecosystem) the Create dialog: all search state on this one path, because
// a pathname change closes every open overlay (OVS-16). An Edit form with six or more controls is a page in place of the list,
// still on this path.
export const Route = createFileRoute("/_authenticated/registry/hosted")({
  validateSearch: validateHostedSearch,
  beforeLoad: ({ context }) => ({ me: requireTenant(context.me) }),
  // The registries are read per lifecycle state; filters, sorting and overlays are applied on the rows already read.
  loaderDeps: ({ search: { state } }) => ({ state }),
  loader: ({ context, deps }) =>
    prefetchHosted(context.queryClient, context.me, deps),
  component: RouteComponent,
});

const storageHref = (() => {
  const item = NAV_ITEMS.find((i) => i.id === "registry.storage");
  return item ? hrefFor(item) : `${APP_BASE}/`;
})();

// A thin wrapper handing plain props to Hosted. Filters, opening a registry or a form push a history entry (Back undoes
// it); typing in the search box and closing an overlay replace it. Closing a form from its own Cancel or after saving must not
// ask about unsaved changes again.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const { navigationBlocker, closing } = useNavigationBlocker();
  return (
    <Hosted
      search={search}
      storageHref={storageHref}
      navigationBlocker={navigationBlocker}
      onSearchChange={(patch, options) => {
        const go = () =>
          navigate({
            search: (prev) => ({ ...prev, ...patch }),
            replace: options?.replace,
          });
        const leaving =
          ("new" in patch && patch.new === undefined) ||
          ("edit" in patch && patch.edit === undefined);
        void (leaving ? closing(go) : go());
      }}
    />
  );
}
