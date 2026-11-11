import { createFileRoute, useNavigate } from "@tanstack/react-router";

import { requireTenant } from "../lib/guards";
import { useNavigationBlocker } from "../lib/use-navigation-blocker";
import { NAV_ITEMS, hrefFor } from "../layout/nav";
import { APP_BASE } from "../lib/paths";
import {
  Mirrors,
  prefetchMirrors,
  validateMirrorsSearch,
} from "../screens/mirrors";
import {
  NETWORK_ALLOWLIST_SECTION,
  settingsSectionHref,
} from "../screens/org-settings";

// q, eco, state, sort and dir are the list's. `mirror` (an id) opens that mirror's drawer, `edit` (an id) its Edit form and
// `new` (an ecosystem) the Add form: all search state on this one path, because a pathname change closes every open overlay
// (OVS-16). A form with six or more controls is a page in place of the list, still on this path.
export const Route = createFileRoute("/_authenticated/registry/mirrors")({
  validateSearch: validateMirrorsSearch,
  beforeLoad: ({ context }) => ({ me: requireTenant(context.me) }),
  // The list is read per lifecycle state; filters, sorting and overlays are applied on the rows already read.
  loaderDeps: ({ search: { state } }) => ({ state }),
  loader: ({ context, deps }) =>
    prefetchMirrors(context.queryClient, context.me, deps),
  component: RouteComponent,
});

const hrefOf = (id: string) => {
  const item = NAV_ITEMS.find((i) => i.id === id);
  return item ? hrefFor(item) : `${APP_BASE}/`;
};

// A thin wrapper handing plain props to Mirrors. Filters, opening a mirror or a form push a history entry (Back undoes it);
// typing in the search box and closing an overlay replace it. Closing a form from its own Cancel or after saving must not ask
// about unsaved changes again.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const { navigationBlocker, closing } = useNavigationBlocker();
  return (
    <Mirrors
      search={search}
      credentialsHref={hrefOf("registry.credentials")}
      // The allowlist's section on the settings page: undefined until that section is registered there.
      settingsHref={settingsSectionHref(NETWORK_ALLOWLIST_SECTION)}
      storageHref={hrefOf("registry.storage")}
      navigationBlocker={navigationBlocker}
      onSearchChange={(patch, options) => {
        const go = () =>
          navigate({
            search: (prev) => ({ ...prev, ...patch }),
            replace: options?.replace,
          });
        // Leaving a form (new or edit going away) is the form's own doing.
        const leaving =
          ("new" in patch && patch.new === undefined) ||
          ("edit" in patch && patch.edit === undefined);
        void (leaving ? closing(go) : go());
      }}
    />
  );
}
