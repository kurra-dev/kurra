import { createFileRoute } from "@tanstack/react-router";

import { NAV_ITEMS, hrefFor } from "../layout/nav";
import { requireTenant } from "../lib/guards";
import { APP_BASE } from "../lib/paths";
import { useNavigationBlocker } from "../lib/use-navigation-blocker";
import {
  ServicePrincipals,
  prefetchServicePrincipals,
  validateServicePrincipalsSearch,
} from "../screens/service-principals";

// `create` opens the Create dialog, `edit` (an id) the Edit dialog, `principal` (an id) shows one service principal in
// place of the list and `form=token` its create token page: all search state on this one path, because a pathname change
// closes every open overlay. No route guard: without service_principals:read the page shows its own no-access state.
export const Route = createFileRoute(
  "/_authenticated/access/service-principals",
)({
  validateSearch: validateServicePrincipalsSearch,
  beforeLoad: ({ context }) => ({ me: requireTenant(context.me) }),
  // Dialogs and the create token page change nothing the page reads first; only the principal opened in place of the list does.
  loaderDeps: ({ search: { principal } }) => ({ principal }),
  loader: ({ context, deps }) =>
    prefetchServicePrincipals(context.queryClient, context.me, deps),
  component: RouteComponent,
});

const item = NAV_ITEMS.find((i) => i.id === "access.service-principals");
const listHref = item ? hrefFor(item) : `${APP_BASE}/access/service-principals`;
const rolesItem = NAV_ITEMS.find((i) => i.id === "access.roles");
const rolesPath = rolesItem
  ? hrefFor(rolesItem)
  : `${APP_BASE}/access/rbac/roles`;

// Opening a principal, a dialog or the create token page pushes a history entry (Back undoes it); closing replaces it.
// Closing the create token page from its own Cancel, or after creating, must not ask about unsaved changes again.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const { navigationBlocker, closing } = useNavigationBlocker();
  return (
    <ServicePrincipals
      search={search}
      listHref={listHref}
      rolesPath={rolesPath}
      navigationBlocker={navigationBlocker}
      onSearchChange={(patch, options) => {
        const go = () =>
          navigate({
            search: (prev) => ({ ...prev, ...patch }),
            replace: options?.replace,
          });
        // The page closes its own form with `replace` (Cancel, already confirmed, or after creating).
        void ("form" in patch &&
        patch.form === undefined &&
        search.form &&
        options?.replace
          ? closing(go)
          : go());
      }}
    />
  );
}
