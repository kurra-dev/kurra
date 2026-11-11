import { createFileRoute, useNavigate } from "@tanstack/react-router";

import { NAV_ITEMS, hrefFor } from "../layout/nav";
import { requireTenant } from "../lib/guards";
import { APP_BASE } from "../lib/paths";
import {
  Members,
  prefetchMembers,
  validateMembersSearch,
} from "../screens/members";

// q, role, activity, sort and dir are the list's. `member` (a user id) opens that member's drawer, `edit` (a user id) the
// Change role dialog and `new` (github or email) the Add dialog: all search state on this one path, because a pathname
// change closes every open overlay.
export const Route = createFileRoute("/_authenticated/access/users")({
  validateSearch: validateMembersSearch,
  beforeLoad: ({ context }) => ({ me: requireTenant(context.me) }),
  // Opening a member or a dialog changes `member`, `edit` or `new` only, and must not start the list again.
  loaderDeps: ({ search: { q, role, activity, sort, dir } }) => ({
    q,
    role,
    activity,
    sort,
    dir,
  }),
  loader: ({ context, deps }) =>
    prefetchMembers(context.queryClient, context.me, deps),
  component: RouteComponent,
});

const rolesItem = NAV_ITEMS.find((i) => i.id === "access.roles");

// A thin wrapper handing plain props to Members. Filters, opening a member or a dialog push a history entry (Back undoes
// it); typing in the search box and closing an overlay replace it.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  return (
    <Members
      search={search}
      rolesPath={
        rolesItem ? hrefFor(rolesItem) : `${APP_BASE}/access/rbac/roles`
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
