import { createFileRoute, useNavigate } from "@tanstack/react-router";

import {
  OrgMembers,
  prefetchOrgMembers,
  validateOrgMembersSearch,
} from "../screens/org-members";

// `grant` opens the Grant role dialog and `edit` (a user id) the Change role dialog: search state on this one path,
// because a pathname change closes every open overlay. No route guard: without org_memberships:read the page shows
// its own no-access state, which says where organization access comes from.
export const Route = createFileRoute("/_authenticated/organization/members")({
  validateSearch: validateOrgMembersSearch,
  // The search only opens dialogs; nothing the list reads depends on it.
  loaderDeps: () => ({}),
  loader: ({ context }) => prefetchOrgMembers(context.queryClient, context.me),
  component: RouteComponent,
});

function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  return (
    <OrgMembers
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
