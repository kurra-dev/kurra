import type { QueryClient } from "@tanstack/react-query";

import {
  orgPolicySettingsOptions,
  orgPolicyTenantsOptions,
  tenantSettingsOptions,
} from "../../lib/queries/policies";
import type { Me } from "../../lib/types";

/**
 * Starts the first requests of the page, from the route, so they run while the page's code is still loading: the
 * tenant's settings, the organization's settings and its tenants' settings, each only with the permission the page
 * needs to read it. They are the same whichever level the URL shows. It builds the queries the page will build, so
 * the page finds them in flight or done and does not ask again; a request the page ends up not making is wasted,
 * never wrong. Not awaited: the page renders its own states.
 */
export function prefetchPolicies(queryClient: QueryClient, me: Me) {
  const has = (p: string) => me.permissions.includes(p);
  if (has("settings:read"))
    void queryClient.prefetchQuery(tenantSettingsOptions(me.tenant.id));
  if (has("org_settings:read"))
    void queryClient.prefetchQuery(
      orgPolicySettingsOptions(me.organization.id),
    );
  if (has("org_tenants:read"))
    void queryClient.prefetchQuery(orgPolicyTenantsOptions(me.organization.id));
}
