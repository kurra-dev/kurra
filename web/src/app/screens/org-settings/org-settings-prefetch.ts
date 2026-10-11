import type { QueryClient } from "@tanstack/react-query";

import { organizationRecordOptions } from "../../lib/queries/org-settings";
import { orgPolicySettingsOptions } from "../../lib/queries/policies";
import type { Me } from "../../lib/types";
import { ORGANIZATIONS_READ, ORG_SETTINGS_READ } from "./section-permissions";

/**
 * Starts the first requests of the page, from the route, so they run while the page's code is still loading: the
 * organization's record (General) and its settings (Operational limits), each only with the permission its section
 * needs. The page draws every section, whatever the URL, so these are the same for every URL. The other sections
 * are left out: whether they are drawn at all depends on the plan, which is read by another request. It builds the
 * queries the page will build, so the page finds them in flight or done and does not ask again; a request the page
 * ends up not making is wasted, never wrong. Not awaited: the page renders its own states.
 */
export function prefetchOrgSettings(queryClient: QueryClient, me: Me) {
  const orgId = me.organization.id;
  if (me.permissions.includes(ORGANIZATIONS_READ))
    void queryClient.prefetchQuery(organizationRecordOptions(orgId));
  if (me.permissions.includes(ORG_SETTINGS_READ))
    void queryClient.prefetchQuery(orgPolicySettingsOptions(orgId));
}
