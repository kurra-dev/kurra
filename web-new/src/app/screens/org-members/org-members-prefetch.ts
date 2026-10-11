import type { QueryClient } from "@tanstack/react-query";

import { orgMembershipsOptions } from "../../lib/queries/org-members";
import type { Me } from "../../lib/types";

/**
 * Starts the first request of the page, from the route, so it runs while the page's code is still loading: the
 * organization's role holders. It builds the query the page will build, so the page finds it in flight or done and
 * does not ask again; a request the page ends up not making is wasted, never wrong. Not awaited: the page renders its
 * own states.
 */
export function prefetchOrgMembers(queryClient: QueryClient, me: Me) {
  if (!me.permissions.includes("org_memberships:read")) return;
  void queryClient.prefetchQuery(orgMembershipsOptions(me.organization.id));
}
