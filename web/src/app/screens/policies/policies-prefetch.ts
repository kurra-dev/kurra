import type { QueryClient } from "@tanstack/react-query";

import {
  orgPolicySettingsOptions,
  orgPolicyTenantsOptions,
  tenantSettingsOptions,
} from "../../lib/queries/policies";
import type { Me } from "../../lib/types";
import type { PolicyLevel } from "./policies-state";

/**
 * Starts the first requests of the page, from the route, so they run while the page's code is still loading: at
 * tenant level the tenant's settings and the organization's (its minimums), at organization level the
 * organization's settings and its tenants' settings, each only when the page will ask for it. It builds the queries
 * the page will build, so the page finds them in flight or done and does not ask again. Not awaited: the page
 * renders its own states.
 */
export function prefetchPolicies(
  queryClient: QueryClient,
  me: Me,
  level: PolicyLevel,
) {
  const has = (p: string) => me.permissions.includes(p);
  if (level === "organization") {
    if (!has("org_settings:read") || !has("org_tenants:read")) return;
    void queryClient.prefetchQuery(
      orgPolicySettingsOptions(me.organization.id),
    );
    void queryClient.prefetchQuery(orgPolicyTenantsOptions(me.organization.id));
    return;
  }
  if (!me.tenant || !has("settings:read")) return;
  void queryClient.prefetchQuery(tenantSettingsOptions(me.tenant.id));
  if (has("org_settings:read"))
    void queryClient.prefetchQuery(
      orgPolicySettingsOptions(me.organization.id),
    );
}
